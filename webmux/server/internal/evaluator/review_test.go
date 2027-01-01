package evaluator

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestDecodeReviewKeepsProviderContract(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		valid       bool
	}{
		{"empty object", "{}", true},
		{"legacy null", "null", true},
		{"trailing whitespace", "{\"summary\":\"ok\"} \n", true},
		{"two actions", "{\"actions\":[{},{}]}", true},
		{"empty body", "", false},
		{"unknown field", "{\"command\":\"run\"}", false},
		{"unknown action field", "{\"actions\":[{\"command\":\"run\"}]}", false},
		{"second value", "{} {}", false},
		{"trailing junk", "{}x", false},
		{"three actions", "{\"actions\":[{},{},{}]}", false},
		{"wrong action type", "{\"actions\":true}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeReview(tc.reply)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v: %v", tc.valid, err)
			}
			if err != nil && err.Error() != "Provider returned an invalid review. Select a compatible model/provider or retry after repair." {
				t.Fatal("changed operator repair message:", err)
			}
		})
	}
	for _, size := range []int{8000, 8001} {
		raw, err := json.Marshal(Decision{Summary: strings.Repeat("x", size)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = decodeReview(string(raw))
		if (err == nil) != (size == 8000) {
			t.Fatalf("summary bytes=%d: %v", size, err)
		}
	}
}

func TestPrepareSteeringKeepsChannelsAndTrustedBindings(t *testing.T) {
	const invalid = "Unbound target, unsupported channel or intervention, or missing/bounded evidence rationale."
	const missingInput = "Exact server-authored placement input is unavailable."
	const unsafe = "Specific finding contains control input or exceeds the native advice limit."
	for _, tc := range []struct {
		name, kind, code, reason, input, wantError string
		advice, resume, proposal                   bool
	}{
		{name: "ordinary advice", code: "event_wait", advice: true},
		{name: "unauthorized advice", code: "event_wait", wantError: invalid},
		{name: "resume is not advice", code: "resume_goal", advice: true, wantError: invalid},
		{name: "trusted paused goal", code: "resume_goal", resume: true},
		{name: "paused goal cannot receive advice", code: "event_wait", resume: true, wantError: invalid},
		{name: "proposal needs its own permission", code: "propose_work", advice: true, wantError: invalid},
		{name: "authorized proposal", code: "propose_work", advice: true, proposal: true},
		{name: "work placement", kind: "work-placement", code: "place_work", advice: true, input: "exact server work"},
		{name: "migration placement", kind: "migration-placement", code: "migrate_work", advice: true, input: "exact server migration"},
		{name: "placement requires exact input", kind: "work-placement", code: "place_work", advice: true, wantError: missingInput},
		{name: "placement rejects ordinary advice", kind: "work-placement", code: "event_wait", advice: true, input: "exact", wantError: invalid},
		{name: "migration rejects work placement", kind: "migration-placement", code: "place_work", advice: true, input: "exact", wantError: invalid},
		{name: "ordinary target rejects migration", code: "migrate_work", advice: true, wantError: invalid},
		{name: "unknown intervention", code: "unknown", advice: true, wantError: invalid},
		{name: "blank finding", code: "event_wait", reason: " ", advice: true, wantError: invalid},
		{name: "oversized finding", code: "event_wait", reason: strings.Repeat("x", 4001), advice: true, wantError: invalid},
		{name: "unsafe finding", code: "event_wait", reason: "hidden\x1b[2J", advice: true, wantError: unsafe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reason := tc.reason
			if reason == "" {
				reason = "The owned worker is polling unchanged output."
			}
			observation := Observation{ID: "owned", Kind: tc.kind, CanSteer: tc.advice, CanResumeGoal: tc.resume,
				CanProposeWork: tc.proposal, ActionInput: tc.input, ResumeGoalBinding: "trusted-pause",
				BrokerSession: "private-terminal", ConfigurationRevision: "original-revision"}
			window := map[string]Observation{"owned": observation}
			plan, err := prepareSteering(Action{Target: "owned", Intervention: tc.code, Reason: reason}, window)
			if tc.wantError != "" {
				if err == nil || err.Error() != tc.wantError {
					t.Fatalf("want %q, got %v", tc.wantError, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(plan.observation, observation) {
					t.Fatal("trusted observation changed during preparation")
				}
				key := "owned:" + tc.code
				if tc.code == "resume_goal" {
					key += ":trusted-pause"
				}
				if plan.cooldownKey != key {
					t.Fatalf("cooldown identity changed: %q", plan.cooldownKey)
				}
				if tc.input != "" {
					if plan.auditInput != tc.input || plan.instruction != Interventions[tc.code] {
						t.Fatal("placement replaced the exact server input")
					}
				} else if plan.auditInput != plan.instruction || !strings.Contains(plan.instruction, reason) {
					t.Fatal("audit and delivered advice disagree")
				}
			}
			if !reflect.DeepEqual(window["owned"], observation) {
				t.Fatal("preparation mutated trusted observations")
			}
		})
	}
	if _, err := prepareSteering(Action{Target: "absent", Intervention: "event_wait", Reason: "unchanged"}, nil); err == nil || err.Error() != invalid {
		t.Fatal("unbound target admitted:", err)
	}
}
