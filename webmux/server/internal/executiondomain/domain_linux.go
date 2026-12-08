//go:build linux

package executiondomain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Domain retains an open cgroup.events descriptor. It deliberately has no
// constructor from Identity: a path/name/PID found after restart is not proof
// of ownership of the original kernel object.
type Domain struct {
	mu        sync.Mutex
	identity  Identity
	events    *os.File
	run       func(context.Context, ...string) (string, error)
	boot      func() (string, error)
	attempted bool
	receipt   *StopReceipt
}

func bootID() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b)), err
}

func manager(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	// No diagnostic output is returned to a model or included in an error:
	// manager properties/command lines may contain private workspace information.
	b, err := cmd.Output()
	return strings.TrimSpace(string(b)), err
}

func properties(ctx context.Context, run func(context.Context, ...string) (string, error), unit string) (map[string]string, error) {
	out, err := run(ctx, "show", unit, "-p", "InvocationID", "-p", "ControlGroup", "-p", "ActiveState", "-p", "KillMode", "-p", "Restart", "-p", "Transient")
	if err != nil {
		return nil, err
	}
	result := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			result[key] = value
		}
	}
	return result, nil
}

func validEnvironmentName(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// Launch creates a transient user service, separate from WebMux and from shared
// tmux provider scopes. Restart=no prevents reanimation after stop; control-group
// kills local descendants even when their process groups/session IDs differ.
// A non-nil Domain returned with an error may own a started worker; retain it for
// inspection/cleanup. No caller may silently fall back to an unmanaged launch.
func Launch(ctx context.Context, spec Spec) (*Domain, error) {
	if len(spec.Command) == 0 || !filepath.IsAbs(spec.Command[0]) || !filepath.IsAbs(spec.Dir) {
		return nil, errors.New("managed worker requires an absolute executable and workspace")
	}
	if _, err := os.Stat("/sys/fs/cgroup/cgroup.controllers"); err != nil {
		return nil, ErrUnsupported
	}
	boot, err := bootID()
	if err != nil || boot == "" {
		return nil, ErrUnsupported
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	unit := "webmux-work-" + hex.EncodeToString(nonce[:]) + ".service"
	args := []string{"--user", "--quiet", "--unit=" + unit, "--property=Type=exec", "--property=RemainAfterExit=yes", "--property=KillMode=control-group", "--property=Restart=no", "--property=TimeoutStopSec=5s", "--working-directory=" + spec.Dir}
	env := os.Environ()
	names := make([]string, 0, len(spec.Environment))
	for name, value := range spec.Environment {
		if !validEnvironmentName(name) || strings.ContainsRune(value, '\x00') {
			return nil, errors.New("invalid managed worker environment")
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		// Values travel through the launcher's environment, never process argv.
		args = append(args, "--setenv="+name)
		prefix := name + "="
		filtered := env[:0]
		for _, value := range env {
			if !strings.HasPrefix(value, prefix) {
				filtered = append(filtered, value)
			}
		}
		env = append(filtered, prefix+spec.Environment[name])
	}
	args = append(append(args, "--"), spec.Command...)
	d := &Domain{identity: Identity{Unit: unit, Boot: boot}, run: manager, boot: bootID}
	cmd := exec.CommandContext(ctx, "systemd-run", args...)
	cmd.Env = env
	if err = cmd.Run(); err != nil {
		return d, fmt.Errorf("managed worker launch is uncertain: %w", err)
	}
	p, err := properties(ctx, d.run, unit)
	if err != nil {
		return d, ErrUncertain
	}
	group := p["ControlGroup"]
	if p["ActiveState"] != "active" || p["Transient"] != "yes" || p["KillMode"] != "control-group" || p["Restart"] != "no" || len(p["InvocationID"]) != 32 || !strings.HasPrefix(group, "/") || filepath.Clean(group) != group || group == "/" {
		return d, ErrIdentity
	}
	d.identity.Invocation, d.identity.Group = p["InvocationID"], group
	fd, err := os.Open("/sys/fs/cgroup" + group + "/cgroup.events")
	if err != nil {
		return d, ErrUncertain
	}
	d.events = fd
	info, err := fd.Stat()
	if err != nil {
		return d, ErrUncertain
	}
	stat := info.Sys().(*syscall.Stat_t)
	d.identity.Device, d.identity.Inode = uint64(stat.Dev), stat.Ino
	value, err := readEvents(fd)
	if err != nil || value["populated"] != "1" {
		return d, ErrUncertain
	}
	return d, nil
}

func (d *Domain) Identity() Identity {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.identity
}

func readEvents(file *os.File) (map[string]string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return nil, err
	}
	if len(b) > 4096 {
		return nil, ErrUncertain
	}
	result := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		parts := strings.Fields(line)
		if len(parts) == 2 {
			result[parts[0]] = parts[1]
		}
	}
	return result, nil
}

// Stop requires the caller's durable handoff freeze before this operation. It
// never retries a possibly sent stop. A lost response requires reconciliation,
// and cannot be promoted to success from a missing unit, expired lease or PID.
func (d *Domain) Stop(ctx context.Context) (StopReceipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.receipt != nil {
		return *d.receipt, nil
	}
	if d.attempted || d.events == nil {
		return StopReceipt{}, ErrUncertain
	}
	boot, err := d.boot()
	if err != nil || boot != d.identity.Boot {
		return StopReceipt{}, ErrIdentity
	}
	p, err := properties(ctx, d.run, d.identity.Unit)
	if err != nil {
		return StopReceipt{}, ErrUncertain
	}
	if p["InvocationID"] != d.identity.Invocation || p["ControlGroup"] != d.identity.Group || p["ActiveState"] != "active" || p["Transient"] != "yes" || p["KillMode"] != "control-group" || p["Restart"] != "no" {
		return StopReceipt{}, ErrIdentity
	}
	// Verify the pinned file is still populated immediately before issuing stop.
	// An already removed object does not qualify even if the pathname reappears.
	before, err := readEvents(d.events)
	if err != nil || before["populated"] != "1" {
		return StopReceipt{}, ErrUncertain
	}
	d.attempted = true
	if _, err = d.run(ctx, "stop", d.identity.Unit); err != nil {
		return StopReceipt{}, ErrUncertain
	}
	if boot, err = d.boot(); err != nil || boot != d.identity.Boot {
		return StopReceipt{}, ErrIdentity
	}
	value, err := readEvents(d.events)
	verification := "pinned-cgroup-empty-after-manager-stop"
	if errors.Is(err, syscall.ENODEV) {
		// cgroup v2 removes an object only after it has no live members or
		// descendant groups. ENODEV on this *previously populated, held FD*
		// identifies removal of that object, unlike ENOENT on a path lookup.
		verification = "pinned-cgroup-removed-after-manager-stop"
	} else if err != nil || value["populated"] != "0" {
		return StopReceipt{}, ErrUncertain
	}
	receipt := StopReceipt{Source: d.identity, VerifiedAt: time.Now().UTC(), Verification: verification}
	d.receipt = &receipt
	return receipt, nil
}

// Close releases observation only; it must not kill a worker on WebMux shutdown.
func (d *Domain) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.events == nil {
		return nil
	}
	err := d.events.Close()
	d.events = nil
	return err
}
