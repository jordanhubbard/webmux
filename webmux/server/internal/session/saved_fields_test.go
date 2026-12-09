package session

import (
	"encoding/json"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestUnknownSavedFieldsStayPrivateAndCannotBecomeOrdinaryLaunches(t *testing.T) {
	const input = "id: retained\ntransport: local\nowner: owner\nunknown_attachment:\n  nested:\n    - original-secret\n"
	var saved Session
	if err := yaml.Unmarshal([]byte(input), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.HasSavedFields() || ordinaryLocal(saved) || saved.CoordinationRemote() {
		t.Fatal("unrecognized attachment metadata became ordinary session authority")
	}
	public, err := json.Marshal(saved)
	if err != nil || !strings.Contains(string(public), `"external_attachment":true`) || strings.Contains(string(public), "unknown_attachment") || strings.Contains(string(public), "original-secret") {
		t.Fatalf("saved metadata leaked or review marker missing: %s %v", public, err)
	}
	copy := saved.clone()
	copy.SavedFields["unknown_attachment"].(map[string]any)["nested"].([]any)[0] = "changed"
	retained, err := yaml.Marshal(saved)
	if err != nil || !strings.Contains(string(retained), "unknown_attachment:") || !strings.Contains(string(retained), "original-secret") || strings.Contains(string(retained), "changed") {
		t.Fatalf("clone or serialization lost original private metadata: %s %v", retained, err)
	}
	var restored Session
	if err := yaml.Unmarshal(retained, &restored); err != nil || !restored.HasSavedFields() || ordinaryLocal(restored) {
		t.Fatalf("quarantine did not survive persistence: %+v %v", restored, err)
	}
}

func TestUnknownSavedFieldShapesCannotBorrowAttachmentApproval(t *testing.T) {
	for _, fields := range []map[string]any{
		nil,
		{"unknown_attachment": "unrecognized-role"},
		{"unknown_attachment": map[string]any{}, "unknown_role": "unrecognized"},
		{"unknown_attachment": map[string]any{"non_json": map[any]any{1: "value"}}},
	} {
		if (Session{SavedFields: fields}).reviewableSavedFields() {
			t.Fatalf("unsupported metadata shape became reviewable: %+v", fields)
		}
	}
	if !(Session{SavedFields: map[string]any{"unknown_attachment": map[string]any{"target": "kept"}}}).reviewableSavedFields() {
		t.Fatal("opaque metadata prevented separate native destination review")
	}
}

func TestRecoveryDoesNotPublishUnrecognizedSavedIdentity(t *testing.T) {
	b, _, _ := fixture(t)
	saved := create(t, b, "owner")
	b.mu.Lock()
	b.entries[saved.ID].value.SavedFields = map[string]any{"unknown_attachment": map[string]any{"private_identity": "retained-private-canary"}}
	b.mu.Unlock()
	view, err := b.Recovery("owner", saved.ID)
	if err != nil || view.LifecycleOwner != "saved-attachment" || view.CanRestart || view.CanResumeCLI || view.CanReplay {
		t.Fatalf("unrecognized attachment gained recovery authority: %+v %v", view, err)
	}
	if !strings.Contains(view.Message, "not been verified") || strings.Contains(view.Message, "left running") {
		t.Fatalf("unrecognized attachment claimed process/protocol evidence: %q", view.Message)
	}
	public, err := json.Marshal(view)
	if err != nil || strings.Contains(string(public), "retained-private-canary") || strings.Contains(string(public), "private_identity") {
		t.Fatalf("saved identity leaked through recovery: %s %v", public, err)
	}
}
