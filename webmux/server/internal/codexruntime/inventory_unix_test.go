//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
)

func inventoryDaemon(t *testing.T, rows func(bool) []map[string]any) *fixture {
	t.Helper()
	return daemon(t, func(method string, request map[string]json.RawMessage) string {
		if method != "thread/list" {
			t.Error("unexpected inventory RPC")
			return ""
		}
		var params map[string]any
		json.Unmarshal(request["params"], &params)
		indexed := params["useStateDbOnly"] == true
		limit := float64(10)
		if indexed {
			limit = 100
		}
		if params["limit"] != limit || params["archived"] != false || params["sortKey"] != "created_at" {
			t.Error("inventory query not fixed and bounded")
		}
		for _, field := range []string{"modelProviders", "sourceKinds"} {
			value, ok := params[field].([]any)
			if !ok || len(value) != 0 {
				t.Error("native default filter could hide other sessions")
			}
		}
		raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(request["id"]), "result": map[string]any{"data": rows(indexed), "nextCursor": nil}})
		return string(raw)
	})
}
func TestInventoryUnionsBothNativeViewsAndHidesEitherPrivateProjection(t *testing.T) {
	f := inventoryDaemon(t, func(indexed bool) []map[string]any {
		rows := []map[string]any{nativeThread("shared", "user", "/owned", false)}
		if indexed {
			return append(rows, nativeThread("indexed-only", "user", "/owned", false), nativeThread("private-cross-view", "cooperating.private.v999:fixture", "/owned", false))
		}
		return append(rows, nativeThread("legacy-only", "user", "/owned", false), nativeThread("private-cross-view", "user", "/owned", false))
	})
	c := enrolled(t, f, producer(t, "omni-codex", []string{}, []string{}))
	snapshot, err := c.Inventory(context.Background(), "owner", allow)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, page := range snapshot.Pages {
		for _, row := range page {
			ids = append(ids, row.ID)
		}
	}
	if !reflect.DeepEqual(ids, []string{"shared", "legacy-only", "indexed-only"}) {
		t.Fatal("native union omitted or exposed membership", ids)
	}
	if snapshot.Membership == "" || snapshot.ReservationRevision == "" || snapshot.ObservedAtMS <= 0 {
		t.Fatal("inventory proof or observation missing")
	}
}
func TestInventoryRejectsMembershipChangesDuringValidation(t *testing.T) {
	var indexedCalls atomic.Int64
	f := inventoryDaemon(t, func(indexed bool) []map[string]any {
		rows := []map[string]any{nativeThread("original", "user", "/owned", false)}
		if indexed && indexedCalls.Add(1) > 1 {
			rows = append(rows, nativeThread("new-member", "user", "/owned", false))
		}
		return rows
	})
	c := enrolled(t, f, producer(t, "omni-codex", []string{}, []string{}))
	snapshot, err := c.Inventory(context.Background(), "owner", allow)
	if !errors.Is(err, ErrInventoryChanged) || len(snapshot.Pages) != 0 {
		t.Fatal("changed native snapshot returned partial membership", err)
	}
}
func TestInventoryResolvesConflictingViewsOnlyThroughExactNativeRead(t *testing.T) {
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		var params map[string]any
		json.Unmarshal(r["params"], &params)
		var result any
		if method == "thread/read" {
			if params["threadId"] != "same-id" || params["includeTurns"] != false {
				t.Error("conflict read not exact metadata")
			}
			result = map[string]any{"thread": nativeThread("same-id", "user", "/authoritative", false)}
		} else {
			cwd := "/ordinary"
			if params["useStateDbOnly"] == true {
				cwd = "/indexed"
			}
			result = map[string]any{"data": []any{nativeThread("same-id", "user", cwd, false)}, "nextCursor": nil}
		}
		raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(r["id"]), "result": result})
		return string(raw)
	})
	c := enrolled(t, f, producer(t, "omni-codex", []string{}, []string{}))
	snapshot, err := c.Inventory(context.Background(), "owner", allow)
	if err != nil || len(snapshot.Pages) != 1 || len(snapshot.Pages[0]) != 1 || snapshot.Pages[0][0].Cwd != "/authoritative" {
		t.Fatal("conflicting identity was guessed instead of read", err)
	}
}
func TestInventoryFailsClosedWhenIndexedViewUnavailable(t *testing.T) {
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		var params map[string]any
		json.Unmarshal(r["params"], &params)
		var value any = map[string]any{"data": []any{nativeThread("legacy", "user", "/owned", false)}, "nextCursor": nil}
		response := map[string]any{"id": json.RawMessage(r["id"]), "result": value}
		if params["useStateDbOnly"] == true {
			delete(response, "result")
			response["error"] = map[string]any{"code": -32601, "message": "unsupported fixture"}
		}
		raw, _ := json.Marshal(response)
		return string(raw)
	})
	c := enrolled(t, f, producer(t, "omni-codex", []string{}, []string{}))
	snapshot, err := c.Inventory(context.Background(), "owner", allow)
	if err == nil || len(snapshot.Pages) != 0 {
		t.Fatal("unavailable view silently narrowed native inventory")
	}
}
