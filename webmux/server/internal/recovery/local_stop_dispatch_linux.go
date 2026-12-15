package recovery

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func localStopWorkload(ctx context.Context, request RPCRequest) (RPCResponse, error) {
	a := request.Action
	resume := request.Operation == "local-stop-continue"
	dispatch := request.Operation == "local-stop" || resume
	if a == nil || a.Kind != "stop" || !nativeUUID.MatchString(a.ID) ||
		!validBootDigest(a.Instance) || dispatch && !a.Confirm {
		return RPCResponse{}, errors.New("invalid local stop confirmation")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result := RPCResponse{Protocol: 1, Outcome: "uncertain", Error: "the original terminal stop is not confirmed"}
	_, err := withAuthenticatedHostState(request.SessionID, request.Key, false, func(root *os.Root, cache string, state *HostState, missing bool) (func() error, error) {
		write := func(change func(*HostState) error) error {
			// Linux completes the publication barrier under the state lock.
			_, err := publishHostState(root, cache, request.SessionID, state, missing, true, change, false)
			return err
		}
		intent := state.LinuxStop
		initial := intent == nil
		if intent != nil {
			if intent.ID != a.ID || intent.Selection != a.Instance {
				return nil, errors.New("a different local stop is already recorded")
			}
			// Ordinary repeats inspect. Only deliberate continuation can act
			// again, and only against the same pinned scope.
			dispatch = resume
		} else {
			if !dispatch {
				return nil, errors.New("there is no saved local stop to inspect")
			}
			selection, err := verifyLocalStopSelection(ctx, request.SessionID, state.LinuxWorkload)
			if err != nil || selection != a.Instance {
				return nil, errors.New("the original terminal changed; refresh the stop preview")
			}
			intent = &linuxStopIntent{ID: a.ID, Selection: a.Instance, Owner: *state.LinuxWorkload}
		}
		if !intent.Stopped {
			stopped, err := false, error(nil)
			if resume && !initial {
				// Record an already-ended scope without sending another kill.
				stopped, err = stopOrInspectScope(ctx, request.SessionID, intent.Owner, false, nil)
				if err != nil {
					return nil, err
				}
			}
			if !stopped {
				stopped, err = stopOrInspectScope(ctx, request.SessionID, intent.Owner, dispatch, func() error {
					if err := write(func(state *HostState) error {
						state.LinuxStop = intent
						return nil
					}); err != nil {
						return err
					}
					if initial {
						selection, err := verifyLocalStopSelection(ctx, request.SessionID, &intent.Owner)
						if err != nil || selection != intent.Selection {
							return errors.New("the original terminal changed before stop dispatch")
						}
					}
					return nil
				})
			}
			if err != nil || !stopped {
				return nil, err
			}
			if err := write(func(state *HostState) error {
				state.LinuxStop.Stopped = true
				return nil
			}); err != nil {
				return nil, err
			}
		}
		result.Outcome, result.Error = "stopped", ""
		return nil, nil
	})
	return result, err
}

func stopOrInspectScope(ctx context.Context, id string, owner linuxWorkloadIdentity, dispatch bool, prepare func() error) (bool, error) {
	boot := currentExecutionBoot()
	if !boot.valid() || !owner.Boot.valid() || boot.Host != owner.Boot.Host ||
		!strings.HasPrefix(owner.Unit, "webmux-terminal-"+id+"-") ||
		!path.IsAbs(owner.Group) || path.Clean(owner.Group) != owner.Group || path.Base(owner.Group) != owner.Unit {
		return false, errors.New("the saved terminal scope could not be verified")
	}
	if owner.Boot.restartedOn(boot) {
		return !dispatch, nil
	}
	const mount = "/sys/fs/cgroup"
	var stat unix.Stat_t
	if err := unix.Stat(mount, &stat); err != nil || uint64(stat.Dev) != owner.Device || stat.Ino != owner.MountInode {
		return false, errors.New("the original cgroup filesystem could not be verified")
	}
	group, err := unix.Open(mount+owner.Group, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if !dispatch && errors.Is(err, unix.ENOENT) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer unix.Close(group)
	if err := unix.Fstat(group, &stat); err != nil || uint64(stat.Dev) != owner.Device || stat.Ino != owner.Inode {
		return false, errors.New("the original terminal cgroup was replaced")
	}
	if dispatch {
		kill, err := unix.Openat(group, "cgroup.kill", unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if err != nil {
			return false, err
		}
		defer unix.Close(kill)
		if err := prepare(); err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if count, err := unix.Write(kill, []byte("1")); err != nil || count != 1 {
			return false, errors.New("the original terminal cgroup did not acknowledge stop")
		}
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		empty, err := scopeIsEmpty(group)
		if err != nil {
			// systemd can remove the empty unit between opening cgroup.events
			// and reading it. Removal of the original group also proves exit.
			var current unix.Stat_t
			if errors.Is(unix.Stat(mount+owner.Group, &current), unix.ENOENT) {
				return true, nil
			}
		}
		if empty || err != nil || !dispatch {
			return empty, err
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-tick.C:
		}
	}
}

func scopeIsEmpty(group int) (bool, error) {
	events, err := unix.Openat(group, "cgroup.events", unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENODEV) {
		var stat unix.Stat_t
		if unix.Fstat(group, &stat) == nil && stat.Nlink == 0 {
			return true, nil
		}
	}
	if err != nil {
		return false, err
	}
	file := os.NewFile(uintptr(events), "cgroup.events")
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(body), "\n") {
		if line == "populated 0" || line == "populated 1" {
			return line == "populated 0", nil
		}
	}
	return false, errors.New("the kernel did not report terminal scope population")
}
