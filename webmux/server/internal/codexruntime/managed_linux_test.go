//go:build linux

package codexruntime

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestManagedWorkerRefusesUnqualifiedBinaryBeforeLaunch(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"home", "work", "run"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, err := StartManagedWorker(context.Background(), ManagedLaunch{Binary: binary, BinarySHA256: strings.Repeat("a", 64), AccountHome: filepath.Join(root, "home"), NativeHome: filepath.Join(root, "home"), Directory: filepath.Join(root, "work"), RuntimeBase: filepath.Join(root, "run")})
	if err == nil || w != nil {
		t.Fatal("unqualified binary was launched", w, err)
	}
	files, err := os.ReadDir(filepath.Join(root, "run"))
	if err != nil || len(files) != 0 {
		t.Fatal("refusal created worker launch state", len(files), err)
	}
}

// Actual official CLI + private native home, with no model turn or account key.
// This qualifies owned launch/control, not a complete task migration.
func TestManagedOfficialCodexExecution(t *testing.T) {
	runManagedOfficialCodex(t, false)
}

func TestManagedOfficialCodexCheckpointPause(t *testing.T) {
	runManagedOfficialCodex(t, true)
}

func runManagedOfficialCodex(t *testing.T, withPause bool) {
	if os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("requires explicitly pinned isolated official Codex executable")
	}
	binary, expected, base := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MANAGED_BINARY_SHA256"), os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(base) || !protectedPath(base) {
		t.Fatal("pin official executable and private fixture root")
	}
	root, err := os.MkdirTemp(base, "managed-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			os.RemoveAll(root)
		} else {
			t.Log("retained failed native fixture:", root)
		}
	})
	home, work := filepath.Join(root, "home"), filepath.Join(root, "work")
	run, err := os.MkdirTemp("", "wmx-mgd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			os.RemoveAll(run)
		} else {
			t.Log("retained failed runtime directory:", run)
		}
	})
	for _, dir := range []string{home, work} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	requested := make(chan struct{}, 1)
	providerURL := "http://127.0.0.1:1/v1"
	if withPause {
		shutdown := make(chan struct{})
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "" {
				t.Error("unexpected managed fixture request or credentials")
				http.Error(w, "fixture", http.StatusBadRequest)
				return
			}
			select {
			case requested <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-shutdown:
			}
		}))
		t.Cleanup(func() { close(shutdown); provider.Close() })
		providerURL = provider.URL + "/v1"
	}
	config := fmt.Sprintf(`model = "gpt-5.2"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "danger-full-access"
check_for_update_on_startup = false
[model_providers.fixture]
name = "No-inference managed worker qualification"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
[features]
goals = true
plugins = false
remote_plugin = false
enable_mcp_apps = false
[analytics]
enabled = false
`, providerURL)
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	w, err := StartManagedWorker(ctx, ManagedLaunch{Binary: binary, BinarySHA256: expected, AccountHome: home, NativeHome: home, Directory: work, RuntimeBase: run})
	if w != nil {
		t.Cleanup(func() {
			defer w.Close()
			// Only this new fixture's generated domain is eligible for cleanup.
			if w.ExecutionDomain() != nil {
				cleanup, stop := context.WithTimeout(context.Background(), 8*time.Second)
				defer stop()
				if _, e := w.ExecutionDomain().Stop(cleanup); e != nil {
					// Failed startup can lack a pinned verifier. This is cleanup of
					// our own new fixture, never evidence for migration admission.
					unit := w.ExecutionDomain().Identity().Unit
					if !strings.HasPrefix(unit, "webmux-work-") {
						t.Errorf("invalid fixture cleanup unit")
						return
					}
					if err := exec.CommandContext(cleanup, "systemctl", "--user", "stop", unit).Run(); err != nil {
						t.Errorf("owned native fixture cleanup: %v", err)
					}
				}
			}
		})
	}
	if err != nil {
		if w != nil && w.domain != nil {
			id := w.domain.Identity()
			t.Log("managed native launch unit:", id.Unit, "socket:", w.socket)
			out, _ := exec.CommandContext(ctx, "systemctl", "--user", "show", id.Unit, "-p", "MainPID", "-p", "ActiveState", "-p", "SubState", "-p", "Environment").Output()
			t.Log("private fixture service properties:", string(out))
			entries, _ := os.ReadDir(home)
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			t.Log("private native home entries:", names)
		}
		t.Fatal("official managed native launch", err)
	}
	producer := producer(t, "managed-native-fixture", []string{}, []string{})
	catalog, err := NewAuthorizedCatalog(w.NativeClient(), Enrollment{WebMuxOwner: "fixture-owner", NativeUID: uint32(os.Geteuid()), Reservations: []ReservationSource{producer}})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := catalog.CreateIndependent(ctx, "fixture-owner", work, w.Check)
	if err != nil {
		t.Fatal("owned native conversation", err)
	}
	setIsolatedFixtureGoal(t, ctx, w.socket, map[string]any{"threadId": thread.ID, "objective": "Retain this exact owned conversation and original goal during checkpointing.", "status": "paused", "origin": "user"})
	before, err := catalog.Task(ctx, "fixture-owner", thread, w.Check)
	if err != nil || before.Goal == nil || !before.CanResumeGoal() {
		t.Fatal("owned native goal observation", before, err)
	}
	if withPause {
		resumed, err := catalog.ResumeGoal(ctx, "fixture-owner", before, w.Check)
		if err != nil || resumed.Outcome != "acknowledged" {
			t.Fatal("managed fixture activation", resumed, err)
		}
		select {
		case <-requested:
		case <-ctx.Done():
			t.Fatal("managed native turn did not reach the local deterministic provider")
		}
		active, err := catalog.Task(ctx, "fixture-owner", thread, w.Check)
		if err != nil || active.Goal.Status != "active" || active.Turn == nil || active.Turn.Status != "inProgress" {
			t.Fatal("actual native managed turn not running", active, err)
		}
		paused, err := catalog.PauseForCheckpoint(ctx, "fixture-owner", active, w.Check)
		if err != nil || paused.Outcome != "native_boundary_observed" || !sameCheckpointGoal(before, paused.Snapshot) || paused.Snapshot.Goal.Status != "paused" || paused.Snapshot.Turn.Status == "inProgress" {
			t.Fatal("actual native managed pause/interrupt", paused, err)
		}
		t.Log("actual owned native active goal paused and exact running turn interrupted; local provider, no API credentials")
	}
	identity := w.Peer()
	socketInfo, err := os.Lstat(w.socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("official native socket published through symlink: %t", socketInfo.Mode()&os.ModeSymlink != 0)
	for _, kind := range []string{"pid", "birth", "domain"} {
		changed := *w
		switch kind {
		case "pid":
			changed.peer.PID++
		case "birth":
			changed.peer.StartTicks = "0"
		case "domain":
			changed.peer.Domain.Group += "-replaced"
		}
		if changed.Check() == nil {
			t.Fatal("native socket alone accepted changed execution identity", kind)
		}
	}
	if err = w.ExecutionDomain().Freeze(ctx); err != nil {
		t.Fatal("owned native freeze", err)
	}
	if err = w.Check(); err != nil || !reflect.DeepEqual(identity, w.Peer()) {
		t.Fatal("frozen worker binding changed", err)
	}
	receipt, err := w.ExecutionDomain().Stop(ctx)
	if err != nil || !receipt.Frozen || receipt.Source != identity.Domain {
		t.Fatal("owned native stop receipt", receipt, err)
	}
	if w.Check() == nil {
		t.Fatal("terminated native execution remained authorized")
	}
	if len(w.RemoteArguments()) != 2 || !strings.HasPrefix(w.RemoteArguments()[1], "unix://") {
		t.Fatal("official remote CLI attachment arguments")
	}
	t.Logf("owned official native worker: pid=%d birth=%s goal=%s thread=%s frozen_stop=%t", identity.PID, identity.StartTicks, before.TaskID, thread.ID, receipt.Frozen)
}
