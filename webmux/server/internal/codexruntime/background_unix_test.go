//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func backgroundRow(id string) map[string]any {
	return map[string]any{"processId": id, "itemId": "private-item", "command": "PRIVATE_SECRET=canary command", "cwd": "/PRIVATE_DIRECTORY", "osPid": 123, "cpuPercent": 12.5, "rssKb": uint64(2048)}
}

func TestManagedBackgroundInventoryPreservesPrivacyAndBlocksCapacityRelease(t *testing.T) {
	for _, owner := range []bool{false, true} {
		c, s, _ := taskCatalogFixture(t, owner)
		s.background = map[string]any{"data": []any{backgroundRow("one"), backgroundRow("two")}}
		s.goal["status"] = "complete"
		s.status = "idle"
		s.turn["status"] = "completed"
		task := readFixtureTask(t, c)
		b := task.Background
		if b.Status != "available" || b.Count != 2 || b.CPUPercent == nil || *b.CPUPercent != 25 || b.RSSBytes == nil || *b.RSSBytes != 4194304 || !task.CompletedGoal() || task.CompletedManagedWork() {
			t.Fatal("managed work mistaken for stopped capacity", b)
		}
		raw, _ := json.Marshal(task)
		for _, secret := range []string{"PRIVATE_SECRET", "PRIVATE_DIRECTORY", "private-item", "osPid", "processId", "command"} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("native command data escaped aggregate projection", secret)
			}
		}
		s.background = map[string]any{"data": []any{}}
		task = readFixtureTask(t, c)
		if !task.CompletedManagedWork() {
			t.Fatal("positive completed goal and empty managed inventory not recognized")
		}
	}
}

func TestManagedBackgroundInventoryUnknownNeverLooksEmpty(t *testing.T) {
	for _, kind := range []string{"missing", "null", "wrong-case", "duplicate-process", "bad-cpu", "rss-overflow", "cursor-loop", "too-many", "native-unavailable"} {
		t.Run(kind, func(t *testing.T) {
			c, s, _ := taskCatalogFixture(t, false)
			row := backgroundRow("one")
			switch kind {
			case "missing":
				s.background = map[string]any{}
			case "null":
				s.background = map[string]any{"data": nil}
			case "wrong-case":
				s.background = map[string]any{"Data": []any{}}
			case "duplicate-process":
				s.background = map[string]any{"data": []any{row, row}}
			case "bad-cpu":
				row["cpuPercent"] = -1
				s.background = map[string]any{"data": []any{row}}
			case "rss-overflow":
				row["rssKb"] = uint64(1) << 63
				s.background = map[string]any{"data": []any{row}}
			case "cursor-loop":
				s.background = map[string]any{"data": []any{}, "nextCursor": "same"}
			case "too-many":
				s.background = map[string]any{"data": make([]any, 33)}
			case "native-unavailable":
				s.backgroundError = true
			}
			task := readFixtureTask(t, c)
			if task.Background.Empty() || task.CompletedManagedWork() || task.Background.Status == "available" {
				t.Fatal("unknown background inventory became empty", task.Background)
			}
			again := readFixtureTask(t, c)
			if !again.CanSteer() || again.Revision != task.Revision || again.NativeInstance != task.NativeInstance {
				t.Fatal("optional background failure invalidated native custody")
			}
		})
	}
}

func TestManagedBackgroundInventoryPaginationAndMissingMetrics(t *testing.T) {
	c, s, _ := taskCatalogFixture(t, true)
	row := backgroundRow("two")
	delete(row, "cpuPercent")
	delete(row, "rssKb")
	s.backgroundPages = map[string]any{"": map[string]any{"data": []any{backgroundRow("one")}, "nextCursor": "second"}, "second": map[string]any{"data": []any{row}}}
	task := readFixtureTask(t, c)
	if task.Background.Status != "available" || task.Background.Count != 2 || task.Background.CPUPercent != nil || task.Background.RSSBytes != nil {
		t.Fatal("unknown resource metrics became zero", task.Background)
	}
	for _, owner := range []bool{false, true} {
		catalog, _, peer := taskCatalogFixture(t, owner)
		for _, method := range []string{"thread/backgroundTerminals/list", "thread/backgroundTerminals/clean", "thread/backgroundTerminals/terminate"} {
			var result any
			if catalog.client.call(context.Background(), 18, method, map[string]any{"threadId": "thread-1"}, &result) == nil {
				t.Fatal("background operation bypassed live authorization", method)
			}
		}
		for _, method := range []string{"thread/backgroundTerminals/clean", "thread/backgroundTerminals/terminate"} {
			var result any
			if catalog.client.call(context.Background(), 18, method, map[string]any{"threadId": "thread-1"}, &result, allow) == nil {
				t.Fatal("read authorization permitted a background mutation", method)
			}
		}
		for _, method := range peer.methods() {
			if strings.HasPrefix(method, "thread/backgroundTerminals/") {
				t.Fatal("unauthorized native operation was sent", method)
			}
		}
	}
}

func TestManagedBackgroundCompletionRequiresFreshObservation(t *testing.T) {
	now := time.Now().UTC()
	base := TaskSnapshot{Kind: "goal", Goal: &TaskGoal{Status: "complete"}, Turn: &TaskTurn{Status: "completed"}, NativeStatus: "idle", ObservedAt: now, Background: TaskBackground{Status: "available", ObservedAt: now}}
	if !base.CompletedManagedWork() {
		t.Fatal("positive managed-work completion refused")
	}
	for _, when := range []time.Time{{}, now.Add(-6 * time.Second), now.Add(time.Second)} {
		sample := base
		sample.Background.ObservedAt = when
		if sample.CompletedManagedWork() {
			t.Fatal("unobserved, stale or future inventory released capacity")
		}
	}
}

func TestManagedBackgroundInventoryStopsAtPageBudget(t *testing.T) {
	c, s, peer := taskCatalogFixture(t, true)
	s.backgroundPages = map[string]any{}
	for i, cursor := range []string{"", "one", "two", "three"} {
		next := []string{"one", "two", "three", "four"}[i]
		s.backgroundPages[cursor] = map[string]any{"data": []any{}, "nextCursor": next}
	}
	task := readFixtureTask(t, c)
	if task.Background.Status != "partial" || task.Background.Empty() {
		t.Fatal("page budget exhaustion became complete", task.Background)
	}
	count := 0
	for _, method := range peer.methods() {
		if method == "thread/backgroundTerminals/list" {
			count++
		}
	}
	if count != 4 {
		t.Fatal("background inventory exceeded page budget", count)
	}
}
