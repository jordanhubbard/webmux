package coordinationclient

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestScopedWorkRequestClientPreservesIntentAndRefusesExecutionReceipt(t *testing.T) {
	input := coordination.WorkRequest{Key: "independent-local-request", Scope: "Review the independent case; preserve required tests.", Needs: coordination.WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1000, MemoryBytes: 1 << 30}}
	receipt := coordination.WorkRequestReceipt{Contract: coordination.AssignmentContract, Assignment: strings.Repeat("a", 64), Key: input.Key, Scope: input.Scope, State: "proposed"}
	instance := strings.Repeat("b", 32)
	t.Setenv(WorkerInstanceEnv, instance)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/work/request" || r.Header.Get(WorkerInstanceHeader) != instance || r.Header.Get("Authorization") != "Bearer wmc1.request.fixture" {
			t.Error("request escaped its local capability/invocation scope")
			w.WriteHeader(403)
			return
		}
		var got coordination.WorkRequest
		if json.NewDecoder(r.Body).Decode(&got) != nil || got != input {
			t.Error("changed work request")
		}
		json.NewEncoder(w).Encode(receipt)
	}))
	defer endpoint.Close()
	access := Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.request.fixture"}
	path := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", path)
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	if err := WriteAccess(path, access); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(input)
	var out bytes.Buffer
	if err := Run([]string{"work-request"}, bytes.NewReader(raw), &out); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"execution", "key", "scope", "id", "contract", "state"} {
		bad := receipt
		switch change {
		case "execution":
			bad.ExecutionAdmission = true
		case "key":
			bad.Key += "-other"
		case "scope":
			bad.Scope += "-other"
		case "id":
			bad.Assignment = "oops"
		case "contract":
			bad.Contract = "oops"
		case "state":
			bad.State = "executing-permitted"
		}
		if WorkRequestReceiptError(input, bad) == nil {
			t.Fatal("changed receipt accepted", change)
		}
	}
	// A current valid state on retry is still only a proposal receipt.
	for _, state := range []string{"admitted", "acknowledged", "start-claimed", "reported", "completed", "failed"} {
		valid := receipt
		valid.State = state
		if err := WorkRequestReceiptError(input, valid); err != nil {
			t.Fatal(state, err)
		}
	}
	for _, route := range []struct{ method, path string }{{"GET", "/work/request"}, {"POST", "/work/request?worker=foreign"}, {"POST", "/work/request/other"}} {
		if err := Request(context.Background(), access, route.method, route.path, bytes.NewReader(raw), &out); err == nil {
			t.Fatal("unexpected route admitted", route)
		}
	}
	// Failure cannot silently print an execution-granting or scope-changed receipt.
	receipt.ExecutionAdmission = true
	out.Reset()
	if err := Run([]string{"work-request"}, bytes.NewReader(raw), &out); err == nil || out.Len() != 0 {
		t.Fatal("CLI accepted an execution permit at intake")
	}
}
