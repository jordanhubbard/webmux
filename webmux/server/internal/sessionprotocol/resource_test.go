package sessionprotocol

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func resourceFixture() ResourceSelection {
	return ResourceSelection{Contract: ResourceContract, AuthorityID: "authority", AuthorityEpoch: "epoch", HostID: "host", RuntimeID: "runtime",
		RuntimeIncarnation: "boot", Owner: Principal{"authority", "owner"}, ResourceKind: "connection", ResourceID: "saved-host",
		ResourceIncarnation: "config-generation", Revision: "revision", ExpiresAtMS: 2000}
}
func TestResourceSelectionBindsEveryNativeIdentityAndExpiry(t *testing.T) {
	base := resourceFixture()
	if MatchResourceSelection(base, base, 1000) != nil {
		t.Fatal("valid resource refused")
	}
	for _, change := range []func(*ResourceSelection){
		func(s *ResourceSelection) { s.AuthorityID = "other"; s.Owner.AuthorityID = "other" },
		func(s *ResourceSelection) { s.AuthorityEpoch = "other" }, func(s *ResourceSelection) { s.HostID = "other" },
		func(s *ResourceSelection) { s.RuntimeID = "other" }, func(s *ResourceSelection) { s.RuntimeIncarnation = "other" },
		func(s *ResourceSelection) { s.Owner.SubjectID = "other" }, func(s *ResourceSelection) { s.ResourceKind = "credential" },
		func(s *ResourceSelection) { s.ResourceID = "other" }, func(s *ResourceSelection) { s.ResourceIncarnation = "other" },
		func(s *ResourceSelection) { s.Revision = "other" },
	} {
		changed := base
		change(&changed)
		if MatchResourceSelection(base, changed, 1000) != ErrSelectionChanged {
			t.Fatal("changed resource was accepted", changed)
		}
	}
	renewed := base
	renewed.ExpiresAtMS = 3000
	if MatchResourceSelection(base, renewed, 1000) != nil {
		t.Fatal("renewed expiry changed identity")
	}
	if MatchResourceSelection(base, base, 2000) != ErrSelectionExpired {
		t.Fatal("expired resource accepted")
	}
	if MatchResourceSelection(base, base, -1) != ErrInvalidSelection {
		t.Fatal("invalid clock accepted")
	}
}
func TestResourceSelectionRejectsAmbiguousOrForeignWireIdentity(t *testing.T) {
	base := resourceFixture()
	raw, _ := json.Marshal(base)
	text := string(raw)
	if parsed, err := DecodeResourceSelection(raw); err != nil || parsed != base {
		t.Fatal(err)
	}
	var nested struct {
		Selection ResourceSelection `json:"selection"`
	}
	if json.Unmarshal([]byte("{\"selection\":"+text+"}"), &nested) != nil || nested.Selection != base {
		t.Fatal("nested resource decoding failed")
	}
	for _, bad := range []string{
		strings.Replace(text, "\"resource_id\":\"saved-host\"", "\"resource_id\":\"wrong\",\"resource_id\":\"saved-host\"", 1),
		strings.Replace(text, "\"resource_id\":\"saved-host\"", "\"resource_\\u0069d\":\"wrong\",\"resource_id\":\"saved-host\"", 1),
		strings.Replace(text, "\"subject_id\":\"owner\"", "\"subject_id\":\"wrong\",\"subject_id\":\"owner\"", 1),
		strings.Replace(text, "\"owner\":{\"authority_id\":\"authority\"", "\"owner\":{\"authority_id\":\"foreign\"", 1),
		strings.Replace(text, "\"resource_id\":\"saved-host\"", "\"resource_id\":\"saved-host\\n\"", 1),
		strings.Replace(text, "\"resource_kind\":\"connection\"", "\"resource_kind\":\"connection/escape\"", 1),
		strings.Replace(text, "\"expires_at_ms\":2000", "\"expires_at_ms\":2e3", 1),
		strings.Replace(text, "\"expires_at_ms\":2000", "\"expires_at_ms\":2000.0", 1),
		strings.Replace(text, "\"expires_at_ms\":2000", "\"expires_at_ms\":9007199254740992", 1),
		strings.Replace(text, "\"resource_id\"", "\"RESOURCE_ID\"", 1),
		strings.Replace(text, "\"resource_id\":\"saved-host\"", "\"session_id\":\"saved-host\",\"resource_id\":\"saved-host\"", 1),
		strings.TrimSuffix(text, "}") + ",\"extra\":true}",
		text + "{}", strings.Repeat(" ", MaxSelectionBytes) + text,
	} {
		if _, err := DecodeResourceSelection([]byte(bad)); err != ErrInvalidSelection {
			t.Fatal("ambiguous resource accepted", err)
		}
	}
	invalid := append([]byte{}, raw...)
	invalid[10] = 0xff
	if _, err := DecodeResourceSelection(invalid); err != ErrInvalidSelection {
		t.Fatal("invalid UTF-8 accepted")
	}
}
func TestResourceSelectionOpaqueBoundsAndRequiredFields(t *testing.T) {
	raw, _ := json.Marshal(resourceFixture())
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	for _, key := range []string{"contract", "authority_id", "authority_epoch", "host_id", "runtime_id", "runtime_incarnation", "owner",
		"resource_kind", "resource_id", "resource_incarnation", "revision", "expires_at_ms"} {
		clone := map[string]any{}
		for k, v := range fields {
			clone[k] = v
		}
		delete(clone, key)
		body, _ := json.Marshal(clone)
		if _, err := DecodeResourceSelection(body); err != ErrInvalidSelection {
			t.Fatal("missing field accepted", key)
		}
	}
	for _, id := range []string{"", "x/y", "a b", "x\n", strings.Repeat("x", 193)} {
		value := resourceFixture()
		value.ResourceID = id
		if value.Validate() != ErrInvalidSelection {
			t.Fatal("invalid opaque resource accepted")
		}
	}
	value := resourceFixture()
	value.ResourceID = strings.Repeat("x", 192)
	if value.Validate() != nil {
		t.Fatal("exact identity bound refused")
	}
}

func TestResourceSelectionSharedCorpus(t *testing.T) {
	raw, err := os.ReadFile("../../../../docs/protocol/cooperating-resource-selection-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Base  map[string]json.RawMessage `json:"base"`
		Now   int64                      `json:"now_ms"`
		Cases []struct {
			Name              string `json:"name"`
			Selected, Current map[string]json.RawMessage
			Expected          *string
		} `json:"cases"`
		Wire []struct {
			Name, Raw string
			Valid     bool
		} `json:"wire_cases"`
	}
	if json.Unmarshal(raw, &corpus) != nil {
		t.Fatal("invalid resource corpus")
	}
	apply := func(patch map[string]json.RawMessage) (ResourceSelection, error) {
		fields := map[string]json.RawMessage{}
		for k, v := range corpus.Base {
			fields[k] = v
		}
		for k, v := range patch {
			fields[k] = v
		}
		data, _ := json.Marshal(fields)
		return DecodeResourceSelection(data)
	}
	for _, test := range corpus.Cases {
		t.Run(test.Name, func(t *testing.T) {
			selected, e1 := apply(test.Selected)
			current, e2 := apply(test.Current)
			err := ErrInvalidSelection
			if e1 == nil && e2 == nil {
				err = MatchResourceSelection(selected, current, corpus.Now)
			}
			if test.Expected == nil {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || err.Error() != *test.Expected {
				t.Fatal("resource corpus mismatch", err, *test.Expected)
			}
		})
	}
	for _, test := range corpus.Wire {
		t.Run("wire-"+test.Name, func(t *testing.T) {
			_, err := DecodeResourceSelection([]byte(test.Raw))
			if (err == nil) != test.Valid {
				t.Fatal("resource wire corpus mismatch", err)
			}
		})
	}
}
func TestResourceSelectionSchemaKeepsTheExactWireFieldSet(t *testing.T) {
	raw, err := os.ReadFile("../../../../docs/protocol/cooperating-resource-selection-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Required   []string
		Properties map[string]json.RawMessage
	}
	if json.Unmarshal(raw, &schema) != nil || len(schema.Required) != 12 || len(schema.Properties) != 12 {
		t.Fatal("resource schema shape drift")
	}
	body, _ := json.Marshal(resourceFixture())
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(body, &fields)
	for _, key := range schema.Required {
		if fields[key] == nil || schema.Properties[key] == nil {
			t.Fatal("resource schema field drift", key)
		}
	}
}
