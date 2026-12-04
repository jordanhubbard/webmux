package sessionprotocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func presentationFixture() ViewOpenOperation {
	p := Principal{AuthorityID: "webmux:node", SubjectID: "account:owner"}
	return ViewOpenOperation{Contract: PresentationContract, RequestID: "request-one", Operation: "view.open", Intent: "additional-tab",
		Target: Selection{Contract: Contract, AuthorityID: p.AuthorityID, AuthorityEpoch: "grant-one", HostID: "node", RuntimeID: "webmux", RuntimeIncarnation: "runtime-one", Owner: p, SessionID: "session-one", SessionIncarnation: "session-epoch", Revision: "session-revision", ExpiresAtMS: 2000000000000},
		Window: ResourceSelection{Contract: ResourceContract, AuthorityID: p.AuthorityID, AuthorityEpoch: "grant-one", HostID: "node", RuntimeID: "webmux", RuntimeIncarnation: "runtime-one", Owner: p, ResourceKind: PresentationWindowKind, ResourceID: "window-one", ResourceIncarnation: "document-one", Revision: "window-revision", ExpiresAtMS: 2000000000000}}
}

func TestViewOpenRetainsIndependentExactTargetAndWindow(t *testing.T) {
	original := presentationFixture()
	// Independent identities must survive the wire, never silently retarget to a
	// similarly named current session/window. Authorization remains the adapter's job.
	original.Window.Owner = Principal{AuthorityID: "webmux:other", SubjectID: "account:receiver"}
	original.Window.AuthorityID = original.Window.Owner.AuthorityID
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeViewOpenOperation(raw)
	if err != nil || decoded != original {
		t.Fatalf("wire changed exact selection: %#v %v", decoded, err)
	}
}

func TestViewOpenRejectsAmbiguousOrExecutablePayloads(t *testing.T) {
	raw, err := json.Marshal(presentationFixture())
	if err != nil {
		t.Fatal(err)
	}
	valid := string(raw)
	cases := map[string]string{
		"duplicate request":   strings.Replace(valid, `"request_id":"request-one"`, `"request_id":"request-one","request_id":"other"`, 1),
		"escaped duplicate":   strings.Replace(valid, `"request_id":"request-one"`, `"request_id":"request-one","request_\u0069d":"other"`, 1),
		"owner duplicate":     strings.Replace(valid, `"subject_id":"account:owner"`, `"subject_id":"account:owner","subject_id":"account:foreign"`, 1),
		"wrong operation":     strings.Replace(valid, `"operation":"view.open"`, `"operation":"connection.open"`, 1),
		"reuse existing tab":  strings.Replace(valid, `"intent":"additional-tab"`, `"intent":"select-existing"`, 1),
		"missing window":      strings.Replace(valid, `"window":`, `"omitted":`, 1),
		"wrong resource":      strings.Replace(valid, PresentationWindowKind, "connection.ssh", 1),
		"arbitrary command":   strings.TrimSuffix(valid, "}") + `,"command":"echo unsafe"}`,
		"arbitrary url":       strings.TrimSuffix(valid, "}") + `,"url":"https://example.invalid"}`,
		"terminal input":      strings.TrimSuffix(valid, "}") + `,"text":"submit"}`,
		"trailing document":   valid + `{}`,
		"fractional deadline": strings.Replace(valid, `"expires_at_ms":2000000000000`, `"expires_at_ms":2000000000000.5`, 1),
		"oversize":            strings.Repeat(" ", MaxViewOpenBytes) + valid,
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeViewOpenOperation([]byte(value)); err == nil {
				t.Fatal("ambiguous or unrelated effect accepted")
			}
		})
	}
}
