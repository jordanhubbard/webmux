package httpapi

import (
	"testing"
	"time"
)

func TestCommonCatalogBudgetOnlyMatchesTypedReadCollections(t *testing.T) {
	for _, c := range []struct {
		method, path string
		catalog      bool
	}{
		{"GET", "/session-access/v1/runtimes/codex/sessions", true},
		{"GET", "/session-access/v1/runtimes/mac/sessions", true},
		{"GET", "/session-access/v1/runtimes/webmux/connections", true},
		{"POST", "/session-access/v1/runtimes/codex/sessions", false},
		{"GET", "/session-access/v1/runtimes/codex/sessions/id", false},
		{"GET", "/session-access/v1/runtimes/codex/sessions/id/messages", false},
		{"GET", "/session-access/v1/runtimes/mac/operations/request", false},
		{"GET", "/other/sessions", false},
		{"GET", "/session-access/v1/runtimes/../sessions", false},
		{"GET", "/session-access/v1/runtimes//sessions", false},
	} {
		expected := 10 * time.Second
		if c.catalog {
			expected = 25 * time.Second
		}
		if got := commonRequestTimeout(c.method, c.path); got != expected {
			t.Errorf("%s %s: %s, want %s", c.method, c.path, got, expected)
		}
	}
}
