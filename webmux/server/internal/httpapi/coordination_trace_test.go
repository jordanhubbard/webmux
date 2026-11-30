package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

func TestCoordinationTraceCorrelatesPhasesWithoutGrantingAuthority(t *testing.T) {
	for _, trace := range []string{"0123456789abcdef0123456789abcdef", "", "wmc1.private-capability", strings.Repeat("a", 33), strings.Repeat("A", 32), "private\npath"} {
		t.Run(trace, func(t *testing.T) {
			var logs bytes.Buffer
			s := &Server{logger: slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
			r := httptest.NewRequest(http.MethodGet, "/view", nil)
			r.Header.Set(coordinationclient.RequestTraceHeader, trace)
			w := httptest.NewRecorder()
			s.CoordinationAgentHandler().ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Fatal("diagnostic nonce changed capability admission", w.Code)
			}
			wantTrace := ""
			if coordinationclient.ValidRequestTrace(trace) {
				wantTrace = trace
			}
			lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
			if len(lines) != 2 {
				t.Fatal("missing entry/return diagnostics", logs.String())
			}
			for i, line := range lines {
				var entry map[string]any
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatal(err)
				}
				if entry["trace"] != wantTrace || entry["phase"] != []string{"entered", "returned"}[i] || entry["request"] == nil {
					t.Fatal("phase lost its bounded request correlation", line)
				}
			}
			if strings.Contains(logs.String(), "wmc1.") || strings.Contains(logs.String(), "private") {
				t.Fatal("untrusted diagnostic input reached server logs")
			}
		})
	}
}
