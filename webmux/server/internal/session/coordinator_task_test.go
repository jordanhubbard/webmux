package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

type coordinatorTaskProcess struct {
	*controlProcess
	inspect func(recovery.RPCRequest)
	rewrite func(recovery.RPCResponse) recovery.RPCResponse
}

func (p *coordinatorTaskProcess) RecoveryRPC(ctx context.Context, r recovery.RPCRequest) recovery.RPCResponse {
	if p.inspect != nil {
		p.inspect(r)
	}
	response := p.controlProcess.RecoveryRPC(ctx, r)
	if p.rewrite != nil {
		return p.rewrite(response)
	}
	return response
}
func coordinatorTaskFixture(t *testing.T) (*Broker, *coordinatorTaskProcess, Session) {
	t.Helper()
	b, _, _ := fixture(t)
	p := &coordinatorTaskProcess{controlProcess: &controlProcess{fakeProcess: fake(), revision: 7, mode: "ready", nativeEvidence: "process-state", configuration: boundTaskConfiguration(t), task: syntheticUnfinishedTask(t)}}
	b.launch = func(r terminal.LaunchRequest, _ string) (process, error) { p.key = r.RecoveryKey; return p, nil }
	s, e := b.Create("owner", CreateRequest{Transport: "exec", Hostname: "localhost", Username: "owner", ExecCommand: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	p.output(t, "fixture ready\r\n")
	eventually(t, func() bool { v, _ := b.Get("owner", s.ID); return v.State == "connected" })
	return b, p, s
}
func TestCoordinatorTaskObservationIsFreshAuthenticatedAndHasNoLifecycleEffects(t *testing.T) {
	b, p, s := coordinatorTaskFixture(t)
	snapshots := 0
	p.inspect = func(r recovery.RPCRequest) {
		if r.Operation != "snapshot" || !r.TaskEvidence || r.Recording != nil || r.Action != nil {
			t.Fatal("observer changed provider policy", r.Operation)
		}
		snapshots++
	}
	p.rewrite = func(response recovery.RPCResponse) recovery.RPCResponse { return response }
	first, e := b.ObserveCoordinatorTask(context.Background(), "owner", s.ID)
	if e != nil {
		t.Fatal(e)
	}
	p.mu.Lock()
	p.task.SourceBytes++
	p.task.SourceDigest = strings.Repeat("a", 64)
	actions := p.actions
	p.mu.Unlock()
	next, e := b.ObserveCoordinatorTask(context.Background(), "owner", s.ID)
	if e != nil {
		t.Fatal(e)
	}
	if first.NativeTask == "" || first.NativeRevision != next.NativeRevision || first.NativeIncarnation != next.NativeIncarnation || actions != 0 || snapshots != 2 {
		t.Fatal("output progress changed task identity or resumed work", first, next, actions)
	}
	logs, e := b.Logs("owner", s.ID, "", 100)
	if e != nil || logs.Recording || logs.Exists {
		t.Fatal("observer enabled recording", logs, e)
	}
	current, _ := b.Get("owner", s.ID)
	if current.CreatedAt != s.CreatedAt || current.State != "connected" {
		t.Fatal("observer changed core terminal lifecycle", current)
	}
	if _, e = b.ObserveCoordinatorTask(context.Background(), "foreign", s.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("another account obtained native task identity", e)
	}
}
func TestCoordinatorTaskObservationRefusesForgedOrSelectorOnlyEvidence(t *testing.T) {
	for _, scenario := range []string{"forged-task", "launch-selector", "replaced-native-session"} {
		t.Run(scenario, func(t *testing.T) {
			b, p, s := coordinatorTaskFixture(t)
			if scenario == "launch-selector" {
				p.nativeEvidence = "launch-selector"
			} else {
				p.rewrite = func(response recovery.RPCResponse) recovery.RPCResponse {
					for i := range response.Events {
						if response.Events[i].Kind == "task" {
							response.Events[i].Task = response.Events[i].Task.Clone()
							if scenario == "forged-task" {
								response.Events[i].Task.TaskID = "forged-task"
							} else {
								response.Events[i].Task.NativeSessionID = "different-native-session"
							}
						}
					}
					return response
				}
			}
			if _, e := b.ObserveCoordinatorTask(context.Background(), "owner", s.ID); !errors.Is(e, ErrCoordinatorTaskEvidence) {
				t.Fatal("unqualified task was adopted", scenario, e)
			}
		})
	}
}
