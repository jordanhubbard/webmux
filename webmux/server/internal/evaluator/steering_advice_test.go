package evaluator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestConcreteFindingReachesAuditedDispatch(t *testing.T) {
	const finding = "Monitor PID 2892136 matches its own process search.\nTrack the original SSH PID 2890502; preserve the existing build."
	sent := ""
	var engine *Engine
	cb := Callbacks{
		Observe: func(context.Context) ([]Observation, error) { return []Observation{{ID: "owned", CanSteer: true}}, nil },
		Complete: func(context.Context, string, string, Settings) (string, error) {
			b, _ := json.Marshal(Decision{Summary: "Self-matching monitor", Actions: []Action{{Target: "owned", Intervention: "event_wait", Reason: finding}}})
			return string(b), nil
		},
		Steer: func(_ context.Context, _ Observation, message, id string) (string, error) {
			if !strings.Contains(message, "Monitor PID 2892136 matches its own process search.") || !strings.Contains(message, "original SSH PID 2890502") || !strings.Contains(message, Interventions["event_wait"]) {
				t.Fatal("specific diagnosis lost", message)
			}
			if strings.ContainsAny(message, "\r\n\x00\x1b") || len("WebMux independent evaluator: "+message) > 4096 {
				t.Fatal("native transport contract violated")
			}
			found := false
			for _, entry := range engine.View().Entries {
				if entry.Kind == "steering_intent" && entry.Input == message && entry.Receipt == id {
					found = true
				}
			}
			if !found {
				t.Fatal("actual input not committed before dispatch")
			}
			sent = message
			return "acknowledged", nil
		},
	}
	var err error
	engine, err = New(t.TempDir(), "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	engine.Tick(context.Background())
	if sent == "" {
		t.Fatal("finding was not dispatched")
	}
	for _, entry := range engine.View().Entries {
		if entry.Kind == "steering_receipt" && entry.Input != sent {
			t.Fatal("receipt describes different input")
		}
	}
}

func TestUnsafeOrOversizedFindingNeverCreatesIntent(t *testing.T) {
	for name, reason := range map[string]string{"control": "PID\x1b[2J", "nul": "PID\x00hidden", "oversized": strings.Repeat("x", 4000), "multibyte": strings.Repeat("界", 1300)} {
		t.Run(name, func(t *testing.T) {
			sends := 0
			cb := Callbacks{Observe: func(context.Context) ([]Observation, error) { return []Observation{{ID: "owned", CanSteer: true}}, nil }, Complete: func(context.Context, string, string, Settings) (string, error) {
				b, _ := json.Marshal(Decision{Summary: "bounded advice", Actions: []Action{{Target: "owned", Intervention: "event_wait", Reason: reason}}})
				return string(b), nil
			}, Steer: func(context.Context, Observation, string, string) (string, error) { sends++; return "", nil }}
			e, err := New(t.TempDir(), "owner", cb)
			if err != nil {
				t.Fatal(err)
			}
			e.Tick(context.Background())
			if sends != 0 {
				t.Fatal("invalid finding dispatched")
			}
			refused := false
			for _, entry := range e.View().Entries {
				if entry.Kind == "steering_intent" {
					t.Fatal("invalid advice consumed a one-attempt intent")
				}
				if entry.Kind == "refused" {
					refused = true
				}
			}
			if !refused {
				t.Fatal("missing visible refusal")
			}
		})
	}
}
