//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
	runManagedCodexSharedHome(t, false)
}

func TestManagedCodexOfficialObservationRestart(t *testing.T) {
	runManagedCodexSharedHome(t, true)
}

func runManagedCodexSharedHome(t *testing.T, withRestart bool) {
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
	profile := codexRuntimeProfile{Version: 2, ManagedExecutions: true, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: filepath.Join(run, "unrelated-global.sock"), AllowMessages: true, Reservations: []codexReservationProfile{{Path: producer, ApplicationID: "managed-routing-fixture"}}}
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
		if _, e = s.registerManagedCodex(ctx, "owner", worker, thread, "", false, allow); e != nil {
			t.Fatal("kernel-qualified routing registration", name, e)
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
		if _, err = s.registerManagedCodex(ctx, "owner", worker, threads[i], "", false, allow); err != nil {
			t.Fatal("fresh enrollment of original kernel worker", err)
		}
	}
	if _, _, err = router.Read(ctx, "owner", threads[0].ID, allow); err == nil {
		t.Fatal("old view retained authority after endpoint re-enrollment")
	}
	router = fresh
	if withRestart {
		claims, err := s.sessionCoord.service.ManagedExecutions("owner")
		if err != nil || len(claims) != 2 {
			t.Fatal(claims, err)
		}
		for _, kind := range []string{"pid", "birth", "binary", "native-home", "invocation"} {
			claim := claims[0]
			attachment := native.ManagedAttachment{Peer: native.ManagedPeer{PID: claim.PID, StartTicks: claim.StartTicks, BinarySHA256: claim.BinarySHA256, Domain: claim.Domain}, Socket: claim.Socket, NativeHome: claim.NativeHome}
			switch kind {
			case "pid":
				attachment.Peer.PID++
			case "birth":
				attachment.Peer.StartTicks = "0"
			case "binary":
				attachment.Peer.BinarySHA256 = strings.Repeat("0", 64)
			case "native-home":
				attachment.NativeHome = filepath.Join(root, "one")
			case "invocation":
				attachment.Peer.Domain.Invocation = strings.Repeat("f", 32)
			}
			if unexpected, err := native.ReattachManagedWorker(ctx, attachment); err == nil {
				unexpected.Close()
				t.Fatal("reattachment accepted changed native/kernel provenance", kind)
			}
		}
		before := map[string]native.TaskSnapshot{}
		for _, thread := range threads {
			raw, err := router.Task(ctx, "owner", projectCodexThread(thread), allow)
			var task native.TaskSnapshot
			if err != nil || json.Unmarshal(raw, &task) != nil {
				t.Fatal("pre-restart native task", err)
			}
			before[thread.ID] = task
		}
		federationAccounts(t, s)
		apiKey := commonTerminalGrant(t, s)
		directory, _ := s.serverDirectory()
		directory.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
		federationConfig(t, s, directory)
		if err = s.Close(); err != nil {
			t.Fatal("close original server observations", err)
		}
		// Closing observation loses the original stop witness. It must not be
		// reconstructed as successful stop while the native process is alive.
		if _, err = workers[0].ExecutionDomain().Stop(ctx); err == nil {
			t.Fatal("server restart manufactured a source-stop receipt")
		}
		next, err := New(s.store, Options{Name: "fixture", Logger: s.logger})
		if err != nil {
			t.Fatal("new server on original persistent store", err)
		}
		t.Cleanup(func() { next.Close() })
		handler := next.Handler()
		// The shared daemon is intentionally absent. Preserve the protocol's
		// refusal for clients that cannot represent partial catalog coverage.
		requireStatus(t, request(handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", apiKey), 503)
		query := httptest.NewRequest("GET", "/session-access/v1/runtimes/codex/sessions", nil)
		query.Header.Set("Authorization", "Bearer "+apiKey)
		query.Header.Set(catalogCoverageHeader, "v1")
		page := httptest.NewRecorder()
		handler.ServeHTTP(page, query)
		requireStatus(t, page, 200)
		var inventory struct {
			Sessions []commonSession `json:"sessions"`
			Coverage catalogCoverage `json:"coverage"`
		}
		if json.Unmarshal(page.Body.Bytes(), &inventory) != nil || len(inventory.Sessions) != 2 || inventory.Coverage.State != "partial" {
			t.Fatal("owned sessions not recovered with shared daemon absent", page.Body.String())
		}
		for _, thread := range threads {
			response := request(handler, "GET", "/session-access/v1/runtimes/codex/sessions/"+thread.ID+"/task", "", apiKey)
			requireStatus(t, response, 200)
			var result struct {
				Task native.TaskSnapshot `json:"task"`
			}
			if json.Unmarshal(response.Body.Bytes(), &result) != nil {
				t.Fatal("bad recovered task")
			}
			old, current := before[thread.ID], result.Task
			if current.TaskID != old.TaskID || current.Revision != old.Revision || current.NativeInstance != old.NativeInstance || current.Goal == nil || current.Goal.Status != "paused" || current.Goal.TokensUsed != old.Goal.TokensUsed || !reflect.DeepEqual(current.Goal.TokenBudget, old.Goal.TokenBudget) {
				t.Fatal("restart replaced/reset the original native goal", old, current)
			}
		}
		retained, err := next.sessionCoord.service.ManagedExecutions("owner")
		if err != nil || !reflect.DeepEqual(claims, retained) {
			t.Fatal("restart changed persistent ownership", retained, err)
		}
		// Reattachment itself has no execution-domain control capability.
		claim := retained[0]
		observation, err := native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: native.ManagedPeer{PID: claim.PID, StartTicks: claim.StartTicks, BinarySHA256: claim.BinarySHA256, Domain: claim.Domain}, Socket: claim.Socket, NativeHome: claim.NativeHome})
		if err != nil {
			t.Fatal("read-only native observation", err)
		}
		if observation.ExecutionDomain() != nil {
			t.Fatal("reattachment acquired source-stop capability")
		}
		observation.Close()
		t.Log("new WebMux server recovered both original paused goals from persistent claims through authenticated HTTP, with the shared daemon absent; PID/birth/domain/native incarnation/accounting unchanged; no source-stop authority reconstructed")
		return
	}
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
