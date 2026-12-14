package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

type coordinationDiagnosticWriter func([]byte) (int, error)

func (w coordinationDiagnosticWriter) Write(data []byte) (int, error) { return w(data) }

func TestCoordinationWaitDiagnosticsReleaseBrokerBeforeLogging(t *testing.T) {
	t.Setenv("WEBMUX_COORDINATION_CACHE_HOME", t.TempDir())
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	if err := s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	broker, err := session.NewWithLauncher(s.store, slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(terminal.LaunchRequest, string) (session.Process, error) { return newOpeningProcess(), nil })
	if err != nil {
		t.Fatal(err)
	}
	s.sessions = broker
	var logs bytes.Buffer
	blocked := false
	s.logger = slog.New(slog.NewJSONHandler(coordinationDiagnosticWriter(func(data []byte) (int, error) {
		if bytes.Contains(data, []byte(`"msg":"coordination admission timing"`)) ||
			bytes.Contains(data, []byte(`"msg":"coordination ledger view timing"`)) ||
			bytes.Contains(data, []byte(`"msg":"coordination claim admission refused without project"`)) {
			done := make(chan struct{})
			go func() { _ = broker.WithCoordinationSnapshot(func([]session.Session) error { return nil }); close(done) }()
			select {
			case <-done:
			case <-time.After(time.Second):
				blocked = true
			}
		}
		return logs.Write(data)
	}), &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.EnableSessionCoordination("http://127.0.0.1:1")
	created, err := broker.Create("owner", session.CreateRequest{Transport: "exec", ExecCommand: "fixture", Hostname: "localhost", Username: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(s.store.Home, "data", "coordination", "access", created.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var access coordinationclient.Access
	if err := json.Unmarshal(raw, &access); err != nil {
		t.Fatal(err)
	}
	const trace = "0123456789abcdef0123456789abcdef"
	r := httptest.NewRequest(http.MethodGet, "/view", nil)
	r.Header.Set("Authorization", "Bearer "+access.Capability)
	r.Header.Set(coordinationclient.RequestTraceHeader, trace)
	w := httptest.NewRecorder()
	s.CoordinationAgentHandler().ServeHTTP(w, r)
	if w.Code != http.StatusOK || blocked {
		t.Fatal("wait diagnostics blocked broker reads or changed scoped admission", w.Code, blocked)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		msg, _ := entry["msg"].(string)
		if msg != "coordination launch wait" && msg != "coordination admission timing" && msg != "coordination ledger view timing" {
			continue
		}
		if seen[msg] || entry["trace"] != trace {
			t.Fatal("wait diagnostics lost unique request correlation", entry)
		}
		seen[msg] = true
		fields := []string{"broker_lock_ns", "publication_ns"}
		if msg == "coordination admission timing" {
			fields = []string{"broker_snapshot_ns", "broker_lock_wait_ns", "broker_clone_ns", "input_projection_ns", "authority_ns", "release_ns", "total_ns"}
			if entry["snapshot_acquired"] != true || entry["canceled"] != false {
				t.Fatal("admission diagnostics lost snapshot/cancellation state", entry)
			}
			if request, ok := entry["request"].(float64); !ok || request <= 0 {
				t.Fatal("admission diagnostics lost internal request correlation", entry)
			}
		} else if msg == "coordination ledger view timing" {
			fields = []string{"database_ns", "begin_ns", "body_ns", "finish_ns", "write_ns"}
			if entry["transaction_entered"] != true || entry["request"] == nil ||
				len(entry) != len(fields)+6 {
				t.Fatal("ledger view diagnostics reported unexpected fields", entry)
			}
		} else if entry["lock_acquisitions"] != float64(1) || entry["publication_waits"] != float64(0) || entry["publication_ns"] != float64(0) {
			t.Fatal("live provider reported an unpublished launch", entry)
		}
		for _, key := range fields {
			if value, ok := entry[key].(float64); !ok || value < 0 {
				t.Fatal("missing or invalid wait duration", key, entry)
			}
		}
	}
	if len(seen) != 3 {
		t.Fatal("missing internal wait reports", seen)
	}
	claimBody := directoryJSON(plane.Request{ID: "unverified-claim", Action: "claim", Kind: "file", Resource: "fixture.go"})
	claim := httptest.NewRequest(http.MethodPost, "/act", strings.NewReader(claimBody))
	claim.Header.Set("Content-Type", "application/json")
	claim.Header.Set("Authorization", "Bearer "+access.Capability)
	claim.Header.Set(coordinationclient.RequestTraceHeader, trace)
	refused := httptest.NewRecorder()
	s.CoordinationAgentHandler().ServeHTTP(refused, claim)
	if refused.Code != http.StatusOK || !strings.Contains(refused.Body.String(), `"status":"project-unavailable"`) || blocked {
		t.Fatalf("claim tracing changed the refusal or blocked the broker: %d, %s, %v", refused.Code, refused.Body.String(), blocked)
	}
	refusals := 0
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		if entry["msg"] != "coordination claim admission refused without project" {
			continue
		}
		refusals++
		if entry["trace"] != trace || entry["request"] == nil || entry["caller_present"] != true ||
			entry["caller_active"] != true || entry["caller_verified"] != false || entry["project_status"] != "working-directory-unobserved" {
			t.Fatal("claim diagnostics lost the actual admission projection", entry)
		}
	}
	if refusals != 1 {
		t.Fatalf("expected one claim admission diagnostic, got %d", refusals)
	}
	for _, private := range []string{access.Capability, created.ID, s.store.Home} {
		if strings.Contains(logs.String(), private) {
			t.Fatal("wait diagnostics exposed capability, session or path metadata")
		}
	}
}

func TestCoordinationSnapshotExportMeasuresProjectionOutsideLog(t *testing.T) {
	server, _ := fixture(t, "local")
	federationAccounts(t, server)
	var logs bytes.Buffer
	blocked := false
	server.logger = slog.New(slog.NewJSONHandler(coordinationDiagnosticWriter(func(data []byte) (int, error) {
		if bytes.Contains(data, []byte(`"msg":"coordination snapshot export"`)) {
			done := make(chan struct{})
			go func() {
				_ = server.sessions.WithCoordinationSnapshot(func([]session.Session) error { return nil })
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(time.Second):
				blocked = true
			}
		}
		return logs.Write(data)
	}), &slog.HandlerOptions{Level: slog.LevelDebug}))

	const nonce = "0123456789abcdef0123456789abcdef"
	const project = "private-snapshot-project"
	const credential = "private-snapshot-credential"
	req := httptest.NewRequest(http.MethodPost, "https://peer"+coordinationSnapshotPath,
		strings.NewReader(`{"project_id":"`+project+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(coordinationclient.RequestTraceHeader, nonce)
	ctx := context.WithValue(req.Context(), federationContextKey{}, serverGrant{
		Owner: "owner", Coordination: true, Credential: credential,
	})
	w := httptest.NewRecorder()
	server.exportCoordinationSnapshot(w, req.WithContext(ctx), "owner")
	requireStatus(t, w, http.StatusOK)
	if blocked {
		t.Fatal("export logged while holding the broker lock")
	}

	var export map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		if entry["msg"] == "coordination snapshot export" {
			if export != nil {
				t.Fatal("multiple reports for one export")
			}
			export = entry
		}
	}
	if export["trace"] != nonce || export["canceled"] != false {
		t.Fatal("export timing lost correlation or cancellation state", export)
	}
	var measured float64
	for _, key := range []string{"broker_lock_wait_ns", "broker_clone_ns", "input_projection_ns", "authority_ns"} {
		value, ok := export[key].(float64)
		if !ok || value < 0 {
			t.Fatal("missing or invalid export duration", key, export)
		}
		measured += value
	}
	if projection, ok := export["projection_ns"].(float64); !ok || projection < measured {
		t.Fatal("projection total does not cover measured phases", export)
	}
	for _, private := range []string{project, credential, server.store.Home} {
		if strings.Contains(logs.String(), private) {
			t.Fatal("export timing exposed private request data")
		}
	}
}
