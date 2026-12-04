//go:build unix

package codexruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const reviewCommand = "item/commandExecution/requestApproval"
const reviewParams = `{"threadId":"owned","turnId":"turn","itemId":"item","availableDecisions":["accept","decline","cancel"]}`

func reviewRegistry(t *testing.T) *nativeReviews {
	t.Helper()
	r := &nativeReviews{}
	if err := r.track(Thread{ID: "owned", Cwd: "/owned", CreatedAt: 42}); err != nil {
		t.Fatal(err)
	}
	return r
}

func registerReview(t *testing.T, r *nativeReviews, id string) NativeReview {
	t.Helper()
	q, err := r.register(json.RawMessage(id), reviewCommand, json.RawMessage(reviewParams))
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestNativeReviewRegistrationPinsTypedIDContentAndConnection(t *testing.T) {
	r := reviewRegistry(t)
	numeric := registerReview(t, r, "1")
	text := registerReview(t, r, `"1"`)
	if numeric.ID == text.ID || string(numeric.nativeID) != "1" || string(text.nativeID) != `"1"` {
		t.Fatal("native number/string IDs collided")
	}
	if duplicate := registerReview(t, r, "1"); duplicate.ID != numeric.ID {
		t.Fatal("native re-observation created new response authority")
	}
	r.resolve(json.RawMessage("1"), "foreign")
	if state, _ := r.get(numeric.ID); state.NativeResolved {
		t.Fatal("another thread's event retired the owner request")
	}
	if _, err := r.register(json.RawMessage("1"), reviewCommand, json.RawMessage(`{"threadId":"owned","itemId":"changed"}`)); !errors.Is(err, ErrReviewConflict) {
		t.Fatal("changed native request reused an active ID", err)
	}
	if _, err := r.register(json.RawMessage("2"), reviewCommand, json.RawMessage(`{"threadId":"foreign"}`)); !errors.Is(err, ErrNotAuthorized) {
		t.Fatal("foreign native question was registered", err)
	}
	for _, id := range []string{"null", "true", "1.0", "+1", "01", "9007199254740992", `{}`, `""`} {
		if _, err := r.register(json.RawMessage(id), reviewCommand, json.RawMessage(reviewParams)); err == nil {
			t.Fatalf("invalid native ID %s accepted", id)
		}
	}
	replacement := reviewRegistry(t)
	fresh := registerReview(t, replacement, "1")
	if fresh.ID == numeric.ID {
		t.Fatal("replacement connection adopted an old registration")
	}
	if _, send, err := replacement.consume(numeric.ID, json.RawMessage(`{"decision":"accept"}`)); send || !errors.Is(err, ErrReviewUnavailable) {
		t.Fatal("persisted old draft retargeted to a new connection")
	}
	// Returned values cannot mutate native correlation or pending state.
	numeric.Params[0] = '['
	if !json.Valid(r.snapshot("owned")[0].Params) {
		t.Fatal("caller mutated retained native request")
	}
}

func TestUnsupportedNativeReviewKeepsHostOnlyFieldsOffTheWire(t *testing.T) {
	r := reviewRegistry(t)
	q, err := r.register(json.RawMessage("1"), "future/authentication/request", json.RawMessage(`{"threadId":"owned","hostOnly":"synthetic-private-token"}`))
	if err != nil || !q.TerminalOnly {
		t.Fatal("unsupported native schema was made actionable", err)
	}
	raw, _ := json.Marshal(q)
	if strings.Contains(string(raw), "synthetic-private-token") || strings.Contains(string(raw), "hostOnly") {
		t.Fatal("unknown native fields left the host")
	}
	if _, send, err := r.consume(q.ID, json.RawMessage(`{"decision":"accept"}`)); err == nil || send {
		t.Fatal("unsupported native schema accepted a phone decision")
	}
}

func TestNativeReviewReplyLatchAllowsOneAttemptWithoutClaimingAcceptance(t *testing.T) {
	r := reviewRegistry(t)
	q := registerReview(t, r, "1")
	var writes atomic.Int64
	var group sync.WaitGroup
	for i := 0; i < 32; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_, send, err := r.consume(q.ID, json.RawMessage(`{"decision":"accept"}`))
			if err != nil {
				t.Error(err)
			}
			if send {
				writes.Add(1)
			}
		}()
	}
	group.Wait()
	if writes.Load() != 1 {
		t.Fatal("concurrent responses authorized multiple writes", writes.Load())
	}
	// A failed socket write does not release this latch. A changed result is
	// not a retry of the original decision and must not claim it was sent.
	if _, send, err := r.consume(q.ID, json.RawMessage(`{"decision":"decline"}`)); send || !errors.Is(err, ErrReviewConflict) {
		t.Fatal("changed answer bypassed the original latch", err)
	}
	r.resolve(json.RawMessage("1"), "owned")
	state, send, err := r.consume(q.ID, json.RawMessage(`{"decision":"accept"}`))
	if err != nil || send || !state.ResponseAttempted || !state.NativeResolved {
		t.Fatal("native resolution resurrected response authority", err)
	}
	other := registerReview(t, r, "2")
	r.resolve(json.RawMessage("2"), "owned")
	if _, send, err := r.consume(other.ID, json.RawMessage(`{"decision":"accept"}`)); send || !errors.Is(err, ErrReviewResolved) {
		t.Fatal("resolved request was answered by a late owner tap", err)
	}
}

func TestNativeReviewCapacityRetainsUnknownRepliesAndCollectsOnlyResolved(t *testing.T) {
	r := reviewRegistry(t)
	var first NativeReview
	for i := 0; i < maxNativeReviews; i++ {
		q := registerReview(t, r, fmt.Sprint(i))
		if i == 0 {
			first = q
		}
	}
	if _, send, err := r.consume(first.ID, json.RawMessage(`{"decision":"accept"}`)); err != nil || !send {
		t.Fatal(err)
	}
	if _, err := r.register(json.RawMessage("1000"), reviewCommand, json.RawMessage(reviewParams)); !errors.Is(err, ErrReviewUnavailable) {
		t.Fatal("capacity silently evicted an unresolved registration", err)
	}
	duplicate := registerReview(t, r, "0")
	if duplicate.ID != first.ID || !duplicate.ResponseAttempted {
		t.Fatal("GC pressure minted a writable alias for an uncertain response")
	}
	if _, send, err := r.consume(duplicate.ID, json.RawMessage(`{"decision":"accept"}`)); err != nil || send {
		t.Fatal("unknown response was replayed after capacity pressure", err)
	}
	r.resolve(json.RawMessage("0"), "owned")
	registerReview(t, r, "1000")
	if _, send, err := r.consume(first.ID, json.RawMessage(`{"decision":"accept"}`)); send || !errors.Is(err, ErrReviewUnavailable) {
		t.Fatal("collected response remained writable", err)
	}
}

func TestNativeReviewIDReuseAfterResolutionDoesNotAdoptOldDecision(t *testing.T) {
	r := reviewRegistry(t)
	old := registerReview(t, r, "1")
	r.resolve(json.RawMessage("1"), "owned")
	fresh := registerReview(t, r, "1")
	if fresh.ID == old.ID || fresh.NativeResolved || fresh.ResponseAttempted {
		t.Fatal("new native question inherited an old response")
	}
	if _, send, err := r.consume(old.ID, json.RawMessage(`{"decision":"accept"}`)); send || !errors.Is(err, ErrReviewResolved) {
		t.Fatal("old question retargeted to a reused native ID", err)
	}
}

func TestNativeReviewResultsMatchExistingStrictOwnerDecisionSchemas(t *testing.T) {
	for _, test := range []struct {
		name, method, params, result string
		valid                        bool
	}{
		{"command", reviewCommand, reviewParams, `{"decision":"accept"}`, true},
		{"unoffered", reviewCommand, `{"availableDecisions":["decline"]}`, `{"decision":"accept"}`, false},
		{"extra", reviewCommand, reviewParams, `{"decision":"accept","remember":true}`, false},
		{"session-policy", reviewCommand, reviewParams, `{"decision":"acceptForSession"}`, false},
		{"file", "item/fileChange/requestApproval", `{}`, `{"decision":"decline"}`, true},
		{"network", "item/permissions/requestApproval", `{"permissions":{"network":{"enabled":true}}}`, `{"permissions":{"network":{"enabled":true}},"scope":"turn"}`, true},
		{"permission-deny", "item/permissions/requestApproval", `{"permissions":{"network":{"enabled":true}}}`, `{"permissions":{},"scope":"turn"}`, true},
		{"permission-expansion", "item/permissions/requestApproval", `{"permissions":{"network":{"enabled":false}}}`, `{"permissions":{"network":{"enabled":true}},"scope":"turn"}`, false},
		{"permission-session", "item/permissions/requestApproval", `{"permissions":{}}`, `{"permissions":{},"scope":"session"}`, false},
		{"question", "item/tool/requestUserInput", `{"questions":[{"id":"q","header":"Choose","question":"What next?"}]}`, `{"answers":{"q":{"answers":["Continue"]}}}`, true},
		{"wrong-question", "item/tool/requestUserInput", `{"questions":[{"id":"q","header":"Choose","question":"What next?"}]}`, `{"answers":{"other":{"answers":["Continue"]}}}`, false},
		{"duplicate-question", "item/tool/requestUserInput", `{"questions":[{"id":"q","header":"Choose","question":"What next?"},{"id":"q","header":"Choose","question":"Again?"}]}`, `{"answers":{"q":{"answers":["Continue"]}}}`, false},
		{"duplicate-json-key", reviewCommand, reviewParams, `{"decision":"accept","decision":"decline"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := validateReviewResult(NativeReview{Method: test.method, Params: json.RawMessage(test.params)}, json.RawMessage(test.result))
			if (err == nil) != test.valid {
				t.Fatal("native decision validation changed", err)
			}
		})
	}
}
