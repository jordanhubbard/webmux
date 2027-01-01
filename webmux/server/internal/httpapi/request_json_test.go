package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

// These endpoint policies intentionally differ. Shared parsing must not turn
// existing custom 400 responses into generic errors or 413 responses.
func TestRequestJSONEndpointErrorContracts(t *testing.T) {
	endpoints := []struct {
		name                                         string
		limit                                        int
		prefix, largeField, message, trailingMessage string
		oversizedStatus                              int
		decode                                       func(http.ResponseWriter, *http.Request)
	}{
		{"permissive", 1024, `{}`, "content", "Invalid JSON request body", "Invalid JSON request body", 413,
			func(w http.ResponseWriter, r *http.Request) {
				var out map[string]any
				decodeJSONLimit(w, r, &out, 1024)
			}},
		{"migration-policy", 160 << 10, `{}`, "revision", "Invalid JSON request body", "Invalid JSON request body", 413,
			func(w http.ResponseWriter, r *http.Request) { (&Server{}).putHandoffPolicy(w, r, "owner") }},
		{"guidance", 4*evaluator.MaxGuidanceBytes + 1024, `{"content":"ok"}`, "content", "Expected guidance content and optional current revision", "Expected guidance content and optional current revision", 400,
			func(w http.ResponseWriter, r *http.Request) { (&Server{}).putEvaluatorGuidance(w, r, "owner") }},
		{"credential", 8192, `{}`, "value", "Invalid credential request", "Invalid credential request", 400,
			func(w http.ResponseWriter, r *http.Request) {
				var out struct {
					Value string `json:"value"`
				}
				credentialDecode(w, r, &out)
			}},
		{"saved-ssh", 4096, `{}`, "catalog_revision", "Choose a saved SSH connection with a fresh catalog revision", "Choose a saved SSH connection with a fresh catalog revision", 400,
			func(w http.ResponseWriter, r *http.Request) { decodeSavedSSH(w, r) }},
		{"worker-report", 16 << 10, `{}`, "request_id", "Invalid JSON request body", "Expected one local work report", 413,
			func(w http.ResponseWriter, r *http.Request) {
				r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
				var out plane.WorkerReport
				decodeWorkerReport(w, r, &out)
			}},
	}
	for _, endpoint := range endpoints {
		t.Run(endpoint.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, body, message string
				status              int
			}{
				{"empty", "", endpoint.message, 400},
				{"malformed-first", `{`, endpoint.message, 400},
				{"second-value", endpoint.prefix + ` {}`, endpoint.trailingMessage, 400},
				{"malformed-trailing", endpoint.prefix + ` {`, endpoint.trailingMessage, 400},
				{"oversized-first", `{"` + endpoint.largeField + `":"` + strings.Repeat("x", endpoint.limit+1) + `"}`, endpoint.message, endpoint.oversizedStatus},
				{"oversized-trailing", endpoint.prefix + strings.Repeat(" ", endpoint.limit+1), endpoint.trailingMessage, func() int {
					if endpoint.name == "permissive" {
						return 413
					}
					return 400
				}()},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
					w := httptest.NewRecorder()
					endpoint.decode(w, r)
					message := tc.message
					if tc.status == 413 {
						message = "Request body too large"
					}
					expected, _ := json.Marshal(map[string]string{"error": message})
					if w.Code != tc.status || w.Body.String() != string(expected)+"\n" {
						t.Fatalf("got %d %s, want %d %s", w.Code, w.Body.String(), tc.status, expected)
					}
				})
			}
		})
	}
}

func TestReadRequestJSONKeepsSchemaAndDecodeStage(t *testing.T) {
	for _, tc := range []struct {
		name, body                            string
		strict, wantError, trailing, tooLarge bool
	}{
		{name: "trailing whitespace", body: "{\"value\":\"ok\"} \n\t", strict: true},
		{name: "null remains accepted", body: "null", strict: true},
		{name: "legacy unknown fields", body: `{"unknown":true}`},
		{name: "strict unknown fields", body: `{"unknown":true}`, strict: true, wantError: true},
		{name: "first value too large", body: `{"value":"` + strings.Repeat("x", 1025) + `"}`, strict: true, wantError: true, tooLarge: true},
		{name: "trailing data too large", body: "{}" + strings.Repeat(" ", 1025), strict: true, wantError: true, trailing: true, tooLarge: true},
		{name: "second value", body: "{}{}", strict: true, wantError: true, trailing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
			var out struct {
				Value string `json:"value"`
			}
			err := readRequestJSON(w, r, &out, 1024, tc.strict)
			if (err != nil) != tc.wantError {
				t.Fatalf("error=%v, wantError=%v", err, tc.wantError)
			}
			if err != nil {
				var maxBytes *http.MaxBytesError
				if err.trailing != tc.trailing || errors.As(err, &maxBytes) != tc.tooLarge {
					t.Fatalf("decode stage or wrapped size error changed: %#v", err)
				}
			}
			if w.Body.Len() != 0 {
				t.Fatal("parsing helper wrote an HTTP response")
			}
		})
	}
}
