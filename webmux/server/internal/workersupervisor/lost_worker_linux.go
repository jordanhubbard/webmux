//go:build linux

package workersupervisor

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

// lossProbe isolates host observations so each refusal can be tested without
// a systemd user manager. Production uses hostLoss.
type lossProbe struct {
	boot      func() (string, error)
	unit      func(ctx context.Context, unit string) (map[string]string, error)
	started   func(pid int) (string, error)
	dial      func(ctx context.Context, address string) error
	populated func(group string) (bool, error)
}

var hostLoss = lossProbe{
	boot: func() (string, error) {
		raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		return strings.TrimSpace(string(raw)), err
	},
	unit: func(ctx context.Context, unit string) (map[string]string, error) {
		out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", unit,
			"-p", "LoadState", "-p", "ActiveState", "-p", "SubState", "-p", "InvocationID", "-p", "ControlGroup").Output()
		if err != nil {
			return nil, err
		}
		result := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if key, value, ok := strings.Cut(line, "="); ok {
				result[key] = value
			}
		}
		return result, nil
	},
	started: processStart,
	dial: func(ctx context.Context, address string) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", address)
		if err == nil {
			conn.Close()
		}
		return err
	},
	populated: func(group string) (bool, error) {
		raw, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", group, "cgroup.events"))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return true, err
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if value, ok := strings.CutPrefix(line, "populated "); ok {
				return value != "0", nil
			}
		}
		return true, ErrRetained
	},
}

// processStart returns field 22 of /proc/pid/stat, or "" for an absent PID.
func processStart(pid int) (string, error) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	end := strings.LastIndexByte(string(raw), ')')
	if end < 0 {
		return "", ErrRetained
	}
	fields := strings.Fields(string(raw)[end+1:])
	if len(fields) < 20 {
		return "", ErrRetained
	}
	return fields[19], nil
}

// VerifyLostWorker establishes same-boot loss when the original supervisor no
// longer answers. Its retained state must still record an unfenced running
// worker with no handoff binding or stop receipt. The supervisor and worker
// units must hold no processes. The exact app-server PID and start time must
// be absent, and no listener may answer the supervisor, native or input
// endpoints. Any reused or unreadable observation refuses. Like VerifyWorkerExit,
// the result confers no authority to replay or continue work.
func VerifyLostWorker(ctx context.Context, ticket Ticket, spec executiondomain.Spec, binary string, domain executiondomain.Identity, pid int, startTicks string) (WorkerExit, error) {
	return verifyLostWorker(ctx, hostLoss, ticket, spec, binary, domain, pid, startTicks)
}

func verifyLostWorker(ctx context.Context, probe lossProbe, ticket Ticket, spec executiondomain.Spec, binary string, domain executiondomain.Identity, pid int, startTicks string) (WorkerExit, error) {
	var empty WorkerExit
	retained, err := Lookup(ticket.Directory, spec, binary)
	if err != nil || retained != ticket || pid <= 1 || startTicks == "" || !workUnit(domain.Unit) ||
		!hexadecimal(domain.Invocation, 16) || !filepath.IsAbs(domain.Group) || filepath.Clean(domain.Group) != domain.Group || domain.Group == "/" {
		return empty, ErrRetained
	}
	nativeSocket := nativeTarget(spec)
	if nativeSocket == "" {
		return empty, ErrRetained
	}
	root, err := os.OpenRoot(ticket.Directory)
	if err != nil {
		return empty, ErrRetained
	}
	defer root.Close()
	var config launch
	var state State
	if readPrivate(root, "launch.json", &config) != nil || config.ID != ticket.ID ||
		readPrivate(root, "state.json", &state) != nil || state.Contract != Contract || state.ID != ticket.ID ||
		state.Domain != domain || state.Phase != "running" || state.Binding != nil || state.Receipt != nil || state.InputFenced {
		return empty, ErrRetained
	}
	if boot, err := probe.boot(); err != nil || boot != domain.Boot {
		return empty, ErrRetained
	}
	for _, endpoint := range []string{address(ticket.ID), nativeSocket, config.InputSocket} {
		if endpoint == "" {
			continue
		}
		if err := probe.dial(ctx, endpoint); !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, syscall.ENOENT) {
			return empty, ErrRetained
		}
	}
	if !unitEmpty(ctx, probe, "webmux-supervisor-"+ticket.ID+".service", executiondomain.Identity{}) ||
		!unitEmpty(ctx, probe, domain.Unit, domain) {
		return empty, ErrRetained
	}
	if started, err := probe.started(pid); err != nil || started == startTicks {
		return empty, ErrRetained
	}
	return WorkerExit{ticket: ticket, domain: domain}, nil
}

func workUnit(unit string) bool {
	name, ok := strings.CutSuffix(unit, ".service")
	name, prefixed := strings.CutPrefix(name, "webmux-work-")
	return ok && prefixed && hexadecimal(name, 16)
}

// unitEmpty accepts a garbage-collected unit, a stopped unit without a control
// group, or (for the worker) the original invocation whose exited cgroup is
// unpopulated. A different invocation under the original name refuses.
func unitEmpty(ctx context.Context, probe lossProbe, unit string, original executiondomain.Identity) bool {
	p, err := probe.unit(ctx, unit)
	if err != nil {
		return false
	}
	if p["LoadState"] == "not-found" {
		return p["ActiveState"] == "inactive" && p["InvocationID"] == "" && p["ControlGroup"] == ""
	}
	if p["LoadState"] != "loaded" {
		return false
	}
	if original.Invocation != "" && p["InvocationID"] != "" && p["InvocationID"] != original.Invocation {
		return false
	}
	switch p["ActiveState"] {
	case "inactive", "failed":
		return p["ControlGroup"] == ""
	case "active":
		if original.Invocation == "" || p["SubState"] != "exited" || p["InvocationID"] != original.Invocation ||
			(p["ControlGroup"] != "" && p["ControlGroup"] != original.Group) {
			return false
		}
		populated, err := probe.populated(original.Group)
		return err == nil && !populated
	}
	return false
}
