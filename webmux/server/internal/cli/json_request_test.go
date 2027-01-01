package cli_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/cli"
)

// Ordinary JSON operations intentionally share transport behavior, but each
// operation keeps its own accepted statuses and response-body requirement.
func TestJSONOperationsPreserveStatusAndResponseContracts(t *testing.T) {
	operations := []struct {
		name         string
		method, path string
		call         func(*cli.Client) error
	}{
		{"list", "GET", "/api/sessions", func(c *cli.Client) error { _, err := c.ListSessions(context.Background()); return err }},
		{"inspect", "GET", "/api/sessions/s1", func(c *cli.Client) error { _, err := c.GetSession(context.Background(), "s1"); return err }},
		{"send", "POST", "/api/session-coordination/messages", func(c *cli.Client) error {
			_, err := c.SendMessage(context.Background(), "s1", "message", "stable-request", "hello")
			return err
		}},
	}
	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			for _, tc := range []struct {
				name                string
				status              int
				body, code, message string
			}{
				{"unauthorized", 401, `{"error":"token expired"}`, cli.CodeAuth, "server returned 401: token expired"},
				{"forbidden", 403, `{"error":"not yours"}`, cli.CodeAuth, "server returned 403: not yours"},
				{"missing", 404, `{"error":"gone"}`, cli.CodeNotFound, "server returned 404: gone"},
				{"created-is-not-ok", 201, `{}`, cli.CodeError, "server returned 201: Created"},
				{"no-content-is-not-ok", 204, "", cli.CodeError, "server returned 204: No Content"},
				{"empty-json", 200, "", cli.CodeError, "invalid server response: EOF"},
				{"malformed-json", 200, `{`, cli.CodeError, "invalid server response: unexpected EOF"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.Header.Get("Authorization") != "Bearer selected-token" {
							t.Error("request lost its explicit bearer token")
						}
						if r.URL.Path == "/api/session-coordination" {
							io.WriteString(w, `{"members":[{"ref":{"session_id":"s1"},"present":true}]}`)
							return
						}
						if r.Method != operation.method || r.URL.Path != operation.path {
							t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
						}
						if r.Method == "POST" && r.Header.Get("Content-Type") != "application/json" {
							t.Error("message request lost JSON content type")
						}
						w.WriteHeader(tc.status)
						io.WriteString(w, tc.body)
					}))
					defer srv.Close()
					client, err := cli.NewClient(srv.URL, "selected-token")
					if err != nil {
						t.Fatal(err)
					}
					err = operation.call(client)
					var apiError *cli.Error
					if !errors.As(err, &apiError) || apiError.Code != tc.code || apiError.Message != tc.message {
						t.Fatalf("got %#v, want %s: %s", err, tc.code, tc.message)
					}
				})
			}
		})
	}
}

func TestJSONOperationsPreserveCancellationAndResponseBounds(t *testing.T) {
	for _, send := range []bool{false, true} {
		name := "list"
		if send {
			name = "send"
		}
		t.Run(name, func(t *testing.T) {
			for _, cancelRequest := range []bool{false, true} {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				responseAllowed := make(chan struct{})
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/api/session-coordination" {
						io.WriteString(w, `{"members":[{"ref":{"session_id":"s1"},"present":true}]}`)
						return
					}
					if cancelRequest {
						cancel()
						// Keep the request pending until the client observes cancellation.
						<-responseAllowed
						return
					}
					// A JSON token exceeding the response bound must stay invalid.
					io.WriteString(w, `"`+strings.Repeat("x", 8<<20)+`"`)
				}))
				t.Cleanup(func() {
					close(responseAllowed)
					srv.Close()
				})
				client, err := cli.NewClient(srv.URL, "token")
				if err != nil {
					t.Fatal(err)
				}
				if send {
					_, err = client.SendMessage(ctx, "s1", "message", "stable", "hello")
				} else {
					_, err = client.ListSessions(ctx)
				}
				if cancelRequest {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("cancellation: %v", err)
					}
				} else if err == nil || !strings.HasPrefix(err.Error(), "invalid server response:") {
					t.Fatalf("oversized response: %v", err)
				}
			}
		})
	}
}
