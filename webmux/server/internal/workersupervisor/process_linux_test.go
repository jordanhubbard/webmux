//go:build linux

package workersupervisor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

// The subprocess uses the same exported Run entry point as the installed
// binary. It is a real independent user service, not a controller goroutine.
func TestSupervisorProcessEntry(t *testing.T) {
	if os.Getenv("WEBMUX_SUPERVISOR_TEST_HELPER") != "private-fixture" {
		t.Skip("internal subprocess entry")
	}
	if err := Run(context.Background(), []string{os.Args[len(os.Args)-1]}); err != nil {
		t.Fatal(err)
	}
}

type lostReply struct{ base http.RoundTripper }

func (l lostReply) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := l.base.RoundTrip(r)
	if err == nil && r.URL.Path == "/v1/stop" {
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		return nil, errors.New("fixture discarded successful stop reply")
	}
	return response, err
}

func TestSupervisorIndependentLifetimeAndLostStopReply(t *testing.T) {
	runSupervisorProcess(t, false)
}

func TestSupervisorDeathRetainsUncertaintyAndDoesNotRelaunch(t *testing.T) {
	runSupervisorProcess(t, true)
}

func runSupervisorProcess(t *testing.T, loseWitness bool) {
	if os.Getenv("WEBMUX_QUALIFY_SUPERVISOR") != "private-fixture" {
		t.Skip("requires real user-systemd/cgroup-v2 fixture")
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	var err error
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	work, store, home, other := filepath.Join(root, "work"), filepath.Join(root, "supervisor"), filepath.Join(root, "native-home"), filepath.Join(root, "other")
	for _, dir := range []string{work, store, home, other} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(root, "counter.py")
	if err = os.WriteFile(script, []byte(`import os, pathlib, subprocess, sys, time
root=pathlib.Path(sys.argv[1])
kind='child' if '--child' in sys.argv else 'main'
if kind=='main':
    subprocess.Popen([sys.executable,__file__,str(root),'--child'],start_new_session=True,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
(root/(kind+'.pid')).write_text(str(os.getpid()))
count=0
while True:
    count+=1
    temporary=root/(kind+'.tmp')
    temporary.write_text(str(count))
    temporary.replace(root/(kind+'.progress'))
    time.sleep(.02)
`), 0600); err != nil {
		t.Fatal(err)
	}
	python := "/usr/bin/python3"
	sum, err := executableSHA(python)
	if err != nil {
		t.Fatal(err)
	}
	spec := executiondomain.Spec{Command: []string{python, script, work}, Dir: work, Environment: map[string]string{"HOME": home}}
	ticket, err := Prepare(store, spec, sum)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := Prepare(store, spec, sum); err != nil || again != ticket {
		t.Fatal("prepare reply could not reconcile", again, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client, err := start(ctx, ticket, self, []string{"-test.run=^TestSupervisorProcessEntry$", "-test.timeout=45s", "--"}, map[string]string{"WEBMUX_SUPERVISOR_TEST_HELPER": "private-fixture"})
	if err != nil {
		t.Fatal("independent supervisor launch", err)
	}
	t.Cleanup(func() {
		client.Close()
		cleanup, done := context.WithTimeout(context.Background(), 8*time.Second)
		defer done()
		// Fixture-only cleanup cannot be used as source-stop evidence.
		rootHandle, e := os.OpenRoot(store)
		if e == nil {
			var state State
			if readPrivate(rootHandle, "state.json", &state) == nil && state.Domain.Unit != "" {
				exec.CommandContext(cleanup, "systemctl", "--user", "stop", state.Domain.Unit).Run()
			}
			rootHandle.Close()
		}
		exec.CommandContext(cleanup, "systemctl", "--user", "stop", "webmux-supervisor-"+ticket.ID+".service").Run()
	})
	unrelated, err := executiondomain.Launch(ctx, executiondomain.Spec{Command: []string{python, script, other}, Dir: other})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		exec.CommandContext(cleanup, "systemctl", "--user", "stop", unrelated.Identity().Unit).Run()
		unrelated.Close()
	})
	read := func(dir, kind string) string {
		raw, _ := os.ReadFile(filepath.Join(dir, kind+".progress"))
		return string(raw)
	}
	for read(work, "child") == "" || read(work, "main") == "" || read(other, "child") == "" {
		select {
		case <-ctx.Done():
			t.Fatal("fixture counters did not start")
		case <-time.After(20 * time.Millisecond):
		}
	}
	binding := Binding{Handoff: "independent-supervisor-handoff", Task: strings.Repeat("a", 64), Scope: strings.Repeat("b", 64), NativeInstance: strings.Repeat("c", 64), Fence: 7}
	frozen, err := client.Freeze(ctx, binding)
	if err != nil || frozen.Phase != "frozen" {
		t.Fatal(frozen, err)
	}
	mainBefore, childBefore, otherBefore := read(work, "main"), read(work, "child"), read(other, "child")
	client.Close() // The original HTTP/controller connection no longer exists.
	client, err = Open(ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	observed, err := client.State(ctx)
	if err != nil || observed.Domain != frozen.Domain || observed.Phase != "frozen" || observed.Binding == nil || *observed.Binding != binding {
		t.Fatal("controller reconnect lost original lifetime witness", observed, err)
	}
	guard, err := executiondomain.ObserveFrozen(ctx, frozen.Domain)
	if err != nil {
		t.Fatal("fresh read-only checkpoint guard", err)
	}
	defer guard.Close()
	rollout := "sessions/2026/12/08/rollout-supervisor-fixture.jsonl"
	if err = os.MkdirAll(filepath.Join(home, filepath.Dir(rollout)), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(home, rollout), []byte("{\"type\":\"session_meta\",\"payload\":{\"id\":\"supervisor-fixture-thread\"}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	goal := handoffcheckpoint.Goal{Thread: "supervisor-fixture-thread", Created: 100, Objective: "Continue the exact original local counter task and required validation.", Status: "paused", Tokens: 19, Seconds: 7}
	nativeRevision, _ := json.Marshal([]any{goal.Thread, "goal:100", digest([]byte(goal.Objective))})
	info, err := os.Stat(work)
	if err != nil {
		t.Fatal(err)
	}
	capsule, err := handoffcheckpoint.Capture(ctx, filepath.Join(store, "capsules"), handoffcheckpoint.Source{Binding: handoffcheckpoint.Binding{Task: binding.Task, Owner: "fixture-owner", SourceNode: strings.Repeat("d", 32), Thread: goal.Thread, OriginalGoal: "goal:100", CurrentGoal: "goal:100", NativeRevision: digest(nativeRevision), NativeIncarnation: binding.NativeInstance, ScopeSHA256: binding.Scope}, Accounting: handoffcheckpoint.Accounting{Original: goal, Current: goal}, Directory: work, ExpectedDirectory: info, NativeHome: home, Rollout: rollout}, guard.CheckFrozen)
	if err != nil {
		t.Fatal("actual checkpoint capture under retained freeze", err)
	}
	sealed, err := client.Seal(ctx, binding, capsule.Receipt.SHA256, capsule.Receipt.AccountingSHA256)
	if err != nil || sealed.Phase != "sealed" {
		t.Fatal(sealed, err)
	}
	if loseWitness {
		if err = exec.CommandContext(ctx, "systemctl", "--user", "stop", "webmux-supervisor-"+ticket.ID+".service").Run(); err != nil {
			t.Fatal(err)
		}
		client.Close()
		client, err = Open(ticket)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if state, err := client.State(ctx); err == nil || state.Receipt != nil {
			t.Fatal("dead supervisor's stale file became termination proof", state, err)
		}
		if err = Run(ctx, []string{ticket.Directory}); !errors.Is(err, ErrRetained) {
			t.Fatal("missing supervisor was replaced by a new execution", err)
		}
		time.Sleep(200 * time.Millisecond)
		if guard.CheckFrozen() != nil || read(work, "main") != mainBefore || read(work, "child") != childBefore || read(other, "child") == otherBefore {
			t.Fatal("supervisor loss changed frozen source or unrelated work")
		}
		t.Log("lost independent witness retained uncertainty: stale sealed state was not stop proof, source stayed frozen, no helper/execution relaunch, unrelated work continued")
		return
	}
	client.http.Transport = lostReply{base: client.transport}
	if _, err = client.Stop(ctx, binding, sealed.Checkpoint, sealed.Accounting); err == nil {
		t.Fatal("fixture did not discard stop response")
	}
	client.Close()
	client, err = Open(ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	stopped, err := client.State(ctx)
	if err != nil || !stopped.stopped(ticket) {
		t.Fatal("lost stop reply did not reconcile", stopped, err)
	}
	time.Sleep(200 * time.Millisecond)
	if read(work, "main") != mainBefore || read(work, "child") != childBefore || read(other, "child") == otherBefore {
		t.Fatal("freeze/stop changed source progress or interrupted unrelated work")
	}
	again, err := client.State(ctx)
	if err != nil || !reflect.DeepEqual(again, stopped) {
		t.Fatal("persisted receipt changed after helper retirement", again, err)
	}
	// The exclusive start marker must prevent relaunch even after the helper
	// has retired and the old source process/cgroup no longer exists.
	if err = Run(ctx, []string{ticket.Directory}); !errors.Is(err, ErrRetained) {
		t.Fatal("retired supervisor relaunched execution", err)
	}
	t.Log("independent supervisor retained original cgroup witness across controller disconnect; captured real non-Git progress/accounting; source and detached child stayed frozen through verified stop; unrelated counter continued; discarded stop reply recovered from durable receipt without relaunch")
}
