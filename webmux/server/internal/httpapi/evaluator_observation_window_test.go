package httpapi

import "testing"

func TestObservationWindowsCoverLargeSourcesAndAdvanceUnavailableCandidates(t *testing.T) {
	position := map[string]uint64{}
	// More candidates than fit in any single review, with independent budgets.
	for source, count := range map[string]int{"terminals": 34, "codex": 13, "claude": 9, "pi": 11, "opencode": 11} {
		seen := map[int]bool{}
		for query := 0; query < count; query++ {
			for checked := 0; checked < 3; checked++ {
				index := observationIndex(position, source, count)
				// An unavailable candidate consumes its read position too. A later window
				// must progress even when each query stops early on a slow source.
				seen[index] = true
				if index%4 == 0 {
					break
				}
			}
		}
		if len(seen) != count {
			t.Fatal("bounded source starved later candidates", source, len(seen), count)
		}
	}
	if len(position) != 5 {
		t.Fatal("sources shared a cursor", position)
	}
}
