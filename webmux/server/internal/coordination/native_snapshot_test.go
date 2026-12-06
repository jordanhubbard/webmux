package coordination

import (
	"strings"
	"testing"
	"time"
)

func TestNativeProjectSummaryHasBoundedScopeAndUnknownCoverage(t *testing.T) {
	now := time.Now()
	original := NativeProjectContext{Coverage: "enrolled-retained-tasks", Incomplete: true, ObservedAt: now, Tasks: []NativeProjectTask{{ID: strings.Repeat("a", 64), Runtime: "claude", ScopeKind: "conversation_advice", NativeState: "busy"}}}
	if !original.Valid() || !original.Fresh(now) {
		t.Fatal(original)
	}
	for _, kind := range []string{"claimed-completeness", "exact-turn-claude", "unknown-runtime", "duplicate", "oversized", "stale", "future"} {
		t.Run(kind, func(t *testing.T) {
			value := original
			value.Tasks = append([]NativeProjectTask(nil), original.Tasks...)
			switch kind {
			case "claimed-completeness":
				value.Incomplete = false
			case "exact-turn-claude":
				value.Tasks[0].ScopeKind = "native_task"
			case "unknown-runtime":
				value.Tasks[0].Runtime = "unqualified"
			case "duplicate":
				value.Tasks = append(value.Tasks, value.Tasks[0])
			case "oversized":
				value.Tasks = make([]NativeProjectTask, 17)
			case "stale":
				value.ObservedAt = now.Add(-31 * time.Second)
			case "future":
				value.ObservedAt = now.Add(2 * time.Second)
			}
			if kind == "stale" || kind == "future" {
				if value.Fresh(now) {
					t.Fatal("stale/future context became current")
				}
			} else if value.Valid() {
				t.Fatal("invalid native context accepted")
			}
		})
	}
}
