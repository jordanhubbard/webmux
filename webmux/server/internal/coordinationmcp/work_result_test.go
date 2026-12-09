package coordinationmcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPSourceResultReadAndDecisionStayBoundToOwnIntent(t *testing.T) {
	var calls atomic.Int32
	var forged atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer wmc1.result.fixture" {
			t.Error("result used wrong authority")
			w.WriteHeader(403)
			return
		}
		result := coordination.WorkSourceResult{Contract: coordination.AssignmentContract, Assignment: strings.Repeat("a", 64), Key: "own-result", Scope: "Review one independent case.", InputDigest: strings.Repeat("e", 64), State: "completed", Outcome: "result", Result: "Independent result.", Digest: strings.Repeat("f", 64), NativeStopped: true, ExecutionAdmission: forged.Load()}
		switch r.URL.Path {
		case "/work/result":
			var q coordination.WorkResultQuery
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Key != result.Key {
				t.Error("changed result key")
			}
		case "/work/decision":
			var d coordination.WorkResultDecision
			if json.NewDecoder(r.Body).Decode(&d) != nil {
				t.Error("invalid source decision")
			}
			result.Acceptance = &coordination.WorkAcceptance{Request: d.Request, Digest: d.Digest, Decision: d.Decision, Evidence: d.Evidence, At: time.Now().UTC()}
		default:
			t.Error("unexpected result operation", r.URL.Path)
			w.WriteHeader(403)
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer endpoint.Close()
	file := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	if err := coordinationclient.WriteAccess(file, coordinationclient.Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.result.fixture"}); err != nil {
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
	client, err := mcp.NewClient(&mcp.Implementation{Name: "source-fixture", Version: "1"}, nil).Connect(ctx, two, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	tools, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "webmux_work_result" && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint) {
			t.Fatal("source read has write annotation")
		}
	}
	query := map[string]any{"work_key": "own-result", "wait_seconds": 1}
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_result", Arguments: query})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	decision := map[string]any{"request_id": "source-accept-once", "work_key": "own-result", "result_sha256": strings.Repeat("f", 64), "decision": "accept", "evidence": "Source independently checked immutable input and required tests."}
	result, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_decision", Arguments: decision})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	forged.Store(true)
	result, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_result", Arguments: query})
	if err != nil || !result.IsError {
		t.Fatal("source read accepted an execution permit", result, err)
	}
	before := calls.Load()
	query["parent_task_id"] = "foreign"
	result, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_result", Arguments: query})
	if err == nil && !result.IsError || calls.Load() != before {
		t.Fatal("source read forwarded a parent selector", result, err)
	}
	decision["native_session_id"] = "another-goal"
	result, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_decision", Arguments: decision})
	if err == nil && !result.IsError || calls.Load() != before {
		t.Fatal("source decision forwarded a goal selector", result, err)
	}
}
