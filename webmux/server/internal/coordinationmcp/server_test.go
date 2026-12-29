package coordinationmcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPLocalWorkToolsUseOnlyLocalRoutes(t *testing.T) {
	var calls atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer wmc1.local.fixture" {
			t.Error("lost private scoped access")
		}
		switch r.URL.Path {
		case "/work":
			if r.Method != "GET" || r.URL.Query().Get("after") != "17" {
				t.Error("wrong local cursor/method")
			}
			_ = json.NewEncoder(w).Encode(coordination.WorkerView{Contract: coordination.WorkerContract, NextCursor: 18})
		case "/report":
			var report coordination.WorkerReport
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil || report.ID != "one-progress-intent" || report.Action != "work" || report.Text != "Validation passed" {
				t.Error("changed report", report, err)
			}
			_ = json.NewEncoder(w).Encode(coordination.Result{Status: "updated"})
		default:
			t.Error("local tool used a global route", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer endpoint.Close()
	file := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	if err := coordinationclient.WriteAccess(file, coordinationclient.Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.local.fixture"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	one, two := mcp.NewInMemoryTransports()
	server, err := NewServer().Connect(ctx, one, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "local-worker-test", Version: "1"}, nil).Connect(ctx, two, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, test := range []struct {
		name string
		args map[string]any
	}{
		{"webmux_work_status", map[string]any{"after": 17}},
		{"webmux_work_report", map[string]any{"request_id": "one-progress-intent", "action": "work", "text": "Validation passed"}},
	} {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: test.name, Arguments: test.args})
		if err != nil || result.IsError {
			t.Fatal(test.name, result, err)
		}
	}
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_report", Arguments: map[string]any{"request_id": "cannot-reserve-here", "action": "reserve"}})
	if err != nil || !result.IsError || calls.Load() != 2 {
		t.Fatal("invalid operation sent or treated as success", result, err, calls.Load())
	}
}

func TestMCPGuidanceToolsAndAdmissionSemantics(t *testing.T) {
	var mu sync.Mutex
	response := `{"status":"busy"}`
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer wmc1.fixture.private" {
			t.Error("wrong scoped capability")
		}

		if r.Method == "GET" && r.URL.Path == "/project" {
			if r.URL.RawQuery != "offset=2" {
				t.Error("project page changed", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"schema":"webmux.mac.session-project-view.v1","project":{"schema":"webmux.mac.project-observation.v1","project_key":"scoped-project","conflict_verdict":"unknown","ordering_verdict":"unknown","tasks":[],"dependencies":[]},"sessions":[],"standalone_history_state":"retained_unreconciled"}`))
			return
		}
		if r.Method == "GET" {
			_, _ = w.Write([]byte(`{"contract":"webmux-session-coordination/v1","scope":"node-local","enabled":true,"members":[],"claims":[],"inbox":[],"outbox":[],"resources":[]}`))
			return
		}
		var input coordination.Request
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ID != "unchanged-request-id" {
			t.Error("stable intent changed")
		}
		mu.Lock()
		data := response
		mu.Unlock()
		_, _ = w.Write([]byte(data))
	}))
	defer remote.Close()
	file := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	if err := coordinationclient.WriteAccess(file, coordinationclient.Access{Contract: coordination.Contract, Endpoint: remote.URL, Capability: "wmc1.fixture.private"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	one, two := mcp.NewInMemoryTransports()
	server, err := NewServer().Connect(ctx, one, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "native-agent-control", Version: "1"}, nil)
	session, err := client.Connect(ctx, two, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if !strings.Contains(session.InitializeResult().Instructions, "server responsibilities") {
		t.Fatal("no startup guidance")
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 10 {
		t.Fatal(tools, err)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_coordination_view", Arguments: map[string]any{}})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	data, _ := json.Marshal(result)
	if !strings.Contains(string(data), "node-local") || strings.Contains(string(data), "wmc1.") {
		t.Fatal("invalid or secret tool output", string(data))
	}

	project, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_mac_project_view", Arguments: map[string]any{"offset": 2}})
	if err != nil || project.IsError {
		t.Fatal("project tool failed", project, err)
	}
	encodedProject, _ := json.Marshal(project)
	if !strings.Contains(string(encodedProject), "scoped-project") || !strings.Contains(string(encodedProject), "unknown") || strings.Contains(string(encodedProject), "wmc1.") {
		t.Fatal("project tool lost scope or exposed credentials", string(encodedProject))
	}
	badProject, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_mac_project_view", Arguments: map[string]any{"offset": 201}})
	if err != nil || !badProject.IsError {
		t.Fatal("invalid project page accepted", badProject, err)
	}
	args := map[string]any{"request_id": "unchanged-request-id", "action": "reserve", "resource": "node:fixture:heavy"}
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_coordination_act", Arguments: args})
	if err != nil || !result.IsError {
		t.Fatal("busy was treated as admission", result, err)
	}
	for _, refused := range []string{`{"status":"reserved","lease":{"current":false,"authority_node_id":"remote","history_epoch":"epoch"}}`, `{"status":"reservation-pending"}`, `{"status":"reserved","expires":"2000-01-01T00:00:00Z"}`, `{"status":"claimed","conflicts":[{"id":"existing-claim"}]}`, `{"status":"claimed","peer_claim_checks":[{"node_id":"remote","owner":"mapped","state":"pending","notification_policy":"unavailable"}]}`} {
		mu.Lock()
		response = refused
		mu.Unlock()
		result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_coordination_act", Arguments: args})
		if err != nil || !result.IsError {
			t.Fatal("expired or conflicting admission lost MCP error semantics", result, err)
		}
	}
	mu.Lock()
	response = `{"status":"admitted","record_id":"same-record","state":"admitted"}`
	mu.Unlock()
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_coordination_act", Arguments: args})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	// Re-read access rather than retaining a dead controller endpoint/capability.
	if err := coordinationclient.WriteAccess(file, coordinationclient.Access{Contract: coordination.Contract, Endpoint: "http://example.test:8080", Capability: "wmc1.fixture.private"}); err != nil {
		t.Fatal(err)
	}
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_coordination_view", Arguments: map[string]any{}})
	if err != nil || !result.IsError {
		t.Fatal("stale access cached or invalid endpoint accepted", result, err)
	}
}

func TestMCPInboxWaitCursorCancellationAndRefusal(t *testing.T) {
	var mu sync.Mutex
	count := 0
	mode := "arrival"
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/view" || r.URL.Query().Get("after") != "7" {
			t.Error("wait changed cursor or invoked mutation")
		}
		mu.Lock()
		defer mu.Unlock()
		count++
		if mode == "refuse" {
			w.WriteHeader(503)
			return
		}
		inbox := []coordination.Message{}
		if mode == "arrival" && count >= 2 {
			inbox = append(inbox, coordination.Message{ID: "new-event", Index: 8, State: "admitted"})
		}
		_ = json.NewEncoder(w).Encode(coordination.View{Contract: coordination.Contract, Inbox: inbox, NextCursor: 7})
	}))
	defer endpoint.Close()
	file := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	if err := coordinationclient.WriteAccess(file, coordinationclient.Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.wait.fixture"}); err != nil {
		t.Fatal(err)
	}
	view, err := waitView(context.Background(), viewInput{After: 7, WaitSeconds: 2})
	if err != nil || len(view.Inbox) != 1 || view.Inbox[0].State != "admitted" {
		t.Fatal(view, err)
	}
	mu.Lock()
	mode = "empty"
	mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = waitView(ctx, viewInput{After: 7, WaitSeconds: 30}); err == nil {
		t.Fatal("canceled wait continued")
	}
	mu.Lock()
	mode = "refuse"
	mu.Unlock()
	if _, err = waitView(context.Background(), viewInput{After: 7, WaitSeconds: 30}); err == nil {
		t.Fatal("unavailable authority treated as empty inbox")
	}
	for _, seconds := range []int{-1, 31} {
		if _, err = waitView(context.Background(), viewInput{WaitSeconds: seconds}); err == nil {
			t.Fatal("unbounded wait accepted")
		}
	}
}

func TestMCPAssignmentStartReceiptCannotBeReplayed(t *testing.T) {
	subject := coordination.Ref{Session: "10000000-0000-4000-8000-000000000004"}
	var reports int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(coordinationclient.WorkerInstanceHeader) != strings.Repeat("a", 32) || r.Header.Get("Authorization") != "Bearer wmc1.assignment.fixture" {
			t.Error("lost invocation-scoped credentials")
		}
		switch r.URL.Path {
		case "/availability":
			_ = json.NewEncoder(w).Encode(coordination.WorkOffer{Worker: subject, Revision: 1})
		case "/assignments/report":
			var report coordination.WorkReport
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
				t.Error(err)
			}
			reports++
			result := coordination.WorkReportResult{Assignment: coordination.WorkAssignment{Contract: coordination.AssignmentContract, ID: report.Assignment, Worker: &subject, Fence: report.Fence, State: "start-claimed"}, Disposition: "start-once"}
			if reports > 1 {
				result.Replayed = true
				result.Disposition = "historical"
			}
			_ = json.NewEncoder(w).Encode(result)
		default:
			t.Error("unexpected route", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer endpoint.Close()
	file := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv(coordinationclient.WorkerInstanceEnv, strings.Repeat("a", 32))
	if err := coordinationclient.WriteAccess(file, coordinationclient.Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.assignment.fixture", Subject: subject}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	one, two := mcp.NewInMemoryTransports()
	server, err := NewServer().Connect(ctx, one, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "assignment-test", Version: "1"}, nil).Connect(ctx, two, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	offered, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_worker_availability", Arguments: map[string]any{"available": true}})
	if err != nil || offered.IsError {
		t.Fatal(offered, err)
	}
	for _, action := range []string{"acknowledge", "running"} {
		invalid := map[string]any{"request_id": "invalid-text-intent", "assignment_id": strings.Repeat("b", 64), "fence": 1, "action": action, "text": "extra explanation"}
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_assignment_report", Arguments: invalid})
		if err != nil || !result.IsError {
			t.Fatalf("invalid %s receipt was accepted: %v %v", action, result, err)
		}
		encoded, _ := json.Marshal(result)
		if !strings.Contains(string(encoded), "must omit text") {
			t.Fatalf("receipt validation lost actionable correction: %s", encoded)
		}
	}
	args := map[string]any{"request_id": "one-running-intent", "assignment_id": strings.Repeat("b", 64), "fence": 1, "action": "running"}
	for i := 0; i < 2; i++ {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_assignment_report", Arguments: args})
		if err != nil || result.IsError != (i == 1) {
			t.Fatalf("attempt %d: %v %v", i, result, err)
		}
	}
}
