package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/auth"
	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
	"go.yaml.in/yaml/v3"
)

const maxRebindInventory = 8 << 20

type LocalRebindReceipt struct {
	SessionID      string `json:"session_id"`
	CurrentSHA256  string `json:"current_sha256"`
	PreparedSHA256 string `json:"prepared_sha256"`
}

type localRebindObserver func(context.Context, string, string) (*recovery.Activity, error)

// PrepareLocalRebind writes only a new private candidate. The service operator
// must compare the receipt against the stopped controller's inventory before
// installing it.
func PrepareLocalRebind(ctx context.Context, home, archive, id, owner, output string) (LocalRebindReceipt, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return LocalRebindReceipt{}, errors.New("local tmux inventory recovery is unavailable on this platform")
	}
	return prepareLocalRebind(ctx, home, archive, id, owner, output, recovery.ObserveLocalRebind)
}

func prepareLocalRebind(ctx context.Context, home, archive, id, owner, output string, observe localRebindObserver) (LocalRebindReceipt, error) {
	var result LocalRebindReceipt
	if home == "" || archive == "" || id == "" || owner == "" || output == "" {
		return result, errors.New("home, archive, session, owner and output are required")
	}
	savedBytes, err := readRebindInventory(archive)
	if err != nil {
		return result, fmt.Errorf("read inventory archive: %w", err)
	}
	var saved document
	if err := decodeRebindInventory(savedBytes, &saved); err != nil {
		return result, errors.New("invalid session inventory archive")
	}
	var row *Session
	for i := range saved.Sessions {
		entry := &saved.Sessions[i]
		if entry.ID == id {
			if row != nil {
				return result, errors.New("the archived session ID appears more than once")
			}
			row = entry
		}
	}
	if row == nil || row.Owner != owner || !ordinaryLocal(*row) || !row.Persistent ||
		row.ManagedThread != "" || row.ManagedBinding != "" || row.LocalOwnerManaged ||
		row.LocalOwner != nil || row.LocalStop != nil || row.LocalScope != "" || row.OriginalAdmission != "" ||
		row.ExternalTmux != nil || row.ExecCommand != "" || len(row.ExecArgv) != 0 || row.Hostname != "localhost" ||
		row.Username != "" || row.KeyID != "" {
		return result, errors.New("the archive does not contain an ordinary persistent local session owned by that account")
	}
	if err := terminal.ValidateSSHAddress(row.Hostname, row.Username, row.Port); err != nil {
		return result, err
	}
	if err := terminal.ValidateDimensions(row.Cols, row.Rows); err != nil {
		return result, err
	}
	return prepareReboundRow(ctx, home, output, *row, observe)
}

// PrepareRetiredLocalRebind prepares a fresh registration for an authenticated
// waiting worker. The original revoked coordination incarnation stays retired.
func PrepareRetiredLocalRebind(ctx context.Context, home, id, owner, key, output string) (LocalRebindReceipt, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return LocalRebindReceipt{}, errors.New("local tmux inventory recovery is unavailable on this platform")
	}
	return prepareRetiredLocalRebind(ctx, home, id, owner, key, output, recovery.ObserveLocalRebind)
}

func prepareRetiredLocalRebind(ctx context.Context, home, id, owner, key, output string, observe localRebindObserver) (LocalRebindReceipt, error) {
	var result LocalRebindReceipt
	if home == "" || owner == "" || output == "" || !localStopID.MatchString(id) {
		return result, errors.New("home, session UUID, owner and output are required")
	}
	accounts, err := auth.LoadConfig(&storage.Store{Home: home})
	if err != nil || accounts.Auth.Mode != "local" || !accounts.HasUser(owner) {
		return result, errors.New("the original local WebMux account is unavailable")
	}
	var evidence struct {
		Subject    coordination.Ref `json:"subject"`
		Capability string           `json:"capability"`
	}
	raw, err := readRebindInventory(filepath.Join(home, "data", "coordination", "access", id+".json"))
	if err != nil || json.Unmarshal(raw, &evidence) != nil || evidence.Subject.Session != id || evidence.Subject.Owner != owner {
		return result, errors.New("the original coordination access record is unavailable")
	}
	createdAt := now()
	created, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return result, err
	}
	incarnation := sha256.Sum256([]byte(id + "\x00" + createdAt))
	if evidence.Subject.Incarnation == hex.EncodeToString(incarnation[:16]) {
		return result, errors.New("the new registration must have a fresh coordination identity")
	}
	if err := coordination.VerifyRetiredLocalMember(home, evidence.Capability, evidence.Subject, created); err != nil {
		return result, err
	}
	return prepareReboundRow(ctx, home, output, Session{
		ID: id, Kind: "terminal", Owner: owner, RecoveryKey: key, Persistent: true,
		Transport: "local", Hostname: "localhost", Port: 22, Cols: 80, Rows: 24,
		Title: "localhost · tmux", CreatedAt: createdAt,
	}, observe)
}

func prepareReboundRow(ctx context.Context, home, output string, row Session, observe localRebindObserver) (LocalRebindReceipt, error) {
	var result LocalRebindReceipt
	if key, err := hex.DecodeString(row.RecoveryKey); err != nil || len(key) != 16 {
		return result, errors.New("the session has no valid recovery key")
	}
	currentBytes, err := readRebindInventory(filepath.Join(home, "data", "sessions", "sessions.yaml"))
	if err != nil {
		return result, fmt.Errorf("read current inventory: %w", err)
	}
	var current document
	if err := decodeRebindInventory(currentBytes, &current); err != nil {
		return result, errors.New("invalid current session inventory")
	}

	nextRow := 0
	seen := make(map[string]bool, len(current.Sessions))
	for _, entry := range current.Sessions {
		switch {
		case entry.ID == row.ID:
			return result, errors.New("the session ID already exists in the current inventory")
		case entry.ID == "" || seen[entry.ID]:
			return result, errors.New("the current inventory contains invalid or duplicate session IDs")
		case entry.Owner == row.Owner && entry.Row == math.MaxInt:
			return result, errors.New("the current inventory has no free row")
		}
		seen[entry.ID] = true
		if entry.Owner == row.Owner {
			nextRow = max(nextRow, entry.Row+1)
		}
	}
	activity, err := observe(ctx, row.ID, row.RecoveryKey)
	if err != nil {
		return result, err
	}
	restored := row
	restored.Row, restored.Col = nextRow, 0
	restored.State, restored.UpdatedAt = "disconnected", now()
	restored.LastBrowserAck = ""
	restored.Recovery = &recovery.State{
		Version: 1, Revision: 1, Activity: activity, Pending: true,
		Disposition: "interrupted", ManualRebind: true,
	}
	// Preserve the archive's transcript references without reviving its tasks,
	// intents, browser acknowledgments, or automatic recovery policy.
	if row.Recovery != nil {
		restored.Recovery.Transcripts = append([]string(nil), row.Recovery.Transcripts...)
	}
	candidate, err := appendReboundSession(currentBytes, restored)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	file, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return result, fmt.Errorf("create private candidate: %w", err)
	}
	_, err = file.Write(candidate)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		os.Remove(output)
		return result, fmt.Errorf("write private candidate: %w", err)
	}
	return LocalRebindReceipt{
		SessionID: row.ID, CurrentSHA256: fmt.Sprintf("%x", sha256.Sum256(currentBytes)),
		PreparedSHA256: fmt.Sprintf("%x", sha256.Sum256(candidate)),
	}, nil
}

func appendReboundSession(current []byte, row Session) ([]byte, error) {
	var doc yaml.Node
	if err := decodeRebindInventory(current, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("current inventory must be a YAML mapping")
	}
	fields := doc.Content[0].Content
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i].Value != "sessions" {
			continue
		}
		var value yaml.Node
		if err := value.Encode(row); err != nil {
			return nil, err
		}
		list := fields[i+1]
		if list.Kind == yaml.ScalarNode && list.Tag == "!!null" {
			list.Kind, list.Tag, list.Value = yaml.SequenceNode, "!!seq", ""
		}
		if list.Kind != yaml.SequenceNode {
			return nil, errors.New("current inventory must contain a session list")
		}
		list.Content = append(list.Content, &value)
		return yaml.Marshal(&doc)
	}
	return nil, errors.New("current inventory is missing a session list")
}

func readRebindInventory(path string) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 || before.Size() > maxRebindInventory {
		return nil, errors.New("inventory must be a private regular file of at most 8 MiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || after.Mode().Perm()&0077 != 0 || !os.SameFile(before, after) {
		return nil, errors.New("inventory changed while opening it")
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxRebindInventory+1))
	if len(raw) > maxRebindInventory {
		return nil, errors.New("inventory exceeds 8 MiB")
	}
	return raw, err
}

func decodeRebindInventory(raw []byte, out any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(out); err != nil {
		return err
	}
	var trailing yaml.Node
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("inventory must contain one YAML document")
	}
	return nil
}
