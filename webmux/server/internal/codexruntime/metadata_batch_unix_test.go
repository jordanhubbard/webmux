//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestNativeMetadataBatchBoundStillRejectsOversizedRowsWithoutReplay(t *testing.T) {
	for _, count := range []int{100, 101} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			rows := make([]map[string]any, count)
			for i := range rows {
				rows[i] = nativeThread(fmt.Sprintf("bounded-%d", i), "user", "/owned", false)
			}
			f := daemon(t, func(method string, request map[string]json.RawMessage) string {
				if method != "thread/list" {
					t.Error("unexpected method")
				}
				raw, _ := json.Marshal(map[string]any{"id": 2, "result": map[string]any{"data": rows, "nextCursor": nil}})
				return string(raw)
			})
			c := dial(t, f)
			page, err := c.List(context.Background(), "")
			if count == 100 {
				if err != nil || len(page.Data) != 100 {
					t.Fatalf("valid bounded batch unavailable: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("oversized native page accepted")
				}
				if _, e := c.List(context.Background(), ""); e == nil {
					t.Fatal("invalid reply left connection reusable")
				}
				calls := 0
				for _, method := range f.methods() {
					if method == "thread/list" {
						calls++
					}
				}
				if calls != 1 {
					t.Fatal("invalid native read was replayed")
				}
			}
		})
	}
}
