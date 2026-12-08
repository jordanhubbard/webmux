//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// Two unmodified official app-servers share one new private native home. Each
// owns only its explicit conversation; stopping the first cannot stop or resume
// the second. No real account credentials or model requests are used.
func TestManagedCodexSharedHomeOfficialRouting(t *testing.T) {
	if os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("requires explicitly pinned isolated official native execution")
	}
	binary, sum, base := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MANAGED_BINARY_SHA256"), os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(base) || len(sum) != 64 {
		t.Fatal("pin native executable/checksum and private fixture root")
	}
	root, err := os.MkdirTemp(base, "managed-routing-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			os.RemoveAll(root)
		} else {
			t.Log("retained routing fixture:", root)
		}
	})
	home, run := filepath.Join(root, "home"), filepath.Join(root, "run")
	for _, dir := range []string{home, run, filepath.Join(root, "one"), filepath.Join(root, "two")} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := `model = "gpt-5.2"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "danger-full-access"
check_for_update_on_startup = false
[model_providers.fixture]
name = "No-inference shared-home routing qualification"
base_url = "http://127.0.0.1:1/v1"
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
`
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	producer := filepath.Join(root, "reservations.json")
	raw, _ := json.Marshal(protocol.Reservations{Contract: protocol.ReservationsContract, ApplicationID: "managed-routing-fixture", Catalog: "codex", Complete: true, ExcludedSessionIDs: []string{}, PrivateRoots: []string{}})
	if err = os.WriteFile(producer, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s, _ := fixture(t, "local")
	uid := uint32(os.Geteuid())
	profile := codexRuntimeProfile{Version: 1, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: filepath.Join(run, "unrelated-global.sock"), AllowMessages: true, Reservations: []codexReservationProfile{{Path: producer, ApplicationID: "managed-routing-fixture"}}}
	if err = s.store.WriteConfig("codex-runtime.yaml", profile); err != nil {
		t.Fatal(err)
	}
	_, key, err := s.codexRuntimeProfile("owner")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	allow := func() error { return nil }
	workers := []*native.ManagedWorker{}
	threads := []native.Thread{}
	for _, name := range []string{"one", "two"} {
		worker, e := native.StartManagedWorker(ctx, native.ManagedLaunch{Binary: binary, BinarySHA256: sum, AccountHome: home, NativeHome: home, Directory: filepath.Join(root, name), RuntimeBase: run})
		if worker != nil {
			t.Cleanup(func() {
				cleanup, stop := context.WithTimeout(context.Background(), 8*time.Second)
				defer stop()
				if _, e := worker.ExecutionDomain().Stop(cleanup); e != nil {
					// Own newly generated fixture only; never migration evidence.
					unit := worker.ExecutionDomain().Identity().Unit
					if strings.HasPrefix(unit, "webmux-work-") {
						if e = exec.CommandContext(cleanup, "systemctl", "--user", "stop", unit).Run(); e != nil {
							t.Error(e)
						}
					}
				}
				worker.Close()
			})
		}
		if e != nil {
			t.Fatal("managed fixture launch", e)
		}
		catalog, e := native.NewAuthorizedCatalog(worker.NativeClient(), native.Enrollment{WebMuxOwner: "owner", NativeUID: uid, Reservations: []native.ReservationSource{{Path: producer, ApplicationID: "managed-routing-fixture"}}})
		if e != nil {
			t.Fatal(e)
		}
		loaded, e := catalog.Loaded(ctx, "owner", worker.Check)
		if e != nil || loaded.Partial || len(loaded.Data) != 0 {
			t.Fatal("new app-server automatically loaded another worker's history", loaded, e)
		}
		thread, e := catalog.CreateIndependent(ctx, "owner", filepath.Join(root, name), worker.Check)
		if e != nil {
			t.Fatal(e)
		}
		fixtureNativePausedGoal(t, ctx, strings.TrimPrefix(worker.RemoteArguments()[1], "unix://"), thread.ID)
		if _, e = s.registerManagedCodex(ctx, "owner", worker, thread, allow); e != nil {
			t.Fatal("kernel-qualified routing registration", e)
		}
		workers = append(workers, worker)
		threads = append(threads, thread)
	}
	if workers[0].Peer().PID == workers[1].Peer().PID || workers[0].Peer().Domain == workers[1].Peer().Domain {
		t.Fatal("two worker sockets reached one execution")
	}
	shared := &managedRoutingCatalog{rows: []codexNativeThread{{ID: threads[0].ID}, {ID: threads[1].ID}}}
	router := &managedCodexCatalog{base: shared, server: s, profile: key}
	for _, thread := range threads {
		row, _, e := router.Read(ctx, "owner", thread.ID, allow)
		if e != nil || row.ObservedStatus != "idle" || row.ID != thread.ID {
			t.Fatal("owned native route", row, e)
		}
		if _, e = router.Task(ctx, "owner", row, allow); e != nil {
			t.Fatal("owned goal route", e)
		}
	}
	// A changed owner profile invalidates old views, then a fresh enrollment can
	// rebind the same kernel-owned endpoints without restarting either worker.
	profile.AllowMessages = false
	if err = s.store.WriteConfig("codex-runtime.yaml", profile); err != nil {
		t.Fatal(err)
	}
	_, nextKey, err := s.codexRuntimeProfile("owner")
	if err != nil || nextKey == key {
		t.Fatal("profile revision did not change", err)
	}
	fresh := &managedCodexCatalog{base: shared, server: s, profile: nextKey}
	if _, _, err = fresh.Read(ctx, "owner", threads[0].ID, allow); err == nil {
		t.Fatal("changed profile silently reused old native enrollment")
	}
	for i, worker := range workers {
		if _, err = s.registerManagedCodex(ctx, "owner", worker, threads[i], allow); err != nil {
			t.Fatal("fresh enrollment of original kernel worker", err)
		}
	}
	if _, _, err = router.Read(ctx, "owner", threads[0].ID, allow); err == nil {
		t.Fatal("old view retained authority after endpoint re-enrollment")
	}
	router = fresh
	if err = workers[0].ExecutionDomain().Freeze(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = workers[0].ExecutionDomain().Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err = router.Read(ctx, "owner", threads[0].ID, allow); err == nil {
		t.Fatal("stopped worker fell back to shared history")
	}
	row, _, err := router.Read(ctx, "owner", threads[1].ID, allow)
	if err != nil || row.ObservedStatus != "idle" || workers[1].Check() != nil {
		t.Fatal("stopping first interrupted second", row, err)
	}
	if _, err = router.Task(ctx, "owner", row, allow); err != nil {
		t.Fatal("second goal lost after first stop", err)
	}
	if shared.reads != 0 || shared.writes != 0 {
		t.Fatal("managed routing touched shared history", shared.reads, shared.writes)
	}
	t.Log("two official app-servers shared one private native home; empty initial loaded sets, distinct kernel peers/domains, exact owner routing, first frozen/stopped while second remained readable, no shared-daemon fallback")
}
