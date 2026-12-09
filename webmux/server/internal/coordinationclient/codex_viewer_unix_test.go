//go:build darwin || linux

package coordinationclient

import (
	"fmt"
	"testing"
)

func TestCodexViewerRejectsReorderedAndUnrelatedThreadResponses(t *testing.T) {
	const first = "11111111-1111-4111-8111-111111111111"
	const second = "22222222-2222-4222-8222-222222222222"
	var observed CodexViewerSelection
	tracker := codexViewerTracker{
		directory: "/project", publish: func(s CodexViewerSelection) { observed = s },
	}
	response := func(request int, id, cwd string) {
		tracker.response([]byte(fmt.Sprintf(`{"id":%d,"result":{"thread":{"id":%q,"cwd":%q,"path":"/private/journal.jsonl"}}}`, request, id, cwd)))
	}
	tracker.request([]byte(`{"id":1,"method":"thread/start","params":{}}`))
	tracker.request([]byte(fmt.Sprintf(`{"id":2,"method":"thread/resume","params":{"threadId":%q}}`, second)))
	response(1, first, "/project")
	if observed.ThreadID != "" {
		t.Fatal("the earlier start response published a stale thread")
	}
	response(2, second, "/project")
	if observed.ThreadID != second || observed.Path != "/private/journal.jsonl" {
		t.Fatalf("the exact resume response was lost: %+v", observed)
	}
	tracker.request([]byte(`{"id":7,"method":"thread/start","params":{"ephemeral":true}}`))
	tracker.response([]byte(fmt.Sprintf(`{"id":7,"result":{"thread":{"id":%q,"cwd":"/project","ephemeral":true}}}`, first)))
	if observed.ThreadID != second {
		t.Fatalf("an auxiliary ephemeral thread displaced the persisted conversation: %+v", observed)
	}
	tracker.request([]byte(fmt.Sprintf(`{"id":8,"method":"thread/unsubscribe","params":{"threadId":%q}}`, first)))
	if observed.ThreadID != second {
		t.Fatal("unsubscribing another thread invalidated the selected conversation")
	}
	tracker.disconnect()
	if !observed.Disconnected || observed.ThreadID != second {
		t.Fatal("disconnect discarded the settled journal association")
	}
	tracker.request([]byte(fmt.Sprintf(`{"id":3,"method":"thread/fork","params":{"threadId":%q}}`, second)))
	tracker.disconnect()
	if !observed.Disconnected || observed.ThreadID != "" {
		t.Fatal("disconnect restored an association during a pending switch")
	}
	response(3, first, "/other-project")
	if observed.ThreadID != "" {
		t.Fatal("a fork in another project inherited viewer authority")
	}
	tracker.request([]byte(`{"id":4,"method":"thread/start","params":{}}`))
	response(4, first, "/project")
	tracker.request([]byte(fmt.Sprintf(`{"id":5,"method":"thread/unsubscribe","params":{"threadId":%q}}`, first)))
	response(6, first, "/project")
	if observed.ThreadID != "" {
		t.Fatal("an unassociated response restored a detached conversation")
	}
}
