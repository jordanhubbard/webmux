package sessionprotocol

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestSelectionConformance(t *testing.T) {
	raw, err := os.ReadFile("../../../../docs/protocol/cooperating-sessions-selection-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Base  json.RawMessage `json:"base"`
		Now   int64           `json:"now_ms"`
		Cases []struct {
			Name     string                     `json:"name"`
			Selected map[string]json.RawMessage `json:"selected"`
			Current  map[string]json.RawMessage `json:"current"`
			Expected *string                    `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	apply := func(patch map[string]json.RawMessage) (Selection, error) {
		var values map[string]json.RawMessage
		if err := json.Unmarshal(corpus.Base, &values); err != nil {
			return Selection{}, err
		}
		for key, value := range patch {
			values[key] = value
		}
		body, _ := json.Marshal(values)
		var selection Selection
		err := json.Unmarshal(body, &selection)
		return selection, err
	}
	for _, tc := range corpus.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			selected, e1 := apply(tc.Selected)
			current, e2 := apply(tc.Current)
			err := ErrInvalidSelection
			if e1 == nil && e2 == nil {
				err = MatchSelection(selected, current, corpus.Now)
			}
			if tc.Expected == nil {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || err.Error() != *tc.Expected {
				t.Fatalf("got %v, expected %s", err, *tc.Expected)
			}
		})
	}
}

func TestOwnerIdentityAndClockAreMandatory(t *testing.T) {
	s := Selection{Contract: Contract, AuthorityID: "a", AuthorityEpoch: "e", HostID: "h",
		RuntimeID: "r", RuntimeIncarnation: "i", Owner: Principal{"a", "u"},
		SessionID: "s", SessionIncarnation: "i", Revision: "v", ExpiresAtMS: 2000}
	if err := MatchSelection(s, s, -1); err != ErrInvalidSelection {
		t.Fatal(err)
	}
	s.Owner.SubjectID = ""
	if err := s.Validate(); err != ErrInvalidSelection {
		t.Fatal(err)
	}
}

func TestSelectionWireRefusesAmbiguousIdentity(t *testing.T) {
	s := Selection{Contract: Contract, AuthorityID: "a", AuthorityEpoch: "e", HostID: "h",
		RuntimeID: "r", RuntimeIncarnation: "i", Owner: Principal{"a", "u"},
		SessionID: "s", SessionIncarnation: "i", Revision: "v", ExpiresAtMS: 2000}
	raw, _ := json.Marshal(s)
	if got, err := DecodeSelection(raw); err != nil || got != s {
		t.Fatalf("%+v %v", got, err)
	}
	text := string(raw)
	for _, bad := range []string{
		strings.Replace(text, "\"session_id\":\"s\"", "\"session_id\":\"other\",\"session_id\":\"s\"", 1),
		strings.Replace(text, "\"subject_id\":\"u\"", "\"subject_id\":\"other\",\"subject_id\":\"u\"", 1),
		strings.Replace(text, "\"subject_id\":\"u\"", "\"subject_id\":\"other\",\"subject_\\u0069d\":\"u\"", 1),
		strings.Replace(text, "\"session_id\":\"s\"", "\"extra\":false,\"session_id\":\"s\"", 1),
		strings.Replace(text, "\"subject_id\":\"u\"", "\"extra\":false,\"subject_id\":\"u\"", 1),
		strings.Replace(text, "\"revision\"", "\"REVISION\"", 1),
		strings.Replace(text, "\"subject_id\"", "\"SUBJECT_ID\"", 1),
		strings.Replace(text, "\"expires_at_ms\":2000", "\"expires_at_ms\":2e3", 1),
		strings.Replace(text, "\"expires_at_ms\":2000", "\"expires_at_ms\":2000.0", 1),
		text + "{}",
		strings.Repeat(" ", MaxSelectionBytes) + text,
	} {
		if _, err := DecodeSelection([]byte(bad)); err != ErrInvalidSelection {
			t.Fatalf("accepted ambiguous or overbound identity: %v", err)
		}
	}
	if _, err := DecodeSelection(append([]byte{0xff}, raw...)); err != ErrInvalidSelection {
		t.Fatal(err)
	}
}

func TestSharedWireConformance(t *testing.T) {
	raw, err := os.ReadFile("../../../../docs/protocol/cooperating-sessions-selection-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Name     string `json:"name"`
			Raw      string `json:"raw"`
			Accepted bool   `json:"accepted"`
		} `json:"wire_cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Cases) == 0 {
		t.Fatal("empty wire corpus")
	}
	for _, tc := range corpus.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			_, err := DecodeSelection([]byte(tc.Raw))
			if (err == nil) != tc.Accepted {
				t.Fatalf("accepted=%v want=%v error=%v", err == nil, tc.Accepted, err)
			}
		})
	}
}
