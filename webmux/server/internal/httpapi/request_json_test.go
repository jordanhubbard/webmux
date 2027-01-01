package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

// These endpoint policies intentionally differ. Shared parsing must not turn
// existing custom 400 responses into generic errors or 413 responses.
func TestRequestJSONEndpointErrorContracts(t *testing.T) {
	_, _, agent, _, access := coordinationAPI(t)
	savedSSH := `{"catalog_revision":"` + strings.Repeat("a", 64) + `","host_id":"host","cols":80,"rows":24}`
	endpoints := []struct {
		name                                        string
		limit                                       int
		value, largeField, message, trailingMessage string
		firstLimitStatus, trailingLimitStatus       int
		unknownStatus                               int
		decode                                      func(http.ResponseWriter, *http.Request)
	}{
		{"permissive", 1024, `{"content":"ok"}`, "content", "Invalid JSON request body", "Invalid JSON request body", 413, 413, 200,
			func(w http.ResponseWriter, r *http.Request) {
				var out struct {
					Content string `json:"content"`
				}
				decodeJSONLimit(w, r, &out, 1024)
			}},
		{"migration-policy", 160 << 10, `{"revision":"test"}`, "revision", "Invalid JSON request body", "Invalid JSON request body", 413, 400, 400,
			func(w http.ResponseWriter, r *http.Request) { (&Server{}).putHandoffPolicy(w, r, "owner") }},
		{"guidance", 4*evaluator.MaxGuidanceBytes + 1024, `{"content":"ok"}`, "content", "Expected guidance content and optional current revision", "Expected guidance content and optional current revision", 400, 400, 400,
			func(w http.ResponseWriter, r *http.Request) { (&Server{}).putEvaluatorGuidance(w, r, "owner") }},
		{"credential", 8192, `{"value":"ok"}`, "value", "Invalid credential request", "Invalid credential request", 400, 400, 400,
			func(w http.ResponseWriter, r *http.Request) {
				var out struct {
					Value string `json:"value"`
				}
				credentialDecode(w, r, &out)
			}},
		{"saved-ssh", 4096, savedSSH, "catalog_revision", "Choose a saved SSH connection with a fresh catalog revision", "Choose a saved SSH connection with a fresh catalog revision", 400, 400, 400,
			func(w http.ResponseWriter, r *http.Request) { decodeSavedSSH(w, r) }},
		{"worker-report", 16 << 10, `{"request_id":"contract-test","action":"work","text":"ok"}`, "request_id", "Invalid JSON request body", "Expected one local work report", 413, 400, 400,
			func(w http.ResponseWriter, r *http.Request) {
				r.Header.Set("Authorization", "Bearer "+access[0].Capability)
				agent.ServeHTTP(w, r)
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
				{"unknown-field", strings.TrimSuffix(endpoint.value, "}") + `,"unknown":true}`, endpoint.message, endpoint.unknownStatus},
				{"second-value", endpoint.value + ` {}`, endpoint.trailingMessage, 400},
				{"malformed-trailing", endpoint.value + ` {`, endpoint.trailingMessage, 400},
				{"oversized-first", `{"` + endpoint.largeField + `":"` + strings.Repeat("x", endpoint.limit+1) + `"}`, endpoint.message, endpoint.firstLimitStatus},
				{"oversized-trailing", endpoint.value + strings.Repeat(" ", endpoint.limit-len(endpoint.value)+1), endpoint.trailingMessage, endpoint.trailingLimitStatus},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r := httptest.NewRequest("POST", "/report", strings.NewReader(tc.body))
					w := httptest.NewRecorder()
					endpoint.decode(w, r)
					message := tc.message
					if tc.status == 413 {
						message = "Request body too large"
					}
					expected := ""
					if tc.status != 200 {
						body, _ := json.Marshal(map[string]string{"error": message})
						expected = string(body) + "\n"
					}
					if w.Code != tc.status || w.Body.String() != expected {
						t.Fatalf("got %d %q, want %d %q", w.Code, w.Body.String(), tc.status, expected)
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
		{name: "exact size limit", body: "{}" + strings.Repeat(" ", 1022), strict: true},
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
