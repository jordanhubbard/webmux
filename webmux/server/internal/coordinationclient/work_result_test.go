package coordinationclient

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestSourceResultCLIUsesScopedRoutesAndChecksDecisionReceipts(t *testing.T) {
	d := coordination.WorkResultDecision{Request: "validated-own-result", Key: "own-unit", Digest: strings.Repeat("f", 64), Decision: "accept", Evidence: "Independently checked the input and reran mandatory validation."}
	result := coordination.WorkSourceResult{Contract: coordination.AssignmentContract, Assignment: strings.Repeat("a", 64), Key: d.Key, Scope: "Only the independently assigned case.", InputDigest: strings.Repeat("e", 64), State: "completed", Outcome: "result", Result: "Observed result and validation.", Digest: d.Digest, NativeStopped: true}
	var mu sync.Mutex
	instance := strings.Repeat("b", 32)
	t.Setenv(WorkerInstanceEnv, instance)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "POST" || r.Header.Get(WorkerInstanceHeader) != instance || r.Header.Get("Authorization") != "Bearer wmc1.result.fixture" {
			t.Error("source result escaped its invocation")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/work/result":
			var q coordination.WorkResultQuery
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Key != d.Key {
				t.Error("changed work query")
			}
		case "/work/decision":
			var got coordination.WorkResultDecision
			if json.NewDecoder(r.Body).Decode(&got) != nil || got != d {
				t.Error("changed source decision")
			}
			result.Acceptance = &coordination.WorkAcceptance{Request: d.Request, Digest: d.Digest, Decision: d.Decision, Evidence: d.Evidence, At: time.Now().UTC()}
		default:
			t.Error("unexpected result route", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer endpoint.Close()
	access := Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.result.fixture"}
	file := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	if err := WriteAccess(file, access); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"work-result", "work-decision"} {
		var input any = coordination.WorkResultQuery{Key: d.Key}
		if cmd == "work-decision" {
			input = d
		}
		raw, _ := json.Marshal(input)
		var out bytes.Buffer
		if err := Run([]string{cmd}, bytes.NewReader(raw), &out); err != nil || out.Len() == 0 {
			t.Fatal(cmd, err)
		}
	}
	mu.Lock()
	receipt := result
	mu.Unlock()
	for _, change := range []string{"permit", "key", "context", "stopped", "digest", "evidence", "decision", "request"} {
		bad := receipt
		decision := *receipt.Acceptance
		bad.Acceptance = &decision
		switch change {
		case "permit":
			bad.ExecutionAdmission = true
		case "key":
			bad.Key = "foreign"
		case "context":
			bad.InputDigest = "bad"
		case "stopped":
			bad.NativeStopped = false
		case "digest":
			bad.Digest = strings.Repeat("1", 64)
		case "evidence":
			bad.Acceptance.Evidence = "Invented validation"
		case "decision":
			bad.Acceptance.Decision = "reject"
		case "request":
			bad.Acceptance.Request = "different-intent"
		}
		if SourceDecisionError(d, bad) == nil {
			t.Fatal("forged source receipt accepted", change)
		}
	}
	for _, route := range []struct{ method, path string }{{"GET", "/work/result"}, {"POST", "/work/result?parent=foreign"}, {"POST", "/work/decision?owner=foreign"}, {"POST", "/work/result/other"}} {
		if err := Request(context.Background(), access, route.method, route.path, nil, &bytes.Buffer{}); err == nil {
			t.Fatal("unexpected source route admitted", route)
		}
	}
}
