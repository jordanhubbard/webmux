package sessionprotocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCreateOperationPinsRuntimeAndRejectsAmbiguousFields(t *testing.T) {
	op := CreateOperation{RequestID: "original-create", Target: RuntimeTarget{AuthorityID: "authority", HostID: "host", RuntimeID: "codex", RuntimeIncarnation: "generation", Owner: Principal{AuthorityID: "authority", SubjectID: "owner"}}}
	raw, _ := json.Marshal(op)
	got, err := DecodeCreateOperation(raw)
	if err != nil || got != op {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(string(raw), `"original-create"`, `"original-create","request_id":"other"`, 1), strings.Replace(string(raw), `"target":{`, `"target":{"cwd":"/untrusted",`, 1), strings.Replace(string(raw), `"subject_id":"owner"`, `"subject_id":"owner","subject_id":"other"`, 1), strings.Replace(string(raw), `"host_id":"host"`, `"host_id":null`, 1), strings.Replace(string(raw), `"authority_id":"authority"`, `"authority_id":"foreign"`, 1)} {
		if _, err := DecodeCreateOperation([]byte(bad)); err == nil {
			t.Fatal("ambiguous runtime creation accepted")
		}
	}
}
