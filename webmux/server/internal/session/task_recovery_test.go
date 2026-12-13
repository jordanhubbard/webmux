package session

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

// This synthetic RPC extends the existing lifecycle fixture with independently
// signed task metadata. It is not native-provider continuation acceptance.
type taskControlProcess struct {
	*controlProcess
	task *recovery.TaskCheckpoint
}

func (p *taskControlProcess) RecoveryRPC(ctx context.Context, request recovery.RPCRequest) recovery.RPCResponse {
	response := p.controlProcess.RecoveryRPC(ctx, request)
	if request.Operation == "action" {
		return response
	}
	p.mu.Lock()
	checkpoint, key := p.task.Clone(), p.key
	p.mu.Unlock()
	packet, err := recovery.SignedPacket(recovery.Event{Kind: "task", Task: checkpoint}, key)
	if err != nil {
		panic(err)
	}
	var decoder recovery.Decoder
	_, events := decoder.Feed(packet)
	response.Events = append(response.Events, events...)
	return response
}

func TestTaskCheckpointFencesAutomaticRecovery(t *testing.T) {
	const privateReason = "private checkpoint detail"
	for _, test := range []struct {
		name, status, reason, loggedReason string
	}{
		{"complete", "complete", privateReason, `""`},
		{"paused", "paused", privateReason, `""`},
		{"blocked", "blocked", privateReason, `""`},
		{"blocked-tool-outcome", "blocked", "native-codex-tool-outcome-uncertain", "native-codex-tool-outcome-uncertain"},
		{"blocked-shell-exit", "blocked", "native-codex-shell-exit-unverified", "native-codex-shell-exit-unverified"},
		{"blocked-code-mode-effects", "blocked", "native-codex-code-mode-effects-unverified", "native-codex-code-mode-effects-unverified"},
		{"unknown-private", "unknown", privateReason, "unclassified"},
		{"unknown-provider", "unknown", "provider-task-evidence-unavailable", "provider-task-evidence-unavailable"},
		{"unknown-identity", "unknown", "native-identity-unavailable", "native-identity-unavailable"},
		{"in-progress", "in-progress", privateReason, `""`},
	} {
		t.Run(test.name, func(t *testing.T) {
			status := test.status
			log, err := os.CreateTemp(t.TempDir(), "recovery-*.log")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = log.Close() })
			b, store, _ := fixture(t)
			b.logger = slog.New(slog.NewTextHandler(log, nil))
			enableLogging(t, store)
			p := &controlProcess{fakeProcess: fake(), revision: 7, mode: "waiting", nativeEvidence: "process-state", configuration: boundTaskConfiguration(t)}
			checkpoint := &recovery.TaskCheckpoint{Provider: "codex", NativeSessionID: "cadc08a9-0d73-4b44-af10-084a60b44f5b", TaskID: "turn-one", Status: status,
				Reason:     test.reason,
				SourceFile: filepath.Join(t.TempDir(), "owned.jsonl"), SourceBytes: 1, BoundaryOffset: 1, Sequence: 2, SourceDigest: strings.Repeat("0", 64)}
			wrapped := &taskControlProcess{controlProcess: p, task: checkpoint}
			b.launch = func(request terminal.LaunchRequest, _ string) (process, error) {
				p.key = request.RecoveryKey
				return wrapped, nil
			}
			s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
			if err != nil {
				t.Fatal(err)
			}
			sendRecovery(t, b, s.ID, p.fakeProcess, recovery.Event{Kind: "provider", Mode: "waiting", Helper: "/bin/webmux", Platform: "linux"})
			eventually(t, func() bool { value, _ := b.Recovery("owner", s.ID); return value.Waiting && value.CanResumeCLI })
			b.mu.Lock()
			e := b.entries[s.ID]
			r := e.run
			b.uncleanExit = true
			r.startupTaskRecovery = true
			b.mu.Unlock()
			b.syncRecovery(e, r)
			b.syncRecovery(e, r)
			p.mu.Lock()
			actions := p.actions
			kind, forwardedTask := p.lastKind, p.lastTask.Clone()
			p.mu.Unlock()
			want := 0
			if status == "in-progress" {
				want = 1
			}
			if status == "in-progress" && (kind != recovery.NativeTaskAction || forwardedTask == nil || forwardedTask.TaskID != checkpoint.TaskID) {
				t.Fatal("automatic recovery did not bind the task and versioned action", kind, forwardedTask)
			}
			if actions != want {
				t.Fatalf("%s task caused %d native recovery actions; want %d", status, actions, want)
			}
			output, err := os.ReadFile(log.Name())
			if err != nil {
				t.Fatal(err)
			}
			lines := string(output)
			if strings.Count(lines, "automatic startup recovery evaluated") != 1 ||
				!strings.Contains(lines, "checkpoint_status="+status) ||
				!strings.Contains(lines, "request_prepared="+strconv.FormatBool(want == 1)) ||
				strings.Contains(lines, privateReason) ||
				!strings.Contains(lines, "checkpoint_reason="+test.loggedReason+" ") {
				t.Fatalf("unexpected startup diagnostic: %s", output)
			}
			view, err := b.Recovery("owner", s.ID)
			if err != nil || view.State.Task == nil || view.State.Task.Status != status {
				t.Fatal("task checkpoint did not reach the owner recovery view", view, err)
			}
		})
	}
}

func TestMissingTaskEvidenceNeverBorrowsCLILiveness(t *testing.T) {
	b, store, _ := fixture(t)
	enableLogging(t, store)
	p := &controlProcess{fakeProcess: fake(), revision: 7, mode: "waiting", nativeEvidence: "process-state", configuration: boundTaskConfiguration(t)}
	b.mu.Lock()
	b.uncleanExit = true
	b.mu.Unlock()
	b.launch = func(request terminal.LaunchRequest, _ string) (process, error) {
		p.key = request.RecoveryKey
		return p, nil
	}
	s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	sendRecovery(t, b, s.ID, p.fakeProcess, recovery.Event{Kind: "provider", Mode: "waiting", Helper: "/bin/webmux", Platform: "linux"})
	eventually(t, func() bool { value, _ := b.Recovery("owner", s.ID); return value.Waiting && value.CanResumeCLI })
	b.mu.Lock()
	e, r := b.entries[s.ID], b.entries[s.ID].run
	b.mu.Unlock()
	if err := b.SetAutoRecovery("owner", s.ID, true); err != nil {
		t.Fatal(err)
	}
	b.syncRecovery(e, r)
	b.syncRecovery(e, r)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.actions != 0 {
		t.Fatal("missing task evidence inherited CLI/unclean/opt-in execution authority")
	}
}

type unauthenticatedTaskSnapshotProcess struct {
	*controlProcess
	invalid atomic.Bool
}

func (p *unauthenticatedTaskSnapshotProcess) RecoveryRPC(ctx context.Context, request recovery.RPCRequest) recovery.RPCResponse {
	response := p.controlProcess.RecoveryRPC(ctx, request)
	if p.invalid.Load() && request.Operation != "action" && len(response.Events) > 0 {
		response.Events[0].Signature = "invalid"
	}
	return response
}

func TestUnauthenticatedSnapshotCannotReusePreviousUnfinishedTask(t *testing.T) {
	b, store, _ := fixture(t)
	enableLogging(t, store)
	p := &controlProcess{fakeProcess: fake(), revision: 7, mode: "waiting", nativeEvidence: "process-state", configuration: boundTaskConfiguration(t), task: syntheticUnfinishedTask(t)}
	wrapped := &unauthenticatedTaskSnapshotProcess{controlProcess: p}
	b.launch = func(request terminal.LaunchRequest, _ string) (process, error) {
		p.key = request.RecoveryKey
		return wrapped, nil
	}
	s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	e := b.entries[s.ID]
	r := e.run
	b.mu.Unlock()
	b.syncRecovery(e, r)
	e.logOperation.Lock()
	b.mu.Lock()
	wrapped.invalid.Store(true)
	r.startupTaskRecovery = true
	b.uncleanExit = true
	b.mu.Unlock()
	e.logOperation.Unlock()
	b.syncRecovery(e, r)
	p.mu.Lock()
	actions := p.actions
	p.mu.Unlock()
	b.mu.Lock()
	reason, pending := r.recoveryError, r.startupTaskRecovery
	b.mu.Unlock()
	if actions != 0 || !strings.Contains(reason, "unauthenticated") || !pending {
		t.Fatal("unauthenticated snapshot reused old recovery authority", actions, reason, pending)
	}
}
