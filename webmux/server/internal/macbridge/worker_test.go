//go:build linux || darwin

package macbridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWorkerConnectionPrivateConfigurationAndProjection(t *testing.T) {
	credential := "mac_client_" + strings.Repeat("fixture-private-", 3)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+credential {
			w.WriteHeader(401)
			return
		}
		now := time.Now().UTC()
		if r.URL.Path == "/agents/agent_fixture" {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "agent_fixture", "machine_id": "machine_fixture", "name": "Builder", "status": "idle", "health_status": "healthy", "last_seen_at": now, "updated_at": now, "deleted_at": nil})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "machine_fixture", "hostname": "fixture", "trusted": true, "last_seen_at": now})
	}))
	defer hub.Close()
	config := map[string]string{"schema": WorkerConfigSchema, "origin": hub.URL, "worker_id": "agent_fixture", "machine_id": "machine_fixture", "token": credential}
	data, _ := json.Marshal(config)
	path := filepath.Join(t.TempDir(), "worker.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	status := WorkerConnection(context.Background(), path, "fixture", nil)
	if !status.Discovered || status.Enabled || status.Connection != "worker_connected" || status.Worker == nil || len(status.Personalities) != 0 {
		t.Fatalf("%+v", status)
	}
	wire, _ := json.Marshal(status)
	if strings.Contains(string(wire), credential) || strings.Contains(string(wire), hub.URL) {
		t.Fatal("connection secret or origin escaped")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if got := WorkerConnection(context.Background(), path, "fixture", nil); got.Discovered || got.Connection != "configuration_invalid" {
			t.Fatal(got)
		}
		_ = os.Chmod(path, 0600)
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		if got := WorkerConnection(context.Background(), link, "fixture", nil); got.Discovered {
			t.Fatal("symlink accepted")
		}
	}
	// Rotation is read on the next refresh and must not retain an enabled status.
	config["token"] = "mac_client_invalid-token"
	data, _ = json.Marshal(config)
	_ = os.WriteFile(path, data, 0600)
	if got := WorkerConnection(context.Background(), path, "fixture", nil); got.Discovered || got.Connection != "authentication_failed" {
		t.Fatal(got)
	}
}

func TestWorkerConnectionRejectsMalformedOrUnusableConfiguration(t *testing.T) {
	for _, data := range []string{`{}`, `null`, `{"schema":"wrong"}`, strings.Repeat("x", 17000), `{"schema":"a","schema":"b","origin":"https://example.test","worker_id":"agent_a","machine_id":"machine_a","token":"fixture"}`, `{"schema":"webmux.mac.worker-connection.v1","origin":"http://remote.test","worker_id":"agent_a","machine_id":"machine_a","token":"fixture"}`} {
		path := filepath.Join(t.TempDir(), "worker.json")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if got := WorkerConnection(context.Background(), path, "fixture", nil); got.Discovered || got.Enabled || got.Connection != "configuration_invalid" {
			t.Fatal(got)
		}
	}
}
