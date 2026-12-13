package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"go.yaml.in/yaml/v3"
)

func TestPrepareLocalRebindPreservesInventoryAndRefusesCompetingRows(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		_, err := PrepareLocalRebind(t.Context(), "", "", "", "", "")
		if err == nil || !strings.Contains(err.Error(), "unavailable on this platform") {
			t.Fatal("expected an unsupported platform error before opening files", err)
		}
		return
	}
	for _, scenario := range []string{"verified", "already present", "wrong owner", "wrong key", "invalid dimensions", "unavailable worker", "output exists"} {
		t.Run(scenario, func(t *testing.T) {
			home := t.TempDir()
			archive, output := filepath.Join(home, "archive.yaml"), filepath.Join(home, "candidate.yaml")
			current := filepath.Join(home, "data", "sessions", "sessions.yaml")
			if err := os.MkdirAll(filepath.Dir(current), 0700); err != nil {
				t.Fatal(err)
			}
			id := "ba7de780-dc86-4e59-af46-c899d1d815b4"
			key := strings.Repeat("1a", 16)
			original := Session{ID: id, Transport: "local", Persistent: true, Hostname: "localhost",
				Owner: "owner", Cols: 80, Rows: 24, LastBrowserAck: "old-ack", RecoveryKey: key, Recovery: &recovery.State{
					AutoResume: true, Intent: &recovery.Intent{ID: "retired-action"}, Task: &recovery.TaskCheckpoint{Status: "in-progress"},
					Activity: &recovery.Activity{Command: "old command", Replayable: true}, Transcripts: []string{"old.log"},
				}}
			rows := []Session{{ID: "resident", Owner: "owner", Row: 2, Col: 1, Title: "Unrelated terminal"}}
			wantOwner := original.Owner
			switch scenario {
			case "already present":
				rows = append(rows, original)
			case "wrong owner":
				wantOwner = "different-account"
			case "invalid dimensions":
				original.Cols = 0
			case "wrong key":
				original.RecoveryKey = strings.Repeat("2b", 16)
			case "output exists":
				if err := os.WriteFile(output, []byte("earlier candidate"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write := func(path string, d document) []byte {
				t.Helper()
				data, err := yaml.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				return data
			}
			active := write(current, document{Sessions: rows})
			// Unknown top-level metadata is part of the live document.
			active = append(active, []byte("operator_tag: preserve-me\n")...)
			if err := os.WriteFile(current, active, 0600); err != nil {
				t.Fatal(err)
			}
			write(archive, document{Sessions: []Session{original}})
			observe := func(_ context.Context, candidate, supplied string) (*recovery.Activity, error) {
				if candidate != id || supplied != key || scenario == "unavailable worker" {
					return nil, errors.New("unverified worker")
				}
				return &recovery.Activity{CLI: "claude", NativeSessionID: "original-conversation"}, nil
			}
			receipt, err := prepareLocalRebind(t.Context(), home, archive, id, wantOwner, output, observe)
			got, readErr := os.ReadFile(current)
			if readErr != nil || string(got) != string(active) {
				t.Fatal("rewrote the active inventory", readErr)
			}
			if scenario != "verified" {
				if err == nil {
					t.Fatal("prepared an unverified or conflicting session", scenario)
				}
				got, err := os.ReadFile(output)
				if scenario == "output exists" && string(got) != "earlier candidate" ||
					scenario != "output exists" && !errors.Is(err, os.ErrNotExist) {
					t.Fatal("changed the candidate path on refusal", err)
				}
				return
			}
			if err != nil || receipt.SessionID != id || receipt.PreparedSHA256 == receipt.CurrentSHA256 || len(receipt.PreparedSHA256) != 64 {
				t.Fatal(receipt, err)
			}
			info, err := os.Stat(output)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("candidate is not private", err)
			}
			data, err := os.ReadFile(output)
			if err != nil || !strings.Contains(string(data), "operator_tag: preserve-me") {
				t.Fatal("lost original document metadata", err)
			}
			var prepared document
			if err := decodeRebindInventory(data, &prepared); err != nil {
				t.Fatal(err)
			}
			if len(prepared.Sessions) != 2 || !reflect.DeepEqual(prepared.Sessions[0], rows[0]) {
				t.Fatal("changed unrelated inventory entries")
			}
			row := prepared.Sessions[1]
			state := row.Recovery
			if row.ID != id || row.Owner != original.Owner || row.RecoveryKey != key || row.Row != 3 || row.LastBrowserAck != "" ||
				!state.Pending || !state.ManualRebind || state.AutoResume || state.Intent != nil || state.Task != nil ||
				state.Activity.NativeSessionID != "original-conversation" || state.Activity.Replayable ||
				!reflect.DeepEqual(state.Transcripts, original.Recovery.Transcripts) {
				t.Fatal("restored row did not preserve original identity and manual-only recovery")
			}
		})
	}
}

func TestReboundSessionCannotAutomaticallyResumeAfterUncleanStartup(t *testing.T) {
	b, p, s := controlFixture(t, true)
	b.mu.Lock()
	e := b.entries[s.ID]
	r := e.run
	r.startupTaskRecovery = true
	b.uncleanExit = true
	e.value.Recovery.ManualRebind = true
	b.mu.Unlock()

	b.syncRecovery(e, r)
	p.mu.Lock()
	actions := p.actions
	p.mu.Unlock()
	if actions != 0 {
		t.Fatal("rebound session continued automatically")
	}
	input := previewAction(t, b, s.ID, "native")
	if result, err := b.Recover("owner", s.ID, input); err != nil || result.Outcome != "consumed" {
		t.Fatal("explicit native recovery unavailable", result, err)
	}
	view, err := b.Recovery("owner", s.ID)
	if err != nil || !view.State.ManualRebind {
		t.Fatal("manual recovery also opted into automatic continuation", err)
	}
	if err := b.SetAutoRecovery("owner", s.ID, true); err != nil {
		t.Fatal(err)
	}
	view, err = b.Recovery("owner", s.ID)
	if err != nil || view.State.ManualRebind || !view.State.AutoResume {
		t.Fatal("explicit opt-in did not remove the manual hold", err)
	}
}
