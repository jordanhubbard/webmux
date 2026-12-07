package coordinationclient

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

func TestNativeCandidateIsOnlyAScopedHintAndContextWinsOverCommandEnvironment(t *testing.T) {
	first, second := "01a24ecc-be05-74c1-b931-c1acf3f3de6e", "01a24ecc-bfed-7e83-9709-64cb8b1e2c87"
	expected := ""
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(NativeCandidateHeader) != expected || r.Header.Get("Authorization") != "Bearer wmc1.hint.fixture" {
			t.Error("native hint or capability changed")
		}
		w.Write([]byte(`{}`))
	}))
	defer endpoint.Close()
	access := Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.hint.fixture"}
	t.Setenv(workerbinding.FileEnv, "/private/fixture/credential.json")
	t.Setenv("CODEX_THREAD_ID", second)
	var out bytes.Buffer
	expected = first
	if err := Request(WithNativeCandidate(context.Background(), first), access, "POST", "/availability", bytes.NewBufferString(`{"available":true}`), &out); err != nil {
		t.Fatal(err)
	}
	expected = second
	if err := Request(context.Background(), access, "POST", "/availability", bytes.NewBufferString(`{"available":true}`), &out); err != nil {
		t.Fatal(err)
	}
	t.Setenv(workerbinding.FileEnv, "")
	expected = ""
	if err := Request(WithNativeCandidate(context.Background(), "invalid"), access, "POST", "/availability", bytes.NewBufferString(`{"available":true}`), &out); err != nil {
		t.Fatal(err)
	}
}
