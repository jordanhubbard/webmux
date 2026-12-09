package clauderuntime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const fixtureSession = "11111111-2222-4333-a444-555555555555"
const fixtureUser = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

type peerFixture struct {
	catalog      *Catalog
	root, socket string
	row          registry
	frames       chan map[string]any
}

func peerTestFixture(t *testing.T) *peerFixture {
	t.Helper()
	root, err := os.MkdirTemp("", "wm-cc-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	for _, name := range []string{"sessions", "sockets", "projects", "projects/fixture"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, "sockets", "native.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	f := &peerFixture{root: root, socket: path, frames: make(chan map[string]any, 4)}
	f.row = registry{PID: os.Getpid(), ID: fixtureSession, Cwd: root, Started: time.Now().UnixMilli(), Process: processStart(os.Getpid()), Version: "2.1.337", Protocol: 1, Socket: path, Kind: "interactive", Entrypoint: "cli", Status: "busy"}
	f.write(t)
	keyHash := sha256.Sum256([]byte(path))
	raw, _ := json.Marshal(map[string]any{"peerToken": strings.Repeat("a", 32), "procStart": f.row.Process})
	if err = os.WriteFile(filepath.Join(root, "sessions", fmtKey(f.row.PID, keyHash)), raw, 0600); err != nil {
		t.Fatal(err)
	}
	f.catalog, err = New(Enrollment{Owner: "owner", UID: uint32(os.Geteuid()), ConfigDir: root, SessionIDs: []string{fixtureSession}, AllowMessages: true})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, e := listener.AcceptUnix()
			if e != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			r := bufio.NewReader(conn)
			for {
				line, e := r.ReadBytes('\n')
				if e != nil {
					break
				}
				var frame map[string]any
				if json.Unmarshal(line, &frame) == nil {
					f.frames <- frame
				}
			}
			conn.Close()
		}
	}()
	t.Cleanup(func() { listener.Close(); <-done })
	return f
}
func fmtKey(pid int, hash [32]byte) string { return fmt.Sprintf("%d.%x.key", pid, hash) }

func (f *peerFixture) write(t *testing.T) {
	t.Helper()
	raw, _ := json.Marshal(f.row)
	if err := os.WriteFile(filepath.Join(f.root, "sessions", strconv.Itoa(f.row.PID)+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
func (f *peerFixture) snapshot(t *testing.T) Snapshot {
	t.Helper()
	s, err := f.catalog.Read(context.Background(), "owner", fixtureSession, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestPeerAdviceIsOneSessionBoundAttemptNotAcknowledgement(t *testing.T) {
	for _, version := range []string{"2.1.278", "2.1.337", "2.1.339"} {
		t.Run(version, func(t *testing.T) {
			f := peerTestFixture(t)
			f.row.Version = version
			f.write(t)
			snapshot := f.snapshot(t)
			advice, err := f.catalog.SendAdvice(context.Background(), "owner", snapshot, "review-one", "Preserve the original task and required validation.", func() error { return nil })
			if err != nil || advice.Outcome != "uncertain" || advice.InputDigest == "" {
				t.Fatal(advice, err)
			}
			for i := 0; i < 2; i++ {
				select {
				case frame := <-f.frames:
					switch frame["type"] {
					case "auth":
						if frame["token"] != strings.Repeat("a", 32) {
							t.Fatal("not peer authentication")
						}
					case "user":
						if frame["session_id"] != fixtureSession || frame["priority"] != "next" || len(frame) != 6 {
							t.Fatal("native session/policy changed", frame)
						}
					}
				case <-time.After(time.Second):
					t.Fatal("missing native frame")
				}
			}
			raw, _ := json.Marshal(advice)
			if strings.Contains(string(raw), strings.Repeat("a", 32)) || strings.Contains(string(raw), f.socket) {
				t.Fatal("private authority leaked")
			}
		})
	}
}
func TestPeerAdviceRefusesChangedIdentityRevocationAndPolicy(t *testing.T) {
	for _, version := range []string{"2.1.278", "2.1.337", "2.1.339"} {
		t.Run(version, func(t *testing.T) {
			for _, kind := range []string{"disabled", "wrong-owner", "revoked", "changed-process", "changed-session", "idle", "shell", "version"} {
				t.Run(kind, func(t *testing.T) {
					f := peerTestFixture(t)
					f.row.Version = version
					f.write(t)
					snapshot := f.snapshot(t)
					owner := "owner"
					permit := func() error { return nil }
					switch kind {
					case "disabled":
						f.catalog.enrollment.AllowMessages = false
					case "wrong-owner":
						owner = "foreign"
					case "revoked":
						permit = func() error { return errors.New("revoked") }
					case "changed-process":
						f.row.Process = "recycled"
						f.write(t)
					case "changed-session":
						f.row.ID = "22222222-2222-4333-a444-555555555555"
						f.write(t)
					case "idle", "shell":
						f.row.Status = kind
						f.write(t)
					case "version":
						f.row.Version = "future"
						f.write(t)
					}
					result, err := f.catalog.SendAdvice(context.Background(), owner, snapshot, "review-refused", "Keep required validation.", permit)
					if !errors.Is(err, ErrNotDispatched) || result.Outcome != "not_attempted" {
						t.Fatal(result, err)
					}
					select {
					case <-f.frames:
						t.Fatal("refused advice crossed native write boundary")
					default:
					}
				})
			}
		})
	}
}
func TestPeerRegistryNeverGrantsDiscoveryOrFollowsMetadataSymlink(t *testing.T) {
	f := peerTestFixture(t)
	if _, err := f.catalog.Read(context.Background(), "owner", "22222222-2222-4333-a444-555555555555", func() error { return nil }); err == nil {
		t.Fatal("discovery granted another native session")
	}
	path := filepath.Join(f.root, "sessions", strconv.Itoa(f.row.PID)+".json")
	backup := path + ".saved"
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(backup, path); err != nil {
		t.Fatal(err)
	}
	if _, err := f.catalog.Read(context.Background(), "owner", fixtureSession, func() error { return nil }); err == nil {
		t.Fatal("followed registry symlink")
	}
}
func TestPeerReceiptRequiresExactNativeUserRecordAndAuthenticatedOrigin(t *testing.T) {
	for _, version := range []string{"2.1.278", "2.1.337", "2.1.339"} {
		t.Run(version, func(t *testing.T) {
			for _, kind := range []string{"delivered", "worktree-cwd", "relative-cwd", "missing-cwd", "foreign-session-worktree", "wrong-origin-worktree", "queue-only", "echo", "wrong-origin", "wrong-input", "duplicate", "bounded-tail", "no-reply-address", "contradictory-local"} {
				t.Run(kind, func(t *testing.T) {
					f := peerTestFixture(t)
					f.row.Version = version
					f.write(t)
					snapshot := f.snapshot(t)
					text := "Required validation remains in scope."
					body := adviceBody("review-receipt", text)
					sum := sha256.Sum256([]byte(body))
					advice := Advice{ID: "review-receipt", InputDigest: hex.EncodeToString(sum[:]), SenderPID: os.Getpid(), SenderStart: processStart(os.Getpid())}
					row := map[string]any{"type": "user", "uuid": fixtureUser, "promptId": fixtureUser, "sessionId": fixtureSession, "cwd": f.root, "version": f.row.Version, "isSidechain": false, "isMeta": true, "promptSource": "system", "message": map[string]any{"role": "user", "content": "Native peer prefix\n" + body + "\nNative permission warning"}, "origin": map[string]any{"kind": "peer", "verifiedLocal": true, "verifiedPeerPid": advice.SenderPID, "verifiedPeerProcStart": advice.SenderStart}}
					switch kind {
					case "worktree-cwd", "foreign-session-worktree", "wrong-origin-worktree":
						row["cwd"] = filepath.Join(f.root, ".worktrees", "current")
						if kind == "foreign-session-worktree" {
							row["sessionId"] = fixtureUser
						}
						if kind == "wrong-origin-worktree" {
							row["origin"] = map[string]any{"kind": "peer", "verifiedPeerPid": advice.SenderPID + 1, "verifiedPeerProcStart": advice.SenderStart}
						}
					case "relative-cwd":
						row["cwd"] = ".worktrees/current"
					case "missing-cwd":
						delete(row, "cwd")
					case "queue-only":
						row["type"] = "queue-operation"
					case "echo":
						row["type"] = "assistant"
					case "wrong-origin":
						row["origin"] = map[string]any{"kind": "peer", "verifiedLocal": true, "verifiedPeerPid": advice.SenderPID + 1, "verifiedPeerProcStart": advice.SenderStart}
					case "no-reply-address":
						row["origin"] = map[string]any{"kind": "peer", "from": "unknown", "verifiedPeerPid": advice.SenderPID, "verifiedPeerProcStart": advice.SenderStart}
					case "contradictory-local":
						row["origin"] = map[string]any{"kind": "peer", "verifiedLocal": false, "verifiedPeerPid": advice.SenderPID, "verifiedPeerProcStart": advice.SenderStart}
					case "wrong-input":
						row["message"] = map[string]any{"role": "user", "content": adviceBody(advice.ID, "different instruction")}
					}
					raw, _ := json.Marshal(row)
					raw = append(raw, '\n')
					if kind == "duplicate" {
						raw = append(raw, raw...)
					}
					if kind == "bounded-tail" {
						raw = append(append(bytes.Repeat([]byte{'x'}, journalWindow), '\n'), raw...)
					}
					if err := os.WriteFile(filepath.Join(f.root, "projects", "fixture", fixtureSession+".jsonl"), raw, 0600); err != nil {
						t.Fatal(err)
					}
					evidence, err := f.catalog.Receipt(context.Background(), "owner", snapshot, advice, text, func() error { return nil })
					if kind == "delivered" || kind == "worktree-cwd" || kind == "bounded-tail" || kind == "no-reply-address" {
						if err != nil || evidence.Outcome != "delivered" || evidence.NativeUserID != fixtureUser || !evidence.Available {
							t.Fatal(evidence, err)
						}
					} else if evidence.Outcome == "delivered" {
						t.Fatal("unbound delivery accepted", kind, evidence)
					}
					if kind == "bounded-tail" && evidence.Truncated {
						t.Fatal("completed paged receipt scan remained truncated")
					}
				})
			}
		})
	}
}

func TestNativeHistoryIsBoundedAndRejectsForeignOrRevokedEvidence(t *testing.T) {
	f := peerTestFixture(t)
	snapshot := f.snapshot(t)
	ctx := context.Background()
	permit := func() error { return nil }
	missing, err := f.catalog.History(ctx, "owner", snapshot, permit)
	if err != nil || missing.Available || len(missing.Items) != 0 {
		t.Fatal(missing, err)
	}
	var journal []byte
	for i := 0; i < 40; i++ {
		row := map[string]any{"uuid": fixtureUser, "sessionId": fixtureSession, "cwd": f.root, "version": "2.1.337", "type": "assistant", "message": map[string]any{"role": "assistant", "content": strings.Repeat("x", 9000)}}
		raw, _ := json.Marshal(row)
		journal = append(journal, append(raw, '\n')...)
	}
	foreign := map[string]any{"sessionId": "foreign", "cwd": f.root, "version": "2.1.337", "type": "user", "message": map[string]any{"role": "user", "content": "FOREIGN_PRIVATE_TEXT"}}
	raw, _ := json.Marshal(foreign)
	journal = append(journal, append(raw, '\n')...)
	path := filepath.Join(f.root, "projects", "fixture", fixtureSession+".jsonl")
	if err := os.WriteFile(path, journal, 0600); err != nil {
		t.Fatal(err)
	}
	history, err := f.catalog.History(ctx, "owner", snapshot, permit)
	if err != nil || !history.Available || !history.Truncated || len(history.Items) == 0 || len(history.Items) > 32 {
		t.Fatal(history, err)
	}
	for _, item := range history.Items {
		if len(item.Text) > 8192 || strings.Contains(item.Text, "FOREIGN_PRIVATE_TEXT") {
			t.Fatal("unbounded or foreign history")
		}
	}
	if _, err := f.catalog.History(ctx, "owner", snapshot, func() error { return errors.New("revoked") }); err == nil {
		t.Fatal("revoked history exposed")
	}
	if err := os.Chmod(path, 0660); err != nil {
		t.Fatal(err)
	}
	if _, err := f.catalog.History(ctx, "owner", snapshot, permit); err == nil {
		t.Fatal("group writable journal exposed")
	}
}

func TestNativeHistoryFollowsConversationAcrossDirectoryChanges(t *testing.T) {
	f := peerTestFixture(t)
	snapshot := f.snapshot(t)
	var journal []byte
	for _, row := range []struct {
		session, cwd, version, text string
		sidechain                   bool
	}{
		{fixtureSession, f.root, "2.1.337", "Original directory", false},
		{fixtureSession, filepath.Join(f.root, ".worktrees", "fix"), "2.1.337", "Worktree progress", false},
		{fixtureSession, "/another/project", "2.1.337", "Latest conversation result", false},
		{"foreign", "/another/project", "2.1.337", "FOREIGN", false},
		{fixtureSession, "/another/project", "2.1.278", "OTHER_VERSION", false},
		{fixtureSession, "/another/project", "2.1.337", "SIDECHAIN", true},
	} {
		raw, err := json.Marshal(map[string]any{"uuid": fixtureUser, "sessionId": row.session, "cwd": row.cwd, "version": row.version, "isSidechain": row.sidechain, "type": "assistant", "message": map[string]any{"role": "assistant", "content": row.text}})
		if err != nil {
			t.Fatal(err)
		}
		journal = append(journal, append(raw, '\n')...)
	}
	path := filepath.Join(f.root, "projects", "fixture", fixtureSession+".jsonl")
	if err := os.WriteFile(path, journal, 0600); err != nil {
		t.Fatal(err)
	}
	history, err := f.catalog.History(context.Background(), "owner", snapshot, func() error { return nil })
	if err != nil || !history.Available || history.Truncated || len(history.Items) != 3 {
		t.Fatal(history, err)
	}
	if history.Items[1].Text != "Worktree progress" || history.Items[2].Text != "Latest conversation result" {
		t.Fatal("directory changes hid current conversation history", history)
	}
}

func TestPeerRegistryRequiresQualifiedVersionAndProtocol(t *testing.T) {
	for _, version := range []string{"2.1.277", "2.1.279", "2.1.336", "2.1.338", "2.1.340", "2.1.339-preview", "2.1.278-preview", ""} {
		t.Run(version, func(t *testing.T) {
			f := peerTestFixture(t)
			f.row.Version = version
			f.write(t)
			if _, err := f.catalog.Read(context.Background(), "owner", fixtureSession, func() error { return nil }); err == nil {
				t.Fatal("unqualified version admitted", version)
			}
		})
	}
	for _, version := range []string{"2.1.278", "2.1.337", "2.1.339"} {
		t.Run(version+"/wrong-protocol", func(t *testing.T) {
			f := peerTestFixture(t)
			f.row.Version, f.row.Protocol = version, 2
			f.write(t)
			if _, err := f.catalog.Read(context.Background(), "owner", fixtureSession, func() error { return nil }); err == nil {
				t.Fatal("unqualified protocol admitted", version)
			}
		})
	}
}

func TestQualifiedConversationStatesAcceptOneSessionBoundAdvice(t *testing.T) {
	for _, state := range []struct{ version, phase string }{{"2.1.337", "idle"}, {"2.1.337", "shell"}, {"2.1.339", "idle"}, {"2.1.339", "shell"}} {
		t.Run(state.version+"/"+state.phase, func(t *testing.T) {
			f := peerTestFixture(t)
			f.row.Version, f.row.Status = state.version, state.phase
			f.write(t)
			observed := f.snapshot(t)
			if !observed.CanAdvise() {
				t.Fatal("Qualified idle conversation is not steerable")
			}
			result, err := f.catalog.SendAdvice(context.Background(), "owner", observed, "idle-advice", "Continue the original unfinished task with its required validation.", func() error { return nil })
			if err != nil || result.Outcome != "uncertain" {
				t.Fatal(result, err)
			}
			for i := 0; i < 2; i++ {
				select {
				case frame := <-f.frames:
					if frame["type"] == "user" && (frame["session_id"] != fixtureSession || frame["priority"] != "next") {
						t.Fatal("Advice changed conversation or interruption policy", frame)
					}
				case <-time.After(time.Second):
					t.Fatal("Missing authenticated native frame")
				}
			}
		})
	}
}

func TestUnqualifiedConversationStateNeverSendsAdvice(t *testing.T) {
	for _, state := range []struct{ version, phase string }{{"2.1.278", "idle"}, {"2.1.278", "shell"}, {"2.1.337", "unknown"}, {"2.1.339", "unknown"}} {
		t.Run(state.version+"/"+state.phase, func(t *testing.T) {
			f := peerTestFixture(t)
			f.row.Version, f.row.Status = state.version, state.phase
			f.write(t)
			observed := f.snapshot(t)
			result, err := f.catalog.SendAdvice(context.Background(), "owner", observed, "unqualified", "Preserve original task.", func() error { return nil })
			if observed.CanAdvise() || !errors.Is(err, ErrNotDispatched) || result.Outcome != "not_attempted" {
				t.Fatal(observed, result, err)
			}
			select {
			case <-f.frames:
				t.Fatal("Unqualified advice crossed native write boundary")
			default:
			}
		})
	}
}
