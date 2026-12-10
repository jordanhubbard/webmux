package recovery

import (
	"context"
	"reflect"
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
