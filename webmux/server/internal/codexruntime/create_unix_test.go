//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestIndependentCreatePreservesNativeDefaultsAndClassifiesResult(t *testing.T) {
	for _, kind := range []string{"metadata-only", "acknowledged", "revoked", "wrong-cwd", "private", "ephemeral", "missing-created", "lost", "native-denied", "post-ack-revoked", "reserved-root"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int64
			var revoked atomic.Bool
			source := producer(t, "omni-codex", []string{}, []string{})
			cwd := filepath.Dir(source.Path)
			if kind == "reserved-root" {
				source = producer(t, "private-owner", []string{}, []string{cwd})
			}
			f := daemon(t, func(method string, r map[string]json.RawMessage) string {
				if method != "thread/start" {
					t.Error("unexpected native operation")
					return ""
				}
				calls.Add(1)
				var params map[string]any
				json.Unmarshal(r["params"], &params)
				if len(params) != 1 || params["cwd"] != cwd {
					t.Error("native defaults changed")
				}
				if kind == "lost" {
					return "{"
				}
				if kind == "native-denied" {
					return `{"id":9,"error":{"code":-32000,"message":"native permission denied"}}`
				}
				thread := map[string]any{"id": "created-thread", "cwd": cwd, "createdAt": 42, "threadSource": nil, "ephemeral": false}
				switch kind {
				case "wrong-cwd":
					thread["cwd"] = "/another"
				case "private":
					thread["threadSource"] = "cooperating.private.v1:fixture"
				case "ephemeral":
					thread["ephemeral"] = true
				case "missing-created":
					delete(thread, "createdAt")
				}
				if kind == "post-ack-revoked" {
					revoked.Store(true)
				}
				raw, _ := json.Marshal(map[string]any{"id": 9, "result": map[string]any{"thread": thread}})
				return string(raw)
			})
			var c *AuthorizedCatalog
			if kind == "metadata-only" {
				c = enrolled(t, f, source)
			} else {
				c = enrolledOwnerTransport(t, f, source)
			}
			assert := allow
			if kind == "post-ack-revoked" {
				assert = func() error {
					if revoked.Load() {
						return ErrNotAuthorized
					}
					return nil
				}
			}
			if kind == "revoked" {
				assert = func() error { return ErrNotAuthorized }
			}
			thread, err := c.CreateIndependent(context.Background(), "owner", cwd, assert)
			if kind == "post-ack-revoked" {
				if thread.ID != "created-thread" || !errors.Is(err, ErrCreateAcknowledged) || calls.Load() != 1 {
					t.Fatal("ACK lost after authority cut", err)
				}
				return
			}
			if kind == "acknowledged" {
				if err != nil || thread.ID != "created-thread" || calls.Load() != 1 {
					t.Fatal("native create failed", err)
				}
			} else {
				if err == nil {
					t.Fatal("invalid create succeeded")
				}
				before := kind == "metadata-only" || kind == "revoked" || kind == "native-denied" || kind == "reserved-root"
				if errors.Is(err, ErrNotDispatched) != before {
					t.Fatal("wrong dispatch classification", err)
				}
				if kind == "revoked" && calls.Load() != 0 {
					t.Fatal("revoked create dispatched")
				}
			}
		})
	}
}
