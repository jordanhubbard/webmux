package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func presentationInput() PresentationOperation {
	return PresentationOperation{ReceiverHash: strings.Repeat("d", 64), Account: "owner", SessionID: "session-one", Generation: 1, Owner: strings.Repeat("a", 64), Scope: strings.Repeat("b", 64), GrantID: "grant-one", RequestID: "request-one", Digest: strings.Repeat("c", 64), ViewID: "view-one", WindowID: "window-one", WindowIncarnation: "document-one", Context: `{"intent":"additional-tab"}`, Phase: "queued", ExpiresAtMS: time.Now().Add(time.Hour).UnixMilli()}
}
func TestPresentationConcurrentClaimAndRestartNeverIssueAnotherEffectTicket(t *testing.T) {
	s := originalTestStore(t)
	ctx := context.Background()
	input := presentationInput()
	original, err := s.AdmitPresentation(ctx, input, PresentationLimits{Total: 10, PerMinute: 10})
	if err != nil {
		t.Fatal(err)
	}
	key := PresentationOperationKey(input.Scope, input.RequestID)
	var tickets atomic.Int64
	var wg sync.WaitGroup
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fresh := &Store{Home: s.Home}
			_, first, err := fresh.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "queued", "claimed")
			if err != nil {
				t.Error(err)
			}
			if first {
				tickets.Add(1)
			}
		}()
	}
	wg.Wait()
	if tickets.Load() != 1 {
		t.Fatalf("effect tickets = %d", tickets.Load())
	}
	input.ViewID = "ignored-retry-view"
	repeated, err := (&Store{Home: s.Home}).AdmitPresentation(ctx, input, PresentationLimits{Total: 10, PerMinute: 10})
	if err != nil || repeated.ViewID != original.ViewID || repeated.Phase != "claimed" {
		t.Fatalf("original lost: %#v %v", repeated, err)
	}
	observed, first, err := (&Store{Home: s.Home}).TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "queued", "claimed")
	if err != nil || first || observed.Phase != "claimed" {
		t.Fatal("restart replayed an uncertain effect", first, err)
	}
	rendered, first, err := s.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "claimed", "rendered")
	if err != nil || !first || rendered.Phase != "rendered" {
		t.Fatal(err)
	}
	if _, first, err := s.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "claimed", "rendered"); err != nil || first {
		t.Fatal("duplicate acknowledgment changed receipt", err)
	}
}
func TestPresentationOwnerWindowAndPayloadFences(t *testing.T) {
	s := originalTestStore(t)
	ctx := context.Background()
	input := presentationInput()
	input.Phase = "review"
	if _, err := s.AdmitPresentation(ctx, input, PresentationLimits{Total: 10, PerMinute: 10}); err != nil {
		t.Fatal(err)
	}
	key := PresentationOperationKey(input.Scope, input.RequestID)
	for _, change := range []func(*PresentationOperation){func(v *PresentationOperation) { v.Digest = strings.Repeat("d", 64) }, func(v *PresentationOperation) { v.Context = `{"intent":"changed"}` }, func(v *PresentationOperation) { v.WindowIncarnation = "different-document" }} {
		changed := input
		change(&changed)
		if _, err := s.AdmitPresentation(ctx, changed, PresentationLimits{Total: 10, PerMinute: 10}); !errors.Is(err, ErrOriginalConflict) {
			t.Fatal("conflicting duplicate admitted", err)
		}
	}
	for _, target := range [][3]string{{strings.Repeat("d", 64), input.WindowID, input.WindowIncarnation}, {input.Owner, "foreign-window", input.WindowIncarnation}, {input.Owner, input.WindowID, "stale-document"}} {
		if _, _, err := s.TransitionPresentation(ctx, key, target[0], target[1], target[2], "review", "queued"); !errors.Is(err, ErrOriginalNotFound) {
			t.Fatal("foreign target authorized", err)
		}
		rows, err := s.PresentationsForWindow(ctx, target[0], target[1], target[2])
		if err != nil || len(rows) != 0 {
			t.Fatal("foreign window observed another request", err)
		}
	}
	if _, _, err := s.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "queued", "claimed"); !errors.Is(err, ErrOriginalConflict) {
		t.Fatal("review bypassed", err)
	}
	if _, _, err := s.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "review", "queued"); err != nil {
		t.Fatal(err)
	}
}
func TestPresentationBudgetDenialIsAnOriginalAndDoesNotConsumeConnectionJournal(t *testing.T) {
	s := originalTestStore(t)
	ctx := context.Background()
	first := presentationInput()
	if _, err := s.AdmitPresentation(ctx, first, PresentationLimits{Total: 1, PerMinute: 1}); err != nil {
		t.Fatal(err)
	}
	second := first
	second.RequestID = "request-two"
	second.ViewID = "view-two"
	denied, err := s.AdmitPresentation(ctx, second, PresentationLimits{Total: 1, PerMinute: 1})
	if err != nil || denied.Phase != "rejected" {
		t.Fatalf("budget not enforced: %#v %v", denied, err)
	}
	again, err := s.AdmitPresentation(ctx, second, PresentationLimits{Total: 100, PerMinute: 60})
	if err != nil || again != denied {
		t.Fatal("retry changed original budget denial", err)
	}
	for i := 0; i < 8; i++ {
		v := second
		v.RequestID = fmt.Sprint("extra-", i)
		_, _ = s.AdmitPresentation(ctx, v, PresentationLimits{Total: 1, PerMinute: 1})
	}
	second.RequestID = "capacity"
	if _, err := s.AdmitPresentation(ctx, second, PresentationLimits{Total: 1, PerMinute: 1}); !errors.Is(err, ErrOriginalCapacity) {
		t.Fatal("scope denial journal unbounded", err)
	}
	calls := 0
	if _, err := s.AdmitOriginal(ctx, originalTestInput(), func() error { calls++; return nil }); err != nil || calls != 1 {
		t.Fatal("presentation consumed connection originals", err)
	}
}
func TestPresentationMissingJournalFailsClosedAfterInitialization(t *testing.T) {
	s := originalTestStore(t)
	input := presentationInput()
	ctx := context.Background()
	if _, err := s.AdmitPresentation(ctx, input, PresentationLimits{Total: 10, PerMinute: 10}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.Home, "data", "presentation-operations.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Store{Home: s.Home}).AdmitPresentation(ctx, input, PresentationLimits{Total: 10, PerMinute: 10}); !errors.Is(err, ErrOriginalUnavailable) {
		t.Fatal("lost authoritative receipt reset to empty", err)
	}
}

func TestPresentationExpiryIsPersistentAndCannotOverruleConsumption(t *testing.T) {
	for _, phase := range []string{"review", "queued", "claimed", "rendered"} {
		t.Run(phase, func(t *testing.T) {
			s := originalTestStore(t)
			ctx := context.Background()
			input := presentationInput()
			if phase == "review" {
				input.Phase = phase
			}
			original, err := s.AdmitPresentation(ctx, input, PresentationLimits{Total: 10, PerMinute: 10})
			if err != nil {
				t.Fatal(err)
			}
			key := PresentationOperationKey(input.Scope, input.RequestID)
			if phase == "claimed" || phase == "rendered" {
				if _, first, err := s.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "queued", "claimed"); err != nil || !first {
					t.Fatal("claim", first, err)
				}
			}
			if phase == "rendered" {
				if _, _, err := s.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "claimed", "rendered"); err != nil {
					t.Fatal(err)
				}
			}
			observed, err := s.presentationAt(ctx, key, original.ExpiresAtMS+1)
			if err != nil {
				t.Fatal(err)
			}
			want := phase
			if phase == "review" || phase == "queued" {
				want = "expired"
			}
			if observed.Phase != want {
				t.Fatalf("expiry changed consumption: got %s want %s", observed.Phase, want)
			}
			reopened := &Store{Home: s.Home}
			restored, err := reopened.Presentation(ctx, key)
			if err != nil || restored.Phase != want {
				t.Fatal("authoritative expiry did not survive reopen", restored.Phase, err)
			}
			if want == "expired" {
				to := "claimed"
				if phase == "review" {
					to = "queued"
				}
				if _, first, err := reopened.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, phase, to); err == nil || first {
					t.Fatal("expired intent gained an effect", first, err)
				}
				duplicate, err := reopened.AdmitPresentation(ctx, input, PresentationLimits{Total: 10, PerMinute: 10})
				if err != nil || duplicate.Phase != "expired" || duplicate.ViewID != original.ViewID {
					t.Fatal("duplicate resurrected an expired original", duplicate.Phase, err)
				}
			}
		})
	}
}

func TestPresentationExpiryAndClaimHaveOneAuthoritativeWinner(t *testing.T) {
	s := originalTestStore(t)
	ctx := context.Background()
	input := presentationInput()
	original, err := s.AdmitPresentation(ctx, input, PresentationLimits{Total: 10, PerMinute: 10})
	if err != nil {
		t.Fatal(err)
	}
	key := PresentationOperationKey(input.Scope, input.RequestID)
	var effects atomic.Int64
	var expired atomic.Bool
	var wg sync.WaitGroup
	begin := make(chan struct{})
	for n := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-begin
			fresh := &Store{Home: s.Home}
			if n%2 == 0 {
				value, err := fresh.presentationAt(ctx, key, original.ExpiresAtMS+1)
				if err != nil {
					t.Error(err)
					return
				}
				if value.Phase == "expired" {
					expired.Store(true)
				}
			} else {
				_, first, err := fresh.TransitionPresentation(ctx, key, input.Owner, input.WindowID, input.WindowIncarnation, "queued", "claimed")
				if err != nil && !errors.Is(err, ErrOriginalConflict) {
					t.Error(err)
				}
				if first {
					effects.Add(1)
				}
			}
		}()
	}
	close(begin)
	wg.Wait()
	if effects.Load() > 1 || expired.Load() && effects.Load() != 0 {
		t.Fatal("expiry and effect both won", expired.Load(), effects.Load())
	}
	value, err := (&Store{Home: s.Home}).Presentation(ctx, key)
	if err != nil || value.Phase != "expired" && value.Phase != "claimed" {
		t.Fatal("missing authoritative winner", value.Phase, err)
	}
	if (value.Phase == "expired") != expired.Load() {
		t.Fatal("receipt disagrees with authoritative original", value.Phase, expired.Load())
	}
}
