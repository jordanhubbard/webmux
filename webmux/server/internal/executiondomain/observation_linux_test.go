//go:build linux

package executiondomain

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestObservationRequiresOriginalRunningUnfrozenIdentity(t *testing.T) {
	for _, kind := range []string{"valid", "unit", "invocation", "boot", "inode", "device", "manager", "kill-mode", "restart", "inactive", "not-transient", "frozen", "empty", "unknown-freeze"} {
		t.Run(kind, func(t *testing.T) {
			unit := "webmux-work-" + strings.Repeat("a", 32) + ".service"
			id := Identity{Unit: unit, Invocation: strings.Repeat("b", 32), Boot: "original-boot", Group: "/private/" + unit}
			base := t.TempDir()
			group := filepath.Join(base, strings.TrimPrefix(id.Group, "/"))
			if err := os.MkdirAll(group, 0700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(group, "cgroup.events")
			events := "populated 1\nfrozen 0\n"
			switch kind {
			case "frozen":
				events = "populated 1\nfrozen 1\n"
			case "empty":
				events = "populated 0\nfrozen 0\n"
			case "unknown-freeze":
				events = "populated 1\n"
			}
			if err := os.WriteFile(file, []byte(events), 0600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			stat := info.Sys().(*syscall.Stat_t)
			id.Device, id.Inode = uint64(stat.Dev), stat.Ino
			original := id
			switch kind {
			case "unit":
				id.Unit = "shared-tmux.service"
			case "invocation":
				id.Invocation = strings.Repeat("c", 32)
			case "inode":
				id.Inode++
			case "device":
				id.Device++
			}
			currentBoot := original.Boot
			if kind == "boot" {
				currentBoot = "new-boot"
			}
			boot := func() (string, error) { return currentBoot, nil }
			calls := 0
			run := func(_ context.Context, args ...string) (string, error) {
				calls++
				if len(args) == 0 || args[0] != "show" {
					t.Fatal("observation attempted a manager mutation", args)
				}
				if kind == "manager" {
					return "", ErrUncertain
				}
				mode, restart, active, transient := "control-group", "no", "active", "yes"
				switch kind {
				case "kill-mode":
					mode = "process"
				case "restart":
					restart = "always"
				case "inactive":
					active = "inactive"
				case "not-transient":
					transient = "no"
				}
				return "InvocationID=" + original.Invocation + "\nControlGroup=" + original.Group + "\nActiveState=" + active + "\nTransient=" + transient + "\nKillMode=" + mode + "\nRestart=" + restart, nil
			}
			o, err := observe(context.Background(), id, base, run, boot)
			if kind != "valid" {
				if err == nil || o != nil {
					t.Fatal("changed/frozen/empty source reattached", o, err)
				}
				return
			}
			if err != nil || o.Identity() != id || calls != 1 {
				t.Fatal(o, err, calls)
			}
			defer o.Close()
			if _, ok := any(o).(interface {
				Stop(context.Context) (StopReceipt, error)
			}); ok {
				t.Fatal("routing observation acquired stop authority")
			}
			if err = o.Check(); err != nil || calls != 1 {
				t.Fatal("read guard used manager RPC or lost observation", err, calls)
			}
			for _, changed := range []string{"populated 1\nfrozen 1\n", "populated 0\nfrozen 0\n"} {
				if err = os.WriteFile(file, []byte(changed), 0600); err != nil {
					t.Fatal(err)
				}
				if o.Check() == nil {
					t.Fatal("frozen/empty object accepted as live unfrozen source")
				}
			}
			if err = os.WriteFile(file, []byte(events), 0600); err != nil {
				t.Fatal(err)
			}
			currentBoot = "new-boot"
			if o.Check() == nil {
				t.Fatal("boot changed behind live observation")
			}
			currentBoot = original.Boot
			if err = o.Close(); err != nil || o.Check() == nil {
				t.Fatal("closed observation remained usable", err)
			}
		})
	}
}
