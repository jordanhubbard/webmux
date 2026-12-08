package evaluator

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestProposalAdviceNeedsAnActiveLocalTaskAndCannotPlaceWork(t *testing.T) {
	for _, tc := range []struct {
		name, kind     string
		steer, propose bool
		resume         bool
		want           int
	}{
		{name: "active-local-task", kind: "codex", steer: true, propose: true, want: 1},
		{name: "no-local-binding", kind: "codex", steer: true},
		{name: "conversation-only", kind: "claude_conversation_advice", steer: true},
		{name: "paused-is-not-active", kind: "codex", propose: true, resume: true},
		{name: "placement-is-another-channel", kind: "work-placement", steer: true, propose: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var engine *Engine
			sends := 0
			finding := "The parser and UI checks use separate committed inputs and can proceed independently."
			cb := Callbacks{
				Observe: func(context.Context) ([]Observation, error) {
					return []Observation{{ID: "original", Kind: tc.kind, CanSteer: tc.steer, CanProposeWork: tc.propose, CanResumeGoal: tc.resume, Evidence: finding}}, nil
				},
				Complete: func(_ context.Context, prompt, _ string, _ Settings) (string, error) {
					if !strings.Contains(prompt, "can_propose_work=true") {
						t.Fatal("model was not told the proposal boundary")
					}
					b, _ := json.Marshal(Decision{Summary: "Ask the local owner for an independent unit.", Actions: []Action{
						{Target: "original", Intervention: "propose_work", Reason: finding},
						// A proposal must not let the model also admit a destination
						// against this same session observation.
						{Target: "original", Intervention: "place_work", Reason: finding},
					}})
					return string(b), nil
				},
				Steer: func(_ context.Context, o Observation, message, id string) (string, error) {
					if o.Intervention != "propose_work" || o.Kind != "codex" {
						t.Fatal("proposal crossed into another action channel", o)
					}
					if !strings.Contains(message, finding) || !strings.Contains(message, "Keep the parent task") || !strings.Contains(message, "do not choose a remote host") {
						t.Fatal("bounded local proposal instruction lost", message)
					}
					found := false
					for _, entry := range engine.View().Entries {
						if entry.Kind == "steering_intent" && entry.Input == message && entry.Receipt == id {
							found = true
						}
					}
					if !found {
						t.Fatal("proposal advice was not audited before delivery")
					}
					sends++
					return "native advice acknowledged; no assignment admitted", nil
				},
			}
			var err error
			engine, err = New(t.TempDir(), "owner", cb)
			if err != nil {
				t.Fatal(err)
			}
			engine.Tick(context.Background())
			if sends != tc.want {
				t.Fatalf("advice deliveries=%d, want %d", sends, tc.want)
			}
		})
	}
}
