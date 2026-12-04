package sessionprotocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMessageOperationRetainsExactNativeSelectionAndRejectsActorClaims(t *testing.T) {
	selected := Selection{Contract: Contract, AuthorityID: "native", AuthorityEpoch: "epoch", HostID: "host",
		RuntimeID: "runtime", RuntimeIncarnation: "incarnation", Owner: Principal{AuthorityID: "native", SubjectID: "owner"},
		SessionID: "session", SessionIncarnation: "generation", Revision: "revision", ExpiresAtMS: 123456}
	raw, _ := json.Marshal(MessageOperation{RequestID: "request-1", Selection: selected, Message: "exact\nmessage"})
	op, err := DecodeMessageOperation(raw)
	if err != nil || op.Selection != selected || op.Message != "exact\nmessage" {
		t.Fatal("operation identity lost", err)
	}
	for _, bad := range [][]byte{
		[]byte(strings.Replace(string(raw), `"request_id":"request-1"`, `"request_id":"other","request_id":"request-1"`, 1)),
		[]byte(strings.Replace(string(raw), `"message":`, `"actor":"claimed","message":`, 1)),
		[]byte(strings.Replace(string(raw), `"message":"exact\nmessage"`, `"message":"\ud800"`, 1)),
		[]byte(strings.Replace(string(raw), `"message":"exact\nmessage"`, `"message":""`, 1)),
		append(append([]byte{}, raw...), raw...),
	} {
		if _, err := DecodeMessageOperation(bad); err == nil {
			t.Fatal("ambiguous operation accepted", string(bad))
		}
	}
}
