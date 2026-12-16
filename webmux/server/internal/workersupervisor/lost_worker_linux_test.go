//go:build linux

package workersupervisor

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

type lostFixture struct {
	ticket  Ticket
	spec    executiondomain.Spec
	sum     string
	domain  executiondomain.Identity
	state   State
	units   map[string]map[string]string
	start   string
	answers map[string]error
	full    bool
	probe   lossProbe
}

func newLostFixture(t *testing.T) *lostFixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(dir, "native.sock")
	spec := executiondomain.Spec{Command: []string{"/bin/codex", "app-server", "--listen", "unix://" + native}, Dir: dir}
	sum := strings.Repeat("a", 64)
	ticket, err := PrepareNative(dir, spec, sum)
	if err != nil {
		t.Fatal(err)
	}
	unit := "webmux-work-" + strings.Repeat("c", 32) + ".service"
	domain := executiondomain.Identity{Unit: unit, Invocation: strings.Repeat("d", 32), Boot: "11111111-1111-1111-1111-111111111111", Group: "/user.slice/" + unit, Device: 1, Inode: 2}
	f := &lostFixture{ticket: ticket, spec: spec, sum: sum, domain: domain,
		state: State{Contract: Contract, ID: ticket.ID, Phase: "running", Domain: domain, InputProxy: true},
		units: map[string]map[string]string{
			"webmux-supervisor-" + ticket.ID + ".service": {"LoadState": "not-found", "ActiveState": "inactive"},
			unit: {"LoadState": "loaded", "ActiveState": "failed", "InvocationID": domain.Invocation},
		},
		answers: map[string]error{},
	}
	f.probe = lossProbe{
		boot: func() (string, error) { return domain.Boot, nil },
		unit: func(_ context.Context, name string) (map[string]string, error) {
			if p, ok := f.units[name]; ok {
				return p, nil
			}
			return nil, errors.New("unexpected unit " + name)
		},
		started: func(pid int) (string, error) { return f.start, nil },
		dial: func(_ context.Context, address string) error {
			if err, ok := f.answers[address]; ok {
				return err
			}
			if strings.HasPrefix(address, "@") {
				return syscall.ECONNREFUSED
			}
			return syscall.ENOENT
		},
		populated: func(string) (bool, error) { return f.full, nil },
	}
	f.save(t)
	return f
}

func (f *lostFixture) save(t *testing.T) {
	t.Helper()
	data, err := json.Marshal(f.state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.ticket.Directory, "state.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func (f *lostFixture) verify() error {
	exit, err := verifyLostWorker(context.Background(), f.probe, f.ticket, f.spec, f.sum, f.domain, 4242, "777")
	if err == nil && !exit.Matches(f.ticket, f.domain) {
		return errors.New("loss proof does not match the original worker")
	}
	return err
}

func TestVerifyLostWorkerAcceptsOnlyCompleteSameBootLoss(t *testing.T) {
	f := newLostFixture(t)
	if err := f.verify(); err != nil {
		t.Fatal("complete loss was not recognized", err)
	}
	f.start = "778"
	if err := f.verify(); err != nil {
		t.Fatal("a reused PID with a different start time blocked recovery", err)
	}
	f.units[f.domain.Unit] = map[string]string{"LoadState": "not-found", "ActiveState": "inactive"}
	if err := f.verify(); err != nil {
		t.Fatal("a collected worker unit blocked recovery", err)
	}
	f.units[f.domain.Unit] = map[string]string{"LoadState": "loaded", "ActiveState": "active", "SubState": "exited", "InvocationID": f.domain.Invocation, "ControlGroup": f.domain.Group}
	if err := f.verify(); err != nil {
		t.Fatal("an exited original invocation with an empty group blocked recovery", err)
	}
	if exit, err := VerifyLostWorker(context.Background(), f.ticket, f.spec, f.sum, f.domain, 4242, "777"); err == nil || exit.Matches(f.ticket, f.domain) {
		t.Fatal("host evidence from another boot established same-boot loss")
	}
}

func TestVerifyLostWorkerRefusesLiveOrUncertainOwnership(t *testing.T) {
	cases := map[string]func(*lostFixture){
		"original process alive": func(f *lostFixture) { f.start = "777" },
		"supervisor answers":     func(f *lostFixture) { f.answers[address(f.ticket.ID)] = nil },
		"native endpoint reused": func(f *lostFixture) {
			f.answers[nativeTarget(f.spec)] = nil
		},
		"native endpoint unreadable": func(f *lostFixture) {
			f.answers[nativeTarget(f.spec)] = syscall.EACCES
		},
		"supervisor unit running": func(f *lostFixture) {
			f.units["webmux-supervisor-"+f.ticket.ID+".service"] = map[string]string{"LoadState": "loaded", "ActiveState": "active", "ControlGroup": "/x"}
		},
		"worker unit running": func(f *lostFixture) {
			f.units[f.domain.Unit] = map[string]string{"LoadState": "loaded", "ActiveState": "active", "SubState": "running", "InvocationID": f.domain.Invocation, "ControlGroup": f.domain.Group}
		},
		"worker group populated": func(f *lostFixture) {
			f.units[f.domain.Unit] = map[string]string{"LoadState": "loaded", "ActiveState": "active", "SubState": "exited", "InvocationID": f.domain.Invocation, "ControlGroup": f.domain.Group}
			f.full = true
		},
		"worker unit name reused": func(f *lostFixture) {
			f.units[f.domain.Unit] = map[string]string{"LoadState": "loaded", "ActiveState": "failed", "InvocationID": strings.Repeat("e", 32)}
		},
		"stopping worker unit": func(f *lostFixture) {
			f.units[f.domain.Unit] = map[string]string{"LoadState": "loaded", "ActiveState": "deactivating", "InvocationID": f.domain.Invocation, "ControlGroup": f.domain.Group}
		},
		"manager unavailable": func(f *lostFixture) { delete(f.units, f.domain.Unit) },
		"different boot":      func(f *lostFixture) { f.probe.boot = func() (string, error) { return "other", nil } },
		"process unreadable": func(f *lostFixture) {
			f.probe.started = func(int) (string, error) { return "", syscall.EACCES }
		},
		"handoff fenced": func(f *lostFixture) { f.state.InputFenced = true },
		"handoff bound": func(f *lostFixture) {
			f.state.Binding = &Binding{}
		},
		"freeze started": func(f *lostFixture) { f.state.Phase = "freeze-pending" },
		"stop receipt":   func(f *lostFixture) { f.state.Receipt = &executiondomain.StopReceipt{} },
		"different domain": func(f *lostFixture) {
			f.state.Domain.Invocation = strings.Repeat("f", 32)
		},
		"different executable": func(f *lostFixture) { f.sum = strings.Repeat("b", 64) },
		"invalid unit":         func(f *lostFixture) { f.domain.Unit = "--user.service"; f.state.Domain = f.domain },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := newLostFixture(t)
			mutate(f)
			f.save(t)
			if err := f.verify(); !errors.Is(err, ErrRetained) {
				t.Fatal("recovery accepted uncertain ownership", err)
			}
		})
	}
	t.Run("missing state", func(t *testing.T) {
		f := newLostFixture(t)
		if err := os.Remove(filepath.Join(f.ticket.Directory, "state.json")); err != nil {
			t.Fatal(err)
		}
		if err := f.verify(); !errors.Is(err, ErrRetained) {
			t.Fatal("recovery accepted a supervisor without retained state", err)
		}
	})
}

func TestLostWorkerHostProbes(t *testing.T) {
	start, err := processStart(os.Getpid())
	if err != nil || start == "" || start == "0" {
		t.Fatal("could not read this process start time", start, err)
	}
	if _, err := strconv.ParseUint(start, 10, 64); err != nil {
		t.Fatal("start time is not numeric", start)
	}
	if missing, err := processStart(1 << 30); err != nil || missing != "" {
		t.Fatal("an absent PID was not reported as absent", missing, err)
	}
	dir := t.TempDir()
	socket := filepath.Join(dir, "s.sock")
	if err := hostLoss.dial(context.Background(), socket); !errors.Is(err, syscall.ENOENT) {
		t.Fatal("missing endpoint was not reported as absent", err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	if err := hostLoss.dial(context.Background(), socket); err != nil {
		t.Fatal("live endpoint did not answer", err)
	}
	listener.Close()
	if populated, err := hostLoss.populated("/webmux-test-absent-" + strings.Repeat("0", 8)); err != nil || populated {
		t.Fatal("an absent group was reported as populated", err)
	}
	for _, unit := range []string{"webmux-work-" + strings.Repeat("a", 32) + ".service"} {
		if !workUnit(unit) {
			t.Fatal("rejected a worker unit name")
		}
	}
	for _, unit := range []string{"webmux-work-x.service", "webmux-supervisor-" + strings.Repeat("a", 32) + ".service", "webmux-work-" + strings.Repeat("A", 32) + ".service"} {
		if workUnit(unit) {
			t.Fatal("accepted an unexpected unit name", unit)
		}
	}
}
