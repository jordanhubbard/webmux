package maccoord

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConfiguredWorkerObservation(t *testing.T) {
	for _, scenario := range []string{"connected", "missing", "denied", "open-development", "invalid-credential-accepted", "wrong-machine", "wrong-host", "untrusted", "stale", "future", "offline", "deleted", "reassigned", "redirect", "oversized", "canceled", "tls"} {
		t.Run(scenario, func(t *testing.T) {
			reads := 0
			intended := 0
			redirected := false
			token := "mac_client_" + strings.Repeat("private-read-only-", 3)
			foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirected = true
				t.Error("credential followed redirect")
			}))
			defer foreign.Close()
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Errorf("unexpected write %s", r.Method)
				}
				if scenario == "open-development" {
					w.WriteHeader(200)
					return
				}
				if scenario == "invalid-credential-accepted" && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer webmux-denied-") {
					w.WriteHeader(200)
					return
				}
				if r.Header.Get("Authorization") != "Bearer "+token {
					w.WriteHeader(401)
					return
				}
				intended++
				if scenario == "denied" {
					w.WriteHeader(403)
					return
				}
				if scenario == "missing" {
					w.WriteHeader(404)
					return
				}
				if scenario == "redirect" {
					http.Redirect(w, r, foreign.URL, 302)
					return
				}
				if scenario == "oversized" {
					_, _ = w.Write([]byte(strings.Repeat("x", (1<<20)+1)))
					return
				}
				now := time.Now().UTC()
				seen := now
				status := "idle"
				machine := "machine_test"
				var deleted any
				if scenario == "stale" {
					seen = now.Add(-6 * time.Minute)
				}
				if scenario == "future" {
					seen = now.Add(2 * time.Minute)
				}
				if scenario == "offline" {
					status = "offline"
				}
				if scenario == "deleted" {
					deleted = now
				}
				if r.URL.Path == "/agents/agent_test" {
					reads++
					if scenario == "wrong-machine" || (scenario == "reassigned" && reads > 1) {
						machine = "machine_other"
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"id": "agent_test", "name": "Builder", "machine_id": machine, "status": status, "health_status": "healthy", "last_seen_at": seen, "updated_at": now, "deleted_at": deleted, "resources": map[string]string{"private": "MUST_NOT_ESCAPE"}})
					return
				}
				if r.URL.Path != "/machines/machine_test" {
					t.Errorf("unexpected endpoint %s", r.URL.Path)
				}
				hostname := "testhost"
				if scenario == "wrong-host" {
					hostname = "foreign"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "machine_test", "hostname": hostname, "trusted": scenario != "untrusted", "last_seen_at": now})
			})
			var server *httptest.Server
			var roots *x509.CertPool
			if scenario == "tls" {
				server = httptest.NewTLSServer(handler)
				roots = x509.NewCertPool()
				roots.AddCert(server.Certificate())
			} else {
				server = httptest.NewServer(handler)
			}
			defer server.Close()
			reader, err := NewWorkerReader(server.URL, "agent_test", "machine_test", token)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if scenario == "canceled" {
				cancel()
			}
			observation, err := reader.Observe(ctx, "TestHost.local.", roots)
			if scenario == "connected" || scenario == "tls" {
				if err != nil || observation.Name != "Builder" || observation.MachineID != "machine_test" || intended != 3 {
					t.Fatalf("%+v %v reads=%d", observation, err, intended)
				}
				data, _ := json.Marshal(observation)
				if strings.Contains(string(data), "MUST_NOT_ESCAPE") || strings.Contains(string(data), token) {
					t.Fatal("private fields escaped")
				}
			} else if err == nil || observation.ID != "" {
				t.Fatalf("invalid observation %+v %v", observation, err)
			}
			if scenario == "denied" && !errors.Is(err, ErrReadAccess) {
				t.Fatal(err)
			}
			if redirected {
				t.Fatal("redirect followed")
			}
		})
	}
}

func TestWorkerReaderRefusesUnsafeSelection(t *testing.T) {
	token := "mac_client_" + strings.Repeat("private-", 8)
	for _, origin := range []string{"http://example.test", "https://user:pass@example.test", "https://example.test/agents", "https://example.test?token=secret", "https://example.test#fragment"} {
		if _, err := NewWorkerReader(origin, "agent_test", "machine_test", token); err == nil {
			t.Fatalf("unsafe origin accepted %s", origin)
		}
	}
	for _, id := range []string{"../other", "x/y", "", "line\nfeed"} {
		if _, err := NewWorkerReader("http://127.0.0.1:1", id, "machine_test", token); err == nil {
			t.Fatalf("invalid id %q", id)
		}
	}
}

func TestWorkerReaderRefusesWorkerAndLegacyAdminCredentials(t *testing.T) {
	for _, credential := range []string{"mac_worker_fixture", "legacy-shared-admin", ""} {
		if _, err := NewWorkerReader("http://127.0.0.1:1", "agent_test", "machine_test", credential); err == nil {
			t.Fatal("nonclient credential accepted")
		}
	}
}
