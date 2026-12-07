package httpapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func TestEvaluatorHistoryLargeFirstRecordDoesNotHideFailure(t *testing.T) {
	exit := 23
	items := []protocol.TranscriptItem{
		{ID: "large", TurnID: "turn-one", Type: "commandExecution", Text: "command prefix\n" + strings.Repeat("<&🙂", 400) + "\nlatest output", Status: "completed", Truncated: true},
		{ID: "failure", TurnID: "turn-one", Type: "commandExecution", Text: "focused check failed", Status: "failed", ExitCode: &exit},
		{ID: "older", TurnID: "turn-before", Type: "agentMessage", Text: "earlier task context"},
	}
	before := append([]protocol.TranscriptItem{}, items...)
	raw := evaluatorNativeHistory(items, 2400)
	var result evaluatorNativeWindow
	if len(raw) > 2400 || json.Unmarshal(raw, &result) != nil || len(result.Items) != 3 || result.HistoryComplete || result.OmittedItems != 0 || result.InputItems != 3 {
		t.Fatal(string(raw))
	}
	if result.Items[0].ID != "large" || !result.Items[0].Truncated || !strings.Contains(result.Items[0].Text, "middle omitted") || !strings.HasPrefix(result.Items[0].Text, "command prefix") || !strings.HasSuffix(result.Items[0].Text, "latest output") {
		t.Fatal(result.Items[0])
	}
	if result.Items[1].ID != "failure" || result.Items[1].Status != "failed" || result.Items[1].ExitCode == nil || *result.Items[1].ExitCode != 23 {
		t.Fatal("failure status lost", result.Items[1])
	}
	if !reflect.DeepEqual(before, items) {
		t.Fatal("reviewer modified authorized source records")
	}
}

func TestEvaluatorHistoryBudgetsEncodedBytesAndMarksPartialCoverage(t *testing.T) {
	items := []protocol.TranscriptItem{}
	for i := 0; i < 20; i++ {
		items = append(items, protocol.TranscriptItem{ID: fmt.Sprintf("item-%02d", i), Type: "agentMessage", Text: strings.Repeat("<&🙂\\\"", 300), Truncated: i == 0})
	}
	for _, limit := range []int{128, 512, 1000, 6000, 8000} {
		raw := evaluatorNativeHistory(items, limit)
		var result evaluatorNativeWindow
		if len(raw) > limit || !utf8.Valid(raw) || json.Unmarshal(raw, &result) != nil || result.HistoryComplete || result.InputItems != len(items) || result.OmittedItems != len(items)-len(result.Items) || len(result.Items) > 32 {
			t.Fatal(limit, string(raw))
		}
		truncated := 0
		for i, item := range result.Items {
			if item.ID != items[i].ID || !item.Valid() {
				t.Fatal("identity/order/UTF-8 lost", limit, item)
			}
			if item.Truncated {
				truncated++
			}
		}
		if truncated != result.TruncatedItems {
			t.Fatal("missing excerpt coverage", result)
		}
		if limit >= 1000 && len(result.Items) < 2 {
			t.Fatal("large first record monopolized budget", limit, result)
		}
	}
}

func TestEvaluatorHistorySkipsOversizedIdentityAndPreservesExistingTruncation(t *testing.T) {
	items := []protocol.TranscriptItem{{ID: strings.Repeat("x", 256), TurnID: strings.Repeat("y", 256), Type: "agentMessage", Text: "large identity"}, {ID: "visible", Type: "agentMessage", Text: "small upstream excerpt", Truncated: true}}
	var result evaluatorNativeWindow
	raw := evaluatorNativeHistory(items, 650)
	if json.Unmarshal(raw, &result) != nil || len(result.Items) != 1 || result.Items[0].ID != "visible" || !result.Items[0].Truncated || result.OmittedItems != 1 || result.TruncatedItems != 1 {
		t.Fatal(string(raw))
	}
}

func TestEvaluatorHistoryUsesSpareBudgetForSmallRecords(t *testing.T) {
	items := []protocol.TranscriptItem{}
	for i := 0; i < 16; i++ {
		items = append(items, protocol.TranscriptItem{ID: fmt.Sprintf("small-%02d", i), Type: "agentMessage", Text: "small recent record"})
	}
	raw := evaluatorNativeHistory(items, 6000)
	var w evaluatorNativeWindow
	if json.Unmarshal(raw, &w) != nil || len(w.Items) != len(items) || w.OmittedItems != 0 {
		t.Fatal(string(raw))
	}
}
