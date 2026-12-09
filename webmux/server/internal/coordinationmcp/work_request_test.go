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

func TestMCPWorkRequestUsesOnlyScopedIntakeAndRejectsForgedReceipt(t *testing.T) {
	var calls atomic.Int32
	var forged atomic.Bool
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/work/request" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer wmc1.request.fixture" {
			t.Error("work request used wrong authority")
			w.WriteHeader(403)
			return
		}
		var input coordination.WorkRequest
		if json.NewDecoder(r.Body).Decode(&input) != nil || input.Key != "independent-request" || input.Scope != "Review only this case" {
			t.Error("changed request intent")
		}
		json.NewEncoder(w).Encode(coordination.WorkRequestReceipt{Contract: coordination.AssignmentContract, Assignment: strings.Repeat("a", 64), Key: input.Key, Scope: input.Scope, State: "proposed", ExecutionAdmission: forged.Load()})
	}))
	defer endpoint.Close()
	path := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", path)
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	if err := coordinationclient.WriteAccess(path, coordinationclient.Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.request.fixture"}); err != nil {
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
	client, err := mcp.NewClient(&mcp.Implementation{Name: "local-requester", Version: "1"}, nil).Connect(ctx, two, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	args := map[string]any{"work_key": "independent-request", "scope": "Review only this case", "needs": map[string]any{"os": "linux", "arch": "amd64", "cpu_millis": 1000, "memory_bytes": 1 << 30}}
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_request", Arguments: args})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	forged.Store(true)
	result, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_request", Arguments: args})
	if err != nil || !result.IsError || calls.Load() != 2 {
		t.Fatal("MCP accepted forged execution receipt", result, err)
	}
	args["parent_task_id"] = "foreign-parent"
	result, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_work_request", Arguments: args})
	if err == nil && !result.IsError || calls.Load() != 2 {
		t.Fatal("MCP forwarded a parent selector", result, err)
	}
}
