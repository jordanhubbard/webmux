package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func linuxWorkloadAt(pid int, unit string) (linuxWorkloadIdentity, error) {
	var identity linuxWorkloadIdentity
	if pid <= 1 || unit == "" {
		return identity, errors.New("invalid local terminal scope")
	}
	boot := currentExecutionBoot()
	if !boot.valid() {
		return identity, errors.New("local terminal boot could not be verified")
	}
	birth, state, err := linuxProcessState(pid)
	if err != nil || state == "Z" {
		return identity, errors.New("local terminal process could not be verified")
	}
	membership, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return identity, err
	}
	group, ok := strings.CutPrefix(strings.TrimSpace(string(membership)), "0::")
	if !ok || !path.IsAbs(group) || path.Clean(group) != group || path.Base(group) != unit {
		return identity, errors.New("terminal process does not belong to the selected scope")
	}
	var stat, mount unix.Stat_t
	if err := unix.Stat("/sys/fs/cgroup", &mount); err != nil {
		return identity, errors.New("local terminal cgroup mount could not be verified")
	}
	if err := unix.Stat("/sys/fs/cgroup"+group, &stat); err != nil || stat.Ino == 0 || stat.Dev != mount.Dev {
		return identity, errors.New("local terminal cgroup could not be verified")
	}
	if current, state, err := linuxProcessState(pid); err != nil || current != birth || state == "Z" {
		return identity, errors.New("local terminal process changed during verification")
	}
	return linuxWorkloadIdentity{Boot: *boot, Unit: unit, Group: group, Device: uint64(stat.Dev), MountInode: mount.Ino, Inode: stat.Ino, PID: pid, Birth: birth}, nil
}

func recordLinuxWorkload(id, key, unit string) {
	identity, err := linuxWorkloadAt(os.Getpid(), unit)
	if err != nil {
		return
	}
	_, _ = updateHostStateWithDurability(id, key, false, true, func(state *HostState) error {
		if state.LinuxStop == nil {
			state.LinuxWorkload = &identity
		}
		return nil
	})
}

func localStopSelection(ctx context.Context, id, key string) (string, error) {
	state, err := updateHostStateWithDurability(id, key, false, true, nil)
	if err != nil {
		return "", err
	}
	if state.LinuxStop != nil {
		return "", errors.New("this local terminal has a saved stop request")
	}
	return verifyLocalStopSelection(ctx, id, state.LinuxWorkload)
}

func verifyLocalStopSelection(ctx context.Context, id string, owner *linuxWorkloadIdentity) (string, error) {
	if owner == nil || !strings.HasPrefix(owner.Unit, "webmux-terminal-"+id+"-") {
		return "", errors.New("this terminal has no saved dedicated scope")
	}
	target, _, err := liveRestartTarget(ctx, id)
	if err != nil {
		return "", err
	}
	pid, err := strconv.Atoi(strings.Split(target, "|")[5])
	if err != nil || pid != owner.PID {
		return "", errors.New("terminal pane no longer belongs to the saved workload")
	}
	current, err := linuxWorkloadAt(pid, owner.Unit)
	if err != nil || current != *owner {
		return "", errors.New("terminal workload scope no longer matches saved ownership")
	}
	proof, err := json.Marshal(owner)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id+"|"+target+"|"+string(proof)))), nil
}
