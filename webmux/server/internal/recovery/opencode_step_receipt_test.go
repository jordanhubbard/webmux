package recovery

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestOpenCodeAdviceStepSequence(t *testing.T) {
	const delivered = "session.inbox.delivered"
	const started = "session.step.started"
	const retry = "session.retry.scheduled"
	const succeeded = "session.step.ended"
	const failed = "session.step.failed"
	const advice = "msg_advice"
	const assistant = "msg_assistant"
	event := func(kind string, seq int, advice, assistant string) openCodeStepEvent {
		t.Helper()
		raw := fmt.Sprintf(`{"type":%q,"durable":{"aggregateID":"fixture","seq":%d},"data":{"sessionID":"fixture","inboxID":%q,"assistantMessageID":%q}}`, kind, seq, advice, assistant)
		var result openCodeStepEvent
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := event(delivered, 10, advice, "")
	second := event(started, 11, "", assistant)
	for _, test := range []struct {
		name   string
		events []openCodeStepEvent
		want   string
	}{
		{"coalesced advice", []openCodeStepEvent{event(delivered, 11, "msg_other", ""), event(started, 12, "", assistant), event(succeeded, 13, "", assistant)}, "completed"},
		{"provider failure", []openCodeStepEvent{second, event(failed, 12, "", assistant)}, "failed"},
		{"retry succeeds", []openCodeStepEvent{second, event(retry, 12, "", assistant), event(started, 13, "", assistant), event(succeeded, 14, "", assistant)}, "completed"},
		{"missed step start", []openCodeStepEvent{event(succeeded, 12, "", assistant)}, ""},
		{"gap following start", []openCodeStepEvent{second, event(succeeded, 13, "", assistant)}, ""},
		{"later user prompt", []openCodeStepEvent{second, event(delivered, 12, "msg_later", ""), event(succeeded, 13, "", assistant)}, ""},
		{"different step after retry", []openCodeStepEvent{second, event(retry, 12, "", assistant), event(started, 13, "", "msg_other"), event(succeeded, 14, "", "msg_other")}, ""},
		{"different assistant", []openCodeStepEvent{second, event(succeeded, 12, "", "msg_other")}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := openCodeStepSequence{entry: advice}
			for _, next := range append([]openCodeStepEvent{first}, test.events...) {
				if !s.observe(next) {
					break
				}
			}
			if s.receipt.Outcome != test.want || test.want != "" && !s.receipt.valid() {
				t.Fatalf("step receipt = %+v, want outcome %q", s.receipt, test.want)
			}
		})
	}
}
