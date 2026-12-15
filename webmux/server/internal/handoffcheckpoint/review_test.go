//go:build unix

package handoffcheckpoint

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReviewRolloutReturnsOnlyBoundedConversationText(t *testing.T) {
	home := t.TempDir()
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	thread := "b58f0264-96ba-4ed1-80de-9fa10c797059"
	created, _ := time.Parse(time.RFC3339, "2026-12-14T17:00:00Z")
	name := filepath.Join(home, "sessions", "2026", "12", "14", "rollout-2026-12-14T17-00-00-"+thread+".jsonl")
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	contents := strings.Join([]string{
		`{"type":"session_meta","payload":{"id":"` + thread + `","cwd":"/original","timestamp":"2026-12-14T17:00:00Z"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"injected context"}]}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"Please review this change."}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","output":"secret tool response"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Review finished."}]}}`,
		"",
	}, "\n")
	if err := os.WriteFile(name, []byte(contents), 0664); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	excerpt, err := ReviewRollout(ctx, home, thread, "/original", created.Unix())
	if err != nil || excerpt != "You\nPlease review this change.\n\nCodex\nReview finished." {
		t.Fatalf("unexpected excerpt %q: %v", excerpt, err)
	}
	if _, err = ReviewRollout(ctx, home, thread, "/another", created.Unix()); err == nil {
		t.Fatal("accepted a different workspace")
	}
	if _, err = ReviewRollout(ctx, home, thread, "/original", created.Unix()+1); err == nil {
		t.Fatal("accepted a different conversation creation time")
	}
	if err := os.WriteFile(name, []byte(strings.TrimSuffix(contents, "\n")), 0664); err != nil {
		t.Fatal(err)
	}
	if _, err = ReviewRollout(ctx, home, thread, "/original", created.Unix()); err == nil {
		t.Fatal("accepted an incomplete journal")
	}
}
