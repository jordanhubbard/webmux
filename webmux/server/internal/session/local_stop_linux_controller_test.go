package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

func TestLinuxLocalStopRetainsRegistrationUntilConfirmed(t *testing.T) {
	b, store, launched := fixture(t)
	s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	selection := strings.Repeat("a", 64)
	request := LocalStopRequest{ID: "11111111-1111-4111-8111-111111111111", Selection: selection, Mode: "stop", Confirm: true}
	var dispatches, inspections, continuations int
	b.linuxLocalRPC = func(_ context.Context, rpc recovery.RPCRequest) recovery.RPCResponse {
		if rpc.SessionID != s.ID || rpc.Key != s.RecoveryKey {
			t.Fatal("wrong execution-host identity")
		}
		switch rpc.Operation {
		case "local-stop-preview":
			return recovery.RPCResponse{LocalStopSelection: selection}
		case "local-stop":
			dispatches++
			var saved document
			if err := store.ReadSessions(&saved); err != nil {
				t.Fatal(err)
			}
			intent := saved.Sessions[0].LocalStop
			if intent == nil || intent.ID != request.ID || intent.LinuxSelection != selection || saved.Sessions[0].Persistent {
				t.Fatal("dispatch preceded the durable stop intent")
			}
			return recovery.RPCResponse{Outcome: "uncertain", Error: "reply lost"}
		case "local-stop-inspect":
			inspections++
			return recovery.RPCResponse{Outcome: "uncertain"}
		case "local-stop-continue":
			continuations++
			if !rpc.Action.Confirm || rpc.Action.ID != request.ID || rpc.Action.Instance != selection {
				t.Fatal("continuation changed the confirmed stop target")
			}
			return recovery.RPCResponse{Outcome: "stopped"}
		default:
			t.Fatal("unexpected lifecycle operation", rpc.Operation)
			return recovery.RPCResponse{}
		}
	}
	if err := b.Delete("owner", s.ID); !errors.Is(err, ErrLocalStopRequired) {
		t.Fatalf("unconfirmed delete returned %v", err)
	}
	if _, err := b.StopLocal(context.Background(), "other", s.ID, request); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign stop returned %v", err)
	}
	stale := request
	stale.Selection = strings.Repeat("b", 64)
	if _, err := b.StopLocal(context.Background(), "owner", s.ID, stale); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatalf("stale selection returned %v", err)
	}
	result, err := b.StopLocal(context.Background(), "owner", s.ID, request)
	if err != nil || result.Outcome != "uncertain" {
		t.Fatalf("lost stop reply was not retained: %+v %v", result, err)
	}
	if err := b.Delete("owner", s.ID); !errors.Is(err, ErrLocalStopRequired) {
		t.Fatalf("uncertain stop admitted deletion: %v", err)
	}
	if _, err := b.Reconnect("owner", s.ID, ""); !errors.Is(err, ErrLocalStopRequired) {
		t.Fatalf("pending stop admitted replacement: %v", err)
	}
	// Repeating the request inspects; it never sends a second Stop.
	result, err = b.StopLocal(context.Background(), "owner", s.ID, request)
	if err != nil || result.Outcome != "uncertain" || dispatches != 1 || inspections != 1 || continuations != 0 {
		t.Fatalf("ordinary retry did more than inspect the original operation: %+v %v", result, err)
	}
	request.Mode = "continue"
	result, err = b.StopLocal(context.Background(), "owner", s.ID, request)
	if err != nil || result.Outcome != "stopped" || result.Session.LocalLifecycle.OperationID != request.ID ||
		dispatches != 1 || inspections != 1 || continuations != 1 || len(launched) != 1 {
		t.Fatalf("stop was not reconciled on its original scope: %+v %v", result, err)
	}
	if err := b.Delete("owner", s.ID); err != nil {
		t.Fatalf("confirmed stop did not admit deletion: %v", err)
	}
}
