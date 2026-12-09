//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"github.com/gorilla/websocket"
	"os"
	"testing"
	"time"
)

func TestMetadataOnlyClientRejectsValidForeignApproval(t *testing.T) {
	f := daemon(t, func(string, map[string]json.RawMessage) string {
		return `{"id":2,"result":{"data":[],"nextCursor":null}}`
	})
	published := make(chan struct{})
	sent := false
	f.mu.Lock()
	f.afterReply = func(conn *websocket.Conn, method string) {
		if method != "thread/list" || sent {
			return
		}
		sent = true
		if err := conn.WriteJSON(map[string]any{"id": 77, "method": "item/permissions/requestApproval", "params": map[string]any{"threadId": "foreign-thread", "permissions": map[string]any{}}}); err != nil {
			t.Error(err)
		}
		close(published)
	}
	f.mu.Unlock()
	c := dial(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := c.List(ctx, ""); err != nil {
		t.Fatal("initial metadata read", err)
	}
	select {
	case <-published:
	case <-ctx.Done():
		t.Fatal("foreign request was not published")
	}
	if _, err := c.List(ctx, ""); err == nil {
		t.Fatal("metadata-only client accepted a valid foreign native approval request")
	}
	if c.current() == nil {
		t.Fatal("metadata-only native approval did not retire the connection")
	}
}

// Explicitly enable the native review transport at initialization. These
// preparation/response fixtures isolate that path from fresh queue auto-start,
// which the separate start controls enable and assert independently.
func dialOwnerReview(t *testing.T, f *fixture) *Client {
	t.Helper()
	c, err := DialForOwnerReviews(context.Background(), f.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func enrolledOwnerTransport(t *testing.T, f *fixture, sources ...ReservationSource) *AuthorizedCatalog {
	t.Helper()
	client := dialOwnerReview(t, f)
	client.ownerReviews = false
	catalog, err := NewAuthorizedCatalog(client, Enrollment{WebMuxOwner: "owner", NativeUID: uint32(os.Geteuid()), Reservations: sources})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
