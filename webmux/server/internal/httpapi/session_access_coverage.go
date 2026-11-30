package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Coverage is a negotiated read representation, never a permission or target.
const catalogCoverageHeader = "X-Cooperating-Catalog-Coverage"

type catalogCoverageContextKey struct{}
type catalogCoverage struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

func (c catalogCoverage) valid() bool {
	return c.State == "complete" && c.Reason == "" || c.State == "partial" && c.Reason == "identity_unavailable"
}
func (c *catalogCoverage) UnmarshalJSON(raw []byte) error {
	fail := errors.New("catalog_coverage_unavailable")
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return fail
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		token, err = d.Token()
		key, ok := token.(string)
		if err != nil || !ok || (key != "state" && key != "reason") || fields[key] != nil {
			return fail
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return fail
		}
		fields[key] = v
	}
	token, err = d.Token()
	if err != nil || token != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return fail
	}
	var state, reason string
	if fields["state"] == nil || json.Unmarshal(fields["state"], &state) != nil {
		return fail
	}
	if fields["reason"] != nil && (bytes.Equal(bytes.TrimSpace(fields["reason"]), []byte("null")) || json.Unmarshal(fields["reason"], &reason) != nil) {
		return fail
	}
	value := catalogCoverage{state, reason}
	if !value.valid() {
		return fail
	}
	*c = value
	return nil
}
func acceptsCatalogCoverage(r *http.Request) bool {
	values := r.Header.Values(catalogCoverageHeader)
	return len(values) == 1 && values[0] == "v1"
}
func withCatalogCoverage(r *http.Request) *http.Request {
	if !acceptsCatalogCoverage(r) {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), catalogCoverageContextKey{}, true))
}
func catalogCoverageAllowed(r *http.Request, value *catalogCoverage) bool {
	return value == nil || value.valid() && (value.State != "partial" || acceptsCatalogCoverage(r))
}
