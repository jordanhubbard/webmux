package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func TestCoordinationReservationPhasesReleaseBrokerAndPreserveSingleAdmission(t *testing.T) {
	var admits, statuses atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == coordinationReservationsPath {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			var exchange reservationExchange
			if err := json.Unmarshal(data, &exchange); err != nil {
				t.Error(err)
				return
			}
			switch exchange.Operation {
			case "admit":
				admits.Add(1)
			case "status":
				statuses.Add(1)
			default:
				t.Error("unexpected reservation operation")
			}
		}
		next.ServeHTTP(w, r)
	})
	// Keep the same interruption boundary as the original new-grant control:
	// an intent is durable and no background poller has attempted it.
	p.a.sessionCoord.cancel()
	<-p.a.sessionCoord.done
	p.a.sessionCoord.cancel = nil
	p.reservations(t, true)
	node, err := p.a.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	inputs := mustCoordinationInputs(t, p.a, node)
	intent := plane.Request{ID: "reservation-phase-control", Action: "reserve", Resource: "node:" + p.remote[0].Subject.Node + ":heavy"}
	route := p.a.coordinationReservationRoute(p.access[0].Subject, intent, inputs)
	pending, err := p.a.sessionCoord.service.ExecuteRouted(node, p.access[0].Capability, inputs, intent, route)
	if err != nil || pending.Status != "reservation-pending" || pending.Shared == nil {
		t.Fatal("intent was not retained before diagnostic resolution", pending, err)
	}
	var phases []string
	phase := func(name string) {
		phases = append(phases, name)
		// The real buffered phase logger must run outside broker critical
		// sections, even when its writer performs a snapshot read.
		done := make(chan struct{})
		go func() {
			_ = p.a.sessions.WithCoordinationSnapshot(func([]session.Session) error { return nil })
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("reservation diagnostics retained the broker lock", name)
		}
	}
	p.a.logger = slog.New(slog.NewJSONHandler(coordinationDiagnosticWriter(func(data []byte) (int, error) {
		var entry struct {
			Message string `json:"msg"`
			Phase   string `json:"phase"`
		}
		if err := json.Unmarshal(data, &entry); err != nil {
			t.Error(err)
			return 0, err
		}
		if entry.Message == "coordination reservation resolution" && strings.HasPrefix(entry.Phase, "reservation-") {
			phase(entry.Phase)
		}
		return len(data), nil
	}), &slog.HandlerOptions{Level: slog.LevelDebug}))
	granted, err := p.a.resolveCoordinationReservation(context.Background(), node, p.access[0].Capability, intent, 42)
	if err != nil || granted.Status != "reserved" || granted.Fence != 1 || granted.Lease == nil || !granted.Lease.Current {
		t.Fatal("diagnostics changed reservation admission", granted, err)
	}
	want := []string{
		"reservation-intent-begin", "reservation-intent-end",
		"reservation-peer-begin", "reservation-peer-end",
		"reservation-snapshot-begin", "reservation-snapshot-end",
		"reservation-bindings-begin", "reservation-bindings-end",
		"reservation-attempt-begin", "reservation-attempt-end",
		"reservation-peer-recheck-begin", "reservation-peer-recheck-end",
		"reservation-admit-rpc-begin", "reservation-admit-rpc-end",
	}
	if !reflect.DeepEqual(phases, want) {
		t.Fatal("missing, reordered or data-bearing phase fields", phases)
	}
	// A repeated resolution must recover the first result through status;
	// it cannot issue another admission or advance the remote fencing token.
	phases = nil
	again, err := p.a.resolveCoordinationReservation(context.Background(), node, p.access[0].Capability, intent, 42)
	if err != nil || again.Fence != granted.Fence || again.Record != granted.Record || again.Lease == nil || !again.Lease.Current {
		t.Fatal("diagnostics changed recovery of the original reservation", again, err)
	}
	want = []string{
		"reservation-intent-begin", "reservation-intent-end",
		"reservation-peer-begin", "reservation-peer-end",
		"reservation-status-rpc-begin", "reservation-status-rpc-end",
	}
	if !reflect.DeepEqual(phases, want) || admits.Load() != 1 || statuses.Load() != 1 {
		t.Fatal("recovered reservation attempted a new admission", phases, admits.Load(), statuses.Load())
	}
}
