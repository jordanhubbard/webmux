package recovery

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"testing"
)

func TestExecutionBootSnapshotNegotiatesSignedEvidence(t *testing.T) {
	hostFixture(t)
	previous := executionBoot("host", "11111111-1111-4111-8111-111111111111")
	current := executionBoot("host", "22222222-2222-4222-8222-222222222222")
	if previous == nil || current == nil || previous.Host != current.Host || previous.Boot == current.Boot {
		t.Fatal("execution boot did not distinguish separate boots of one host")
	}
	if err := RecordHostEvent(Event{Kind: "cli", CLI: "codex", Instance: "viewer",
		NativeEvidence: "native-selection", ExecutionBoot: previous}); err != nil {
		t.Fatal(err)
	}
	if _, err := updateHostState(testHostSession, testHostKey, false, func(state *HostState) error {
		state.Control = &Event{Kind: "control", Mode: "waiting", Instance: "waiting", ExecutionBoot: current}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, negotiated := range []bool{false, true} {
		response := HostRPC(context.Background(), RPCRequest{
			Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey,
			ExecutionBootEvidence: negotiated,
		})
		if response.Error != "" {
			t.Fatal(response.Error)
		}
		events := map[string]*ExecutionBoot{}
		for _, event := range response.Events {
			if !Verify(event, testHostKey) {
				t.Fatal("boot negotiation changed the authenticated packet contract")
			}
			events[event.Kind] = event.ExecutionBoot
		}
		if negotiated && (!reflect.DeepEqual(events["cli"], previous) || !reflect.DeepEqual(events["control"], current)) {
			t.Fatal("negotiated execution boot stamps did not survive the snapshot")
		}
		if !negotiated && (events["cli"] != nil || events["control"] != nil) {
			t.Fatal("a legacy reader received a new field in its signed events")
		}
	}
}

func TestOpenCodeBootSurvivesSignedHostObservation(t *testing.T) {
	hostFixture(t)
	t.Setenv("TMUX", "")
	event := Event{Kind: "cli", CLI: "opencode", Version: openCodeV2Version,
		Platform: "linux", Instance: "viewer", NativeEvidence: "native-api",
		SessionID: "ses_12345678", StateFile: "/fixture/opencode.db",
		ExecutionBoot: executionBoot("host", "11111111-1111-4111-8111-111111111111")}
	var output bytes.Buffer
	if err := Emit(event, &output); err != nil {
		t.Fatal(err)
	}
	var decoder Decoder
	if _, events := decoder.Feed(output.String()); len(events) != 1 || !Verify(events[0], testHostKey) || events[0].ExecutionBoot != nil {
		t.Fatal("the signed OpenCode terminal event must be readable by older controllers")
	}
	for _, negotiated := range []bool{false, true} {
		response := HostRPC(context.Background(), RPCRequest{Protocol: 1, Operation: "snapshot",
			SessionID: testHostSession, Key: testHostKey, ExecutionBootEvidence: true, OpenCodeBootEvidence: negotiated, OpenCodeTaskEvidence: true})
		cli := slices.IndexFunc(response.Events, func(event Event) bool { return event.Kind == "cli" })
		if response.Error != "" || cli < 0 {
			t.Fatalf("OpenCode observation missing from host snapshot: %v", response.Error)
		}
		saved := response.Events[cli]
		if !Verify(saved, testHostKey) || negotiated != reflect.DeepEqual(saved.ExecutionBoot, event.ExecutionBoot) {
			t.Fatal("the authenticated snapshot did not honor boot negotiation")
		}
	}
	for _, evidence := range []string{"unavailable", "launch-selector"} {
		invalid := event
		invalid.NativeEvidence = evidence
		if invalid.Validate() == nil {
			t.Fatalf("boot evidence admitted for OpenCode identity %q", evidence)
		}
	}
}
