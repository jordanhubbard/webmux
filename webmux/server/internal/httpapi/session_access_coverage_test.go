package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestCatalogCoverageRepresentationAndOptIn(t *testing.T) {
	for _, raw := range []string{
		`{"state":"partial"}`, `{"state":"complete","reason":"identity_unavailable"}`,
		`{"state":"partial","reason":"private-id"}`, `{"state":"partial","reason":null}`,
		`{"state":"complete","state":"partial","reason":"identity_unavailable"}`,
		`{"state":"complete","unknown":"private-data"}`, `{}`, `[]`,
	} {
		var value catalogCoverage
		if json.Unmarshal([]byte(raw), &value) == nil {
			t.Fatal("invalid coverage accepted", raw)
		}
	}
	for _, raw := range []string{`{"state":"complete"}`, `{"state":"partial","reason":"identity_unavailable"}`} {
		var value catalogCoverage
		if json.Unmarshal([]byte(raw), &value) != nil || !value.valid() {
			t.Fatal("valid coverage refused")
		}
	}
	request := httptest.NewRequest("GET", "/session-access/v1/runtimes/native/sessions", nil)
	partial := &catalogCoverage{State: "partial", Reason: "identity_unavailable"}
	if catalogCoverageAllowed(request, partial) {
		t.Fatal("legacy client allowed an incomplete catalog")
	}
	request.Header.Set(catalogCoverageHeader, "v1")
	if !catalogCoverageAllowed(request, partial) || withCatalogCoverage(request).Context().Value(catalogCoverageContextKey{}) != true {
		t.Fatal("explicit coverage opt-in not retained")
	}
	request.Header.Add(catalogCoverageHeader, "v1")
	if acceptsCatalogCoverage(request) {
		t.Fatal("ambiguous coverage negotiation accepted")
	}
}
