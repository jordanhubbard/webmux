//go:build linux

package executiondomain

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// Observation restores read-only identity/liveness checks after WebMux restart.
// It deliberately has no Freeze, Stop or stop-receipt methods. Reopening a path
// cannot recover the original lifetime witness or prove absence of execution.
type Observation struct {
	mu       sync.Mutex
	identity Identity
	events   *os.File
	boot     func() (string, error)
}

func observableIdentity(id Identity) bool {
	nonce := strings.TrimSuffix(strings.TrimPrefix(id.Unit, "webmux-work-"), ".service")
	unit, err := hex.DecodeString(nonce)
	invocation, invocationErr := hex.DecodeString(id.Invocation)
	return err == nil && len(unit) == 16 && nonce == strings.ToLower(nonce) && id.Unit == "webmux-work-"+nonce+".service" && invocationErr == nil && len(invocation) == 16 && id.Invocation == strings.ToLower(id.Invocation) && id.Boot != "" && len(id.Boot) <= 64 && !strings.ContainsAny(id.Boot, "\x00\r\n") && filepath.IsAbs(id.Group) && filepath.Clean(id.Group) == id.Group && filepath.Base(id.Group) == id.Unit && id.Device != 0 && id.Inode != 0
}

// Observe verifies a still-running original service. Changed boot, invocation,
// cgroup object or service policy is a refusal, never automatic adoption. The
// caller must additionally bind the actual native socket peer/process birth and
// executable. Frozen sources stay unavailable to native RPCs until their durable
// migration controller reconciles them; this function never thaws anything.
func Observe(ctx context.Context, id Identity) (*Observation, error) {
	return observe(ctx, id, "/sys/fs/cgroup", manager, bootID)
}

// ObserveFrozen restores read-only checkpoint guards while an independent
// supervisor retains the original lifetime witness. It neither establishes a
// freeze nor provides stop authority. Every guard still checks the pinned object.
func ObserveFrozen(ctx context.Context, id Identity) (*Observation, error) {
	return observeAt(ctx, id, "/sys/fs/cgroup", manager, bootID, "1")
}

func observe(ctx context.Context, id Identity, base string, run func(context.Context, ...string) (string, error), boot func() (string, error)) (*Observation, error) {
	return observeAt(ctx, id, base, run, boot, "0")
}

func observeAt(ctx context.Context, id Identity, base string, run func(context.Context, ...string) (string, error), boot func() (string, error), frozen string) (*Observation, error) {
	if !observableIdentity(id) {
		return nil, ErrIdentity
	}
	current, err := boot()
	if err != nil || current != id.Boot {
		return nil, ErrIdentity
	}
	p, err := properties(ctx, run, id.Unit)
	if err != nil {
		return nil, ErrUncertain
	}
	if p["InvocationID"] != id.Invocation || p["ControlGroup"] != id.Group || p["ActiveState"] != "active" || p["Transient"] != "yes" || p["KillMode"] != "control-group" || p["Restart"] != "no" {
		return nil, ErrIdentity
	}
	root, err := os.OpenRoot(filepath.Join(base, strings.TrimPrefix(id.Group, "/")))
	if err != nil {
		return nil, ErrUncertain
	}
	defer root.Close()
	file, err := root.Open("cgroup.events")
	if err != nil {
		return nil, ErrUncertain
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, ErrUncertain
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(stat.Dev) != id.Device || stat.Ino != id.Inode {
		file.Close()
		return nil, ErrIdentity
	}
	o := &Observation{identity: id, events: file, boot: boot}
	if err = o.check(frozen); err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

func (o *Observation) Identity() Identity { return o.identity }

// Check is effect-free, uses the pinned descriptor, and requires an unfrozen
// populated group. Disappearance/empty/frozen status supplies no stop proof.
func (o *Observation) Check() error {
	return o.check("0")
}

func (o *Observation) CheckFrozen() error { return o.check("1") }

func (o *Observation) check(frozen string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.events == nil {
		return ErrUncertain
	}
	boot, err := o.boot()
	if err != nil || boot != o.identity.Boot {
		return ErrIdentity
	}
	events, err := readEvents(o.events)
	if err != nil || events["populated"] != "1" || events["frozen"] != frozen {
		return ErrUncertain
	}
	return nil
}

func (o *Observation) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.events == nil {
		return nil
	}
	err := o.events.Close()
	o.events = nil
	return err
}
