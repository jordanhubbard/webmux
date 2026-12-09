//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

func TestWorkerBindingNativeRPCRefusesGeneralToolsAndCallerMetadata(t *testing.T) {
	base := map[string]any{"threadId": "01a24ecc-be05-74c1-b931-c1acf3f3de6e", "server": "webmux_012345abcdef", "tool": workerbinding.Tool, "arguments": map[string]any{"nonce": strings.Repeat("a", 32)}}
	if !validWorkerBindingParams(base) {
		t.Fatal("valid fixed signing tool refused")
	}
	for _, reason := range []string{"tool", "metadata", "extra-argument", "nonce", "server", "thread"} {
		p := map[string]any{}
		for k, v := range base {
			p[k] = v
		}
		switch reason {
		case "tool":
			p["tool"] = "exec_command"
		case "metadata":
			p["_meta"] = map[string]any{"threadId": "foreign"}
		case "extra-argument":
			p["arguments"] = map[string]any{"nonce": strings.Repeat("a", 32), "threadId": "foreign"}
		case "nonce":
			p["arguments"] = map[string]any{"nonce": "bad"}
		case "server":
			p["server"] = "arbitrary"
		case "thread":
			p["threadId"] = "bad"
		}
		if validWorkerBindingParams(p) {
			t.Fatal("arbitrary native MCP call permitted", reason)
		}
	}
}
func TestWorkerBindingOwnerTransportVerifiesSignatureAndFreshGrant(t *testing.T) {
	invocation, nonce := strings.Repeat("a", 32), strings.Repeat("b", 32)
	path, pub, cleanup, err := workerbinding.New(invocation)
	if err != nil {
		t.Skip("binding credentials unqualified on this platform")
	}
	defer cleanup()
	thread := "01a24ecc-be05-74c1-b931-c1acf3f3de6e"
	proof, err := workerbinding.Sign(path, invocation, nonce, thread, workerbinding.CodexVersion)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	f := daemon(t, func(method string, params map[string]json.RawMessage) string {
		calls.Add(1)
		if method != "mcpServer/tool/call" {
			t.Error("unexpected native effect", method)
		}
		raw, _ := json.Marshal(map[string]any{"id": 18, "result": map[string]any{"structuredContent": proof}})
		return string(raw)
	})
	c := dialOwnerReview(t, f)
	defer c.Close()
	got, err := c.WorkerBinding(context.Background(), thread, "webmux_012345abcdef", pub, invocation, nonce, func() error { return nil })
	if err != nil || got != proof {
		t.Fatal(got, err)
	}
	if _, err = c.WorkerBinding(context.Background(), thread, "webmux_012345abcdef", pub, invocation, strings.Repeat("c", 32), func() error { return nil }); err == nil {
		t.Fatal("old challenge signed a fresh nonce")
	}
	if _, e := c.WorkerBinding(context.Background(), thread, "webmux_012345abcdef", pub, invocation, nonce, func() error { return ErrNotAuthorized }); e == nil {
		t.Fatal("revoked grant reached native signer")
	}
	metadata := dial(t, f)
	defer metadata.Close()
	if _, e := metadata.WorkerBinding(context.Background(), thread, "webmux_012345abcdef", pub, invocation, nonce, func() error { return nil }); e == nil {
		t.Fatal("metadata-only connection acquired owner binding access")
	}

	if calls.Load() != 2 {
		t.Fatal("unauthorized/metadata call reached native signer", calls.Load())
	}

}
