package handoffcheckpoint

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"testing"
)

func TestResultCapsuleRetainsCompletionAndCannotResumeAsHandoff(t *testing.T) {
	source, store, destination := sourceFixture(t)
	source.Binding.Purpose = ResultPurpose
	source.Accounting.Current.Status = "complete"
	capsule, err := Capture(context.Background(), store, source, allow)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(capsule.Path)
	if err != nil {
		t.Fatal(err)
	}
	imported, err := Import(context.Background(), destination, capsule.Receipt, bytes.NewReader(raw), Limits{}, allow)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Receipt.Binding.Purpose != ResultPurpose {
		t.Fatal("result became a resumable handoff")
	}
	again, err := VerifyImported(context.Background(), destination, capsule.Receipt, Limits{}, allow)
	if err != nil || !reflect.DeepEqual(again, imported) {
		t.Fatal(again, err)
	}
	if _, err = ReadContinuation(context.Background(), destination, capsule.Receipt, Limits{}, allow); err == nil {
		t.Fatal("completed result admitted native continuation")
	}
}
func TestResultPurposeDoesNotLoosenHandoffAccounting(t *testing.T) {
	for _, kind := range []string{"complete-handoff", "paused-result", "unknown-purpose", "complete-original"} {
		t.Run(kind, func(t *testing.T) {
			source, store, _ := sourceFixture(t)
			switch kind {
			case "complete-handoff":
				source.Accounting.Current.Status = "complete"
			case "paused-result":
				source.Binding.Purpose = ResultPurpose
			case "unknown-purpose":
				source.Binding.Purpose = "anything"
			case "complete-original":
				source.Binding.Purpose = ResultPurpose
				source.Accounting.Current.Status = "complete"
				source.Accounting.Original.Status = "complete"
			}
			if _, err := Capture(context.Background(), store, source, allow); err == nil {
				t.Fatal("invalid result/handoff accounting accepted", kind)
			}
		})
	}
}
