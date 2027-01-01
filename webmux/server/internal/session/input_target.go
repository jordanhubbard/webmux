package session

import (
	"fmt"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

// The nonce belongs only to a live run. A restored broker or another session
// cannot reuse an asynchronous input target even when its counters start over.
func inputTarget(nonce string, epoch uint64) string {
	return fmt.Sprintf("%s:%d", nonce, epoch)
}

func (b *Broker) invalidateInputTargetLocked(e *entry, r *run) {
	r.inputEpoch.Add(1)
	b.broadcastLocked(e, Event{"type": "input_target", "session_id": e.value.ID, "input_target": ""})
}

// Both authenticated terminal hints and host snapshots cross this boundary.
// Repeated observations of one waiter do not invalidate a new target again.
func (b *Broker) setRecoveryControlLocked(e *entry, r *run, next *recovery.Event) {
	previous := r.recoveryControl
	r.recoveryControl = next
	wasWaiting := previous != nil && previous.Mode == "waiting"
	waiting := next != nil && next.Mode == "waiting"
	if waiting && (!wasWaiting || previous.Instance != next.Instance) {
		b.invalidateInputTargetLocked(e, r)
	} else if wasWaiting && !waiting {
		// Join can expose a token while recovery is pending. Even if admission
		// already advanced the epoch, no waiting-pane token may reach its successor.
		r.inputEpoch.Add(1)
		if !r.restarting.Load() {
			b.broadcastLocked(e, Event{"type": "input_target", "session_id": e.value.ID, "input_target": inputTarget(r.inputNonce, r.inputEpoch.Load())})
		}
	}
}
