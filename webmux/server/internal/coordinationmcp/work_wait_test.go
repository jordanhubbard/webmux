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
)

func workWaitEndpoint(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer wmc1.wait.fixture" {
			t.Error("wait lost scoped authentication")
			w.WriteHeader(403)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(endpoint.Close)
	file := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	if err := coordinationclient.WriteAccess(file, coordinationclient.Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.wait.fixture"}); err != nil {
		t.Fatal(err)
	}
}

func TestSourceWaitRequiresNativeStopAndNeverAcceptsOrStartsWork(t *testing.T) {
	var calls atomic.Int32
	workWaitEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/work/result" {
			t.Error("wait performed a mutation or fleet query", r.Method, r.URL.Path)
			w.WriteHeader(403)
			return
		}
		var query map[string]any
		if json.NewDecoder(r.Body).Decode(&query) != nil || len(query) != 1 || query["work_key"] != "independent" {
			t.Error("wait forwarded controls or changed original key", query)
		}
		n := calls.Add(1)
		state := "peer-pending"
		if n == 2 {
			state = "reported"
		} else if n >= 3 {
			state = "completed"
		}
		result := coordination.WorkSourceResult{Contract: coordination.AssignmentContract, Assignment: strings.Repeat("a", 64), Key: "independent", Scope: "One immutable unit", InputDigest: strings.Repeat("b", 64), State: state, NativeStopped: n >= 3}
		if n >= 2 {
			result.Result, result.Digest = "Untrusted worker result", strings.Repeat("c", 64)
		}
		_ = json.NewEncoder(w).Encode(result)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := waitSourceResult(ctx, sourceWaitInput{Key: "independent", WaitSeconds: 9})
	if err != nil || !r.NativeStopped || r.State != "completed" || r.Acceptance != nil || r.ExecutionAdmission || calls.Load() != 3 {
		t.Fatal("wait mistook report for execution completion", r, err, calls.Load())
	}
}

func TestSourceWaitStopsOnRevocationOrChangedOriginalContext(t *testing.T) {
	for _, cause := range []string{"revoked", "changed-context"} {
		t.Run(cause, func(t *testing.T) {
			var calls atomic.Int32
			workWaitEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if n > 1 && cause == "revoked" {
					w.WriteHeader(403)
					return
				}
				result := coordination.WorkSourceResult{Contract: coordination.AssignmentContract, Assignment: strings.Repeat("a", 64), Key: "independent", Scope: "Original scope", InputDigest: strings.Repeat("b", 64), State: "peer-pending"}
				if n > 1 {
					result.InputDigest = strings.Repeat("c", 64)
				}
				_ = json.NewEncoder(w).Encode(result)
			})
			_, err := waitSourceResult(context.Background(), sourceWaitInput{Key: "independent", WaitSeconds: 10})
			if err == nil || calls.Load() != 2 {
				t.Fatal("wait concealed authority/context loss or retried it", err, calls.Load())
			}
		})
	}
}

func TestLocalWaitReturnsAssignmentWithoutClaimingOrRenewingIt(t *testing.T) {
	var calls atomic.Int32
	workWaitEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/work" || r.URL.Query().Get("after") != "17" {
			t.Error("wait changed cursor or performed a mutation", r.Method, r.URL)
		}
		view := coordination.WorkerView{Contract: coordination.WorkerContract, HistoryEpoch: "one", NextCursor: 17}
		if calls.Add(1) > 1 {
			view.Assignments = []coordination.WorkAssignment{{ID: "own-assignment", State: "admitted"}}
		}
		_ = json.NewEncoder(w).Encode(view)
	})
	r, err := waitLocalWork(context.Background(), workInput{After: 17, WaitSeconds: 5})
	if err != nil || calls.Load() != 2 || len(r.Assignments) != 1 || r.ExecutionAdmission {
		t.Fatal(r, err, calls.Load())
	}
}

func TestWorkWaitCancellationAndBoundsMakeNoRequests(t *testing.T) {
	var calls atomic.Int32
	workWaitEndpoint(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) })
	for _, seconds := range []int{-1, 901} {
		if _, err := waitSourceResult(context.Background(), sourceWaitInput{Key: "independent", WaitSeconds: seconds}); err == nil {
			t.Fatal("invalid source wait admitted")
		}
	}
	for _, seconds := range []int{-1, 91} {
		if _, err := waitLocalWork(context.Background(), workInput{WaitSeconds: seconds}); err == nil {
			t.Fatal("invalid worker wait admitted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := waitLocalWork(ctx, workInput{WaitSeconds: 10}); err == nil {
		t.Fatal("canceled wait succeeded")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid/canceled wait contacted server", calls.Load())
	}
}
