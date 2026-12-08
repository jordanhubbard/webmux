//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestOfficialMigrationContinuationResume(t *testing.T) {
	runOfficialMigrationIntakeDriver(t, false, "resume")
}

// Simulate the owner's status-only pause through the official private native
// endpoint. This is fixture setup, not a new WebMux pause/adoption API, and does
// not consume the irreversible migration input fence or change goal scope.
func fixturePauseOwnedContinuation(t *testing.T, ctx context.Context, s *Server, r plane.DestinationHandoff) {
	t.Helper()
	controller, err := s.destinationController(ctx, r.Owner, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	h, err := controller.Observe(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	socket, err := filepath.EvalSymlinks(strings.TrimPrefix(h.Worker.RemoteArguments()[1], "unix://"))
	if err != nil {
		t.Fatal(err)
	}
	d := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	conn, response, err := d.DialContext(ctx, "ws://localhost/rpc", nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetReadDeadline(deadline)
	conn.SetWriteDeadline(deadline)
	rpc := func(id int, method string, params any) {
		t.Helper()
		if err := conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		for n := 0; n < 1000; n++ {
			var reply map[string]json.RawMessage
			if err := conn.ReadJSON(&reply); err != nil {
				t.Fatal(err)
			}
			if reply["method"] != nil {
				continue
			}
			var rid int
			json.Unmarshal(reply["id"], &rid)
			if rid != id || reply["error"] != nil {
				t.Fatal("owner pause setup", method, string(reply["error"]))
			}
			return
		}
		t.Fatal("owner pause notification bound")
	}
	rpc(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "webmux-owner-pause-fixture", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}})
	if err = conn.WriteJSON(map[string]any{"method": "initialized"}); err != nil {
		t.Fatal(err)
	}
	rpc(2, "thread/goal/set", map[string]any{"threadId": r.Thread, "status": "paused", "origin": "user"})
	current, err := h.Catalog.Task(ctx, r.Owner, h.Snapshot.Thread, h.Worker.Check)
	if err != nil {
		t.Fatal(err)
	}
	if current.Turn != nil && current.Turn.Status == "inProgress" {
		rpc(3, "turn/interrupt", map[string]any{"threadId": r.Thread, "turnId": current.Turn.ID})
	}
	for end := time.Now().Add(3 * time.Second); ; {
		current, err = h.Catalog.Task(ctx, r.Owner, h.Snapshot.Thread, h.Worker.Check)
		if err != nil || current.TaskID != h.Snapshot.TaskID || current.Revision != h.Snapshot.Revision || current.NativeInstance != h.Snapshot.NativeInstance {
			t.Fatal("owner pause changed original continuation identity", err)
		}
		if current.CanResumeGoal() {
			break
		}
		if time.Now().After(end) {
			t.Fatal("owner pause did not quiesce original turn")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !nativeGoalEqualBudget(h.Snapshot.GoalResumeIntent(), current.GoalResumeIntent()) {
		t.Fatal("owner pause changed objective/budget")
	}
}
func nativeGoalEqualBudget(before, after native.GoalResumeIntent) bool {
	before.PausedTurnID = after.PausedTurnID
	return before.Digest() == after.Digest()
}
func fixtureEnableGoalResume(t *testing.T, s *Server) {
	t.Helper()
	c, err := s.loadEvaluatorConfiguration()
	if err != nil {
		t.Fatal(err)
	}
	c.ResumePausedGoals = true
	if err = s.store.WriteConfig(evaluatorConfigFile, c); err != nil {
		t.Fatal(err)
	}
}

func fixtureExerciseContinuationInput(t *testing.T, ctx context.Context, s *Server, thread, authority, mode string) {
	t.Helper()
	rows, err := s.sessionCoord.service.DestinationHandoffs("owner")
	if err != nil {
		t.Fatal(err)
	}
	var row plane.DestinationHandoff
	for _, r := range rows {
		if r.Thread == thread {
			row = r
		}
	}
	if !row.Published() {
		t.Fatal("continuation is not published")
	}
	if mode == "resume" {
		fixturePauseOwnedContinuation(t, ctx, s, row)
		// Explicitly disabled receiver policy must refuse before original-authority
		// admission, leaving the original paused goal intact.
		c, err := s.loadEvaluatorConfiguration()
		if err != nil {
			t.Fatal(err)
		}
		c.ResumePausedGoals = false
		if err = s.store.WriteConfig(evaluatorConfigFile, c); err != nil {
			t.Fatal(err)
		}
		paused, err := s.nativeTaskSource(ctx, "owner", thread, false)
		if err != nil || !paused.task.CanResumeGoal {
			t.Fatal("original goal did not remain paused", err)
		}
		s.operation.effects.RLock()
		_, err = s.resumeNativeCoordinatorTask(ctx, "owner", thread, "Resume the original paused goal.", "disabled-continuation-resume", paused.task.ResumeBinding)
		s.operation.effects.RUnlock()
		if err == nil {
			t.Fatal("disabled continuation resume was admitted")
		}
		fixtureEnableGoalResume(t, s)
	}
	local, err := s.nativeTaskSource(ctx, "owner", thread, false)
	if err != nil {
		t.Fatal("continuation input source", err)
	}
	advice, allowed, reason := s.nativeCoordinatorAdvice(ctx, "owner", codexNativeThread{ID: thread, Cwd: local.input.Project.Worktree}, local.task, local.assert)
	if !allowed || advice["authority_node_id"] != authority {
		t.Fatal("continuation reviewer lost original authority", advice, reason)
	}
	requestID := "native-continuation-steering"
	instruction := "Continue the original goal, preserve unfinished.txt and required validation."
	send := func() (string, error) {
		s.operation.effects.RLock()
		defer s.operation.effects.RUnlock()
		if mode == "resume" {
			return s.resumeNativeCoordinatorTask(ctx, "owner", thread, "Resume the same original paused goal with required validation.", requestID, local.task.ResumeBinding)
		}
		return s.steerNativeCoordinatorTask(ctx, "owner", thread, instruction, requestID)
	}
	detail, err := send()
	if (mode != "lost-receipt" && err != nil) || (mode == "lost-receipt" && err == nil) || !strings.Contains(detail, "original_authority="+authority) {
		t.Fatal("original-authority native input", detail, err)
	}
	repeat, err := send()
	if err != nil || !strings.Contains(repeat, "no resend") {
		t.Fatal("continuation input replay", repeat, err)
	}
	if mode == "resume" {
		fresh, err := s.nativeTaskSource(ctx, "owner", thread, false)
		if err != nil || fresh.task.CanResumeGoal || fresh.task.ID != row.Continuation.Goal.GoalID || fresh.task.Revision != row.Continuation.Goal.Revision {
			t.Fatal("resume changed original continuation scope", err)
		}
	}
}
