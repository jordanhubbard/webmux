//go:build unix

package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func sourceNoticeFixture(t *testing.T) (*nativeCodexHTTPFixture, plane.WorkAssignment) {
	t.Helper()
	f, a := nativeReportedAssignmentFixture(t, false, true)
	f.taskGoalStatus.Store("complete")
	f.statusType.Store("idle")
	f.taskTurnStatus.Store("completed")
	f.s.maintainWorkCompletion(context.Background())
	node, _ := f.s.coordinationNode()
	a, err := f.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
	if err != nil || a.State != "completed" {
		t.Fatal(a, err)
	}
	f.taskCwd.Store(a.SourceWorktree)
	f.taskGoalStatus.Store("active")
	f.statusType.Store("active")
	f.taskTurnStatus.Store("inProgress")
	return f, a
}

func TestSourceResultNotificationUsesNativeReceiptAndNeverReplays(t *testing.T) {
	for _, lostReply := range []bool{false, true} {
		t.Run(map[bool]string{false: "acknowledged", true: "lost-reply"}[lostReply], func(t *testing.T) {
			f, a := sourceNoticeFixture(t)
			path := filepath.Join(a.SourceWorktree, "source-note.txt")
			if err := os.WriteFile(path, []byte("unrelated source work"), 0600); err != nil {
				t.Fatal(err)
			}
			f.loseSteerReply.Store(lostReply)
			f.s.maintainWorkResultNotices(context.Background())
			// Reopen the actual durable ledger before retrying a lost reply. There
			// is no in-memory sent flag to conceal accidental input replay.
			if err := f.s.sessionCoord.service.Close(); err != nil {
				t.Fatal(err)
			}
			f.s.sessionCoord.service = plane.New(f.s.store.Home)
			f.s.sessionCoord.service.Policy = f.s.coordinatorEnabled
			for i := 0; i < 2; i++ {
				f.s.maintainWorkResultNotices(context.Background())
			}
			count := 0
			for _, method := range f.methods() {
				if method == "turn/steer" {
					count++
				}
				if method == "thread/goal/set" || method == "turn/start" {
					t.Fatal("notification resumed source", method)
				}
			}
			if count != 1 {
				t.Fatalf("native input delivered %d times", count)
			}
			node, _ := f.s.coordinationNode()
			current, err := f.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
			if err != nil || current.SourceNotice == nil || current.SourceNotice.State != "acknowledged" || current.Acceptance != nil || current.State != "completed" {
				t.Fatal(current, err)
			}
			if strings.Contains(current.SourceNotice.Input, a.Result) || !strings.Contains(current.SourceNotice.Input, "webmux_work_result") {
				t.Fatal("invalid notification", current.SourceNotice)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "unrelated source work" {
				t.Fatal("source files changed", string(data), err)
			}
			engine, err := f.s.evaluatorFor("owner")
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, entry := range engine.View().Entries {
				if strings.Contains(entry.Input, "webmux-work-result-ready/v1") {
					found = true
				}
			}
			if !found {
				t.Fatal("notification missing from reviewer pane")
			}
		})
	}
}

func TestSourceResultNotificationPreservesInactiveGoalsAndMode(t *testing.T) {
	for _, reason := range []string{"paused", "blocked", "complete", "idle", "replacement-goal", "terminal"} {
		t.Run(reason, func(t *testing.T) {
			f, a := sourceNoticeFixture(t)
			switch reason {
			case "idle":
				f.statusType.Store("idle")
			case "replacement-goal":
				f.taskGoalCreation.Store(999)
			case "terminal":
				requireStatus(t, request(f.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, token(t, f.s, "owner")), 200)
			default:
				f.taskGoalStatus.Store(reason)
			}
			before := len(f.methods())
			f.s.maintainWorkResultNotices(context.Background())
			for _, method := range f.methods()[before:] {
				if reason == "terminal" || method == "turn/steer" || method == "turn/start" || method == "thread/goal/set" {
					t.Fatal("inactive source or mode caused native effects", reason, method)
				}
			}
			if reason != "terminal" {
				node, _ := f.s.coordinationNode()
				current, err := f.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
				if err != nil || current.Acceptance != nil || current.State != "completed" {
					t.Fatal(a, err)
				}
			}
		})
	}
}
