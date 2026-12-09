//go:build unix

package httpapi

import (
	"encoding/json"
	"testing"
)

func TestNativeBackgroundSamplingDoesNotCreateReviewSpendLoop(t *testing.T) {
	first := json.RawMessage(`{"observed_at":"2026-12-07T23:00:00Z","status":"complete","managed_background_terminals":{"status":"available","count":0,"cpu_percent":0,"rss_bytes":0,"observed_at":"2026-12-07T23:00:00Z"}}`)
	later := json.RawMessage(`{"observed_at":"2026-12-07T23:05:00Z","status":"complete","managed_background_terminals":{"status":"available","count":0,"cpu_percent":0,"rss_bytes":0,"observed_at":"2026-12-07T23:05:00Z"}}`)
	encode := func(raw json.RawMessage) string {
		t.Helper()
		data, e := json.Marshal(evaluatorNativeTaskMetadata(raw))
		if e != nil {
			t.Fatal(e)
		}
		return string(data)
	}
	if encode(first) != encode(later) {
		t.Fatal("unchanged native task acquires new review evidence from sampling time")
	}
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"status":"complete","managed_background_terminals":{"status":"available","count":1,"cpu_percent":0,"rss_bytes":0}}`),
		json.RawMessage(`{"status":"complete","managed_background_terminals":{"status":"unavailable","count":0,"cpu_percent":null,"rss_bytes":null}}`),
	} {
		if encode(first) == encode(raw) {
			t.Fatal("real managed work or unknown inventory was erased from review evidence")
		}
	}
	var original map[string]any
	if json.Unmarshal(first, &original) != nil || original["observed_at"] == nil {
		t.Fatal("source API freshness was changed")
	}
}
