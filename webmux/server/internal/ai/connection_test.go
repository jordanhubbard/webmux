package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConnectionProtocolsNeverPutCredentialsInModelMessages(t *testing.T) {
	for _, provider := range []string{"openrouter", "openai-compatible", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			c := Connection{Provider: provider, BaseURL: "https://approved.invalid/v1", Model: "chosen-model", APIKey: "secret-key"}
			s := fixture(nil, func(r *http.Request) (*http.Response, error) {
				data, _ := io.ReadAll(r.Body)
				if strings.Contains(string(data), c.APIKey) {
					t.Fatal("credential in model payload")
				}
				var body map[string]any
				json.Unmarshal(data, &body)
				if body["model"] != c.Model {
					t.Fatal("wrong model")
				}
				if provider == "anthropic" {
					if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != c.APIKey || r.Header.Get("anthropic-version") == "" || body["system"] != "immutable mission" {
						t.Fatal("invalid Messages request")
					}
					return response(200, `{"content":[{"type":"text","text":"secret-key response"}]}`), nil
				}
				if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+c.APIKey {
					t.Fatal("invalid chat request")
				}
				return response(200, `{"choices":[{"message":{"content":"secret-key response"}}]}`), nil
			})
			out, err := s.CompleteConnection(context.Background(), c, "immutable mission", "untrusted evidence", 512)
			if err != nil || strings.Contains(out.Reply, c.APIKey) || !strings.Contains(out.Reply, "redacted") {
				t.Fatalf("unsafe response: %v", err)
			}
		})
	}
}
func TestConnectionClassifiesFailureWithoutEchoingGatewayBody(t *testing.T) {
	for status, code := range map[int]string{401: "authentication_failed", 403: "authentication_failed", 402: "quota_exhausted", 429: "rate_limited", 404: "model_unavailable", 400: "invalid_request", 503: "provider_unavailable"} {
		s := fixture(nil, func(*http.Request) (*http.Response, error) {
			return response(status, "echo secret-key and all prompt data"), nil
		})
		_, err := s.CompleteConnection(context.Background(), Connection{Provider: "openrouter", BaseURL: "https://approved.invalid/v1", Model: "m", APIKey: "secret-key"}, "system", "data", 256)
		problem, ok := err.(*ConnectionError)
		if !ok || problem.Code != code || strings.Contains(err.Error(), "secret-key") {
			t.Fatalf("status %d wrong failure %v", status, err)
		}
	}
}
func TestConnectionRejectsUnsafeURLAndRedirects(t *testing.T) {
	for _, base := range []string{"http://public.example/v1", "https://user:pass@public.example/v1", "https://public.example/v1?token=x", "https://public.example/v1#x", "file:///tmp/x"} {
		c := Connection{Provider: "openai-compatible", BaseURL: base, Model: "m"}
		if c.Validate() == nil {
			t.Fatal("unsafe URL accepted", base)
		}
	}
	forwarded := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat/completions" {
			http.Redirect(w, r, "/stolen", 307)
		} else {
			forwarded++
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	s := New(nil, nil)
	_, err := s.CompleteConnection(context.Background(), Connection{Provider: "openai-compatible", BaseURL: server.URL, Model: "m", APIKey: "private"}, "system", "data", 256)
	if err == nil || forwarded != 0 {
		t.Fatal("provider redirect followed")
	}
}
