//go:build linux

package executiondomain

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStopRejectsReplacedIdentityAndDoesNotReplayUncertainty(t *testing.T) {
	for _, kind := range []string{"invocation", "boot", "kill-mode", "restart", "closed-fd", "empty-before", "lost-response", "still-populated", "replaced-path", "boot-during-stop", "unverified-freeze", "thawed-checkpoint", "kernel-kill-error", "verified"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "events")
			if err := os.WriteFile(path, []byte("populated 1\n"), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			id := Identity{Unit: "webmux-work-private.service", Boot: "original-boot", Invocation: strings.Repeat("a", 32), Group: "/private"}
			stops := 0
			d := &Domain{identity: id, events: file, boot: func() (string, error) {
				if kind == "boot" || kind == "boot-during-stop" && stops > 0 {
					return "new-boot", nil
				}
				return id.Boot, nil
			}}
			d.run = func(_ context.Context, args ...string) (string, error) {
				if args[0] == "stop" {
					stops++
					if kind == "replaced-path" {
						if err := os.Rename(path, path+".retained"); err != nil {
							t.Fatal(err)
						}
					}
					if kind != "still-populated" {
						if err := os.WriteFile(path, []byte("populated 0\n"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if kind == "lost-response" {
						return "", context.DeadlineExceeded
					}
					return "", nil
				}
				invocation, mode, restart := id.Invocation, "control-group", "no"
				if kind == "invocation" {
					invocation = strings.Repeat("b", 32)
				}
				if kind == "kill-mode" {
					mode = "process"
				}
				if kind == "restart" {
					restart = "always"
				}
				return "InvocationID=" + invocation + "\nControlGroup=" + id.Group + "\nActiveState=active\nTransient=yes\nKillMode=" + mode + "\nRestart=" + restart, nil
			}
			if kind == "unverified-freeze" {
				d.freezeRequested = true
			}
			if kind == "thawed-checkpoint" || kind == "kernel-kill-error" {
				d.freezeRequested, d.frozen = true, true
				d.group, err = os.OpenRoot(filepath.Dir(path))
				if err != nil {
					t.Fatal(err)
				}
				defer d.group.Close()
				if kind == "kernel-kill-error" {
					if err = os.WriteFile(path, []byte("populated 1\nfrozen 1\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if kind == "closed-fd" {
				file.Close()
			}
			if kind == "empty-before" {
				if err := os.WriteFile(path, []byte("populated 0\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			first, err := d.Stop(context.Background())
			if kind == "verified" {
				if err != nil || first.Source != id || first.VerifiedAt.IsZero() {
					t.Fatal(first, err)
				}
				second, err := d.Stop(context.Background())
				if err != nil || !reflect.DeepEqual(first, second) || stops != 1 {
					t.Fatal("verified stop changed or replayed", second, stops, err)
				}
				return
			}
			if err == nil || first != (StopReceipt{}) {
				t.Fatal("unverified stop produced a receipt", first, err)
			}
			previous := stops
			_, err = d.Stop(context.Background())
			if err == nil || stops != previous {
				t.Fatal("uncertain stop was sent again", stops, err)
			}
			if (kind == "invocation" || kind == "boot" || kind == "kill-mode" || kind == "restart" || kind == "closed-fd" || kind == "empty-before" || kind == "unverified-freeze" || kind == "thawed-checkpoint" || kind == "kernel-kill-error") && stops != 0 {
				t.Fatal("stop crossed a failed precondition", stops)
			}
		})
	}
}

// Opt-in real-kernel qualification. Two new private services run tiny counters;
// no live worker, shared tmux server, credentials or model inference is touched.
func TestManagedDomainKernelStop(t *testing.T) {
	runDomainKernelProbe(t, false)
}

func TestManagedDomainFrozenCheckpoint(t *testing.T) {
	runDomainKernelProbe(t, true)
}

func runDomainKernelProbe(t *testing.T, freeze bool) {
	if os.Getenv("WEBMUX_QUALIFY_EXECUTION_DOMAIN") != "1" {
		t.Skip("set WEBMUX_QUALIFY_EXECUTION_DOMAIN=1 on a Linux cgroup v2/user-systemd host")
	}
	root := t.TempDir()
	worker := filepath.Join(root, "worker.py")
	if err := os.WriteFile(worker, []byte(`import os, pathlib, subprocess, sys, time
root = pathlib.Path(sys.argv[1])
kind = 'child' if '--child' in sys.argv else 'main'
if kind == 'main':
    subprocess.Popen([sys.executable, __file__, str(root), '--child'], start_new_session=True,
                     stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
(root / (kind + '.pid')).write_text(str(os.getpid()))
value = 0
while True:
    value += 1
    temporary = root / (kind + '.tmp')
    temporary.write_text(str(value))
    temporary.replace(root / (kind + '.progress'))
    time.sleep(.03)
`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	launch := func(name string) (*Domain, string) {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		d, err := Launch(ctx, Spec{Command: []string{"/usr/bin/python3", worker, dir}, Dir: dir, Environment: map[string]string{"WEBMUX_PRIVATE_FIXTURE": name}})
		if d != nil {
			t.Cleanup(func() {
				// Only the exact new unit generated by this fixture can be cleaned.
				cleanup, stop := context.WithTimeout(context.Background(), 8*time.Second)
				defer stop()
				if d.receipt == nil {
					if _, e := manager(cleanup, "stop", d.Identity().Unit); e != nil {
						t.Errorf("fixture cleanup: %v", e)
					}
				}
				d.Close()
			})
		}
		if err != nil {
			t.Fatal("managed launch", err)
		}
		deadline := time.Now().Add(4 * time.Second)
		for {
			_, err := os.Stat(filepath.Join(dir, "child.progress"))
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("detached child did not start", err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		for _, kind := range []string{"main", "child"} {
			pid, err := os.ReadFile(filepath.Join(dir, kind+".pid"))
			if err != nil {
				t.Fatal(err)
			}
			group, err := os.ReadFile("/proc/" + string(pid) + "/cgroup")
			if err != nil || strings.TrimSpace(string(group)) != "0::"+d.Identity().Group {
				t.Fatal("worker escaped its dedicated group", string(group), err)
			}
		}
		return d, dir
	}
	source, sourceDir := launch("source")
	unrelated, otherDir := launch("unrelated")
	if source.Identity().Group == unrelated.Identity().Group {
		t.Fatal("unrelated jobs share a group")
	}
	read := func(dir, kind string) string {
		b, err := os.ReadFile(filepath.Join(dir, kind+".progress"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var checkpointMain, checkpointChild string
	if freeze {
		if source.CheckFrozen() == nil {
			t.Fatal("unestablished checkpoint freeze accepted")
		}
		if err := source.Freeze(ctx); err != nil {
			t.Fatal("kernel source freeze", err)
		}
		checkpointMain, checkpointChild = read(sourceDir, "main"), read(sourceDir, "child")
		if err := source.CheckFrozen(); err != nil {
			t.Fatal("retained kernel freeze readback", err)
		}
		other := read(otherDir, "child")
		time.Sleep(200 * time.Millisecond)
		if read(sourceDir, "main") != checkpointMain || read(sourceDir, "child") != checkpointChild {
			t.Fatal("source changed while checkpointing a frozen group")
		}
		if read(otherDir, "child") == other {
			t.Fatal("source freeze interrupted unrelated work")
		}
		if err := source.Freeze(ctx); err != nil {
			t.Fatal("frozen group readback", err)
		}
	}
	receipt, err := source.Stop(ctx)
	if err != nil {
		t.Fatal("kernel source stop", err)
	}
	if receipt.Frozen != freeze {
		t.Fatal("stop receipt lost its checkpoint boundary", receipt)
	}
	if source.CheckFrozen() == nil {
		t.Fatal("stopped source accepted as a live frozen checkpoint")
	}
	main, child, other := read(sourceDir, "main"), read(sourceDir, "child"), read(otherDir, "child")
	if freeze && (main != checkpointMain || child != checkpointChild) {
		t.Fatal("source ran beyond its sealed checkpoint before stop")
	}
	time.Sleep(200 * time.Millisecond)
	if read(sourceDir, "main") != main || read(sourceDir, "child") != child {
		t.Fatal("source or detached child kept working after stop proof")
	}
	if read(otherDir, "child") == other {
		t.Fatal("source stop interrupted unrelated work")
	}
	again, err := source.Stop(ctx)
	if err != nil || !reflect.DeepEqual(receipt, again) {
		t.Fatal("stop receipt changed", again, err)
	}
	// Launch arguments must not expose values of environment overrides.
	command := exec.Command("systemctl", "--user", "show", unrelated.Identity().Unit, "-p", "Environment")
	out, err := command.Output()
	if err != nil || !strings.Contains(string(out), "WEBMUX_PRIVATE_FIXTURE=unrelated") {
		t.Fatal("worker environment override lost", err)
	}
	if _, err = unrelated.Stop(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal("unrelated fixture stop", err)
	}
	b, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("verified kernel stop receipt:", string(b))
}
