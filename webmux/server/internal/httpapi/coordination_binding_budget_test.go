package httpapi

import (
	"testing"
	"time"
)

// #844: the hosted run entered bindings at 1.055s and, with a fresh 4s budget,
// answered at 5.333s, after the original 5s client header deadline.
func TestCoordinationRequestBindingDeadlinePrecedesClientHeaderDeadline(t *testing.T) {
	started := time.Unix(1000, 0)
	if got := coordinationBindingDeadline(started, started.Add(1055*time.Millisecond)); !got.Equal(started.Add(coordinationRequestBindingBudget)) {
		t.Fatal("binding budget ignored time already spent by the request", got.Sub(started))
	}
	if got := coordinationBindingDeadline(started, started.Add(100*time.Millisecond)); got.Sub(started) >= 5*time.Second {
		t.Fatal("binding budget reaches the client header deadline", got.Sub(started))
	}
	// Non-request callers keep the original four-second inspection cap.
	if got := coordinationBindingDeadline(started, started.Add(-time.Hour)); !got.Equal(started.Add(-time.Hour + 4*time.Second)) {
		t.Fatal("original four-second cap was not retained", got)
	}
}
