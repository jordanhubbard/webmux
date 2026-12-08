package clauderuntime

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// Explicit owner-authorized readback of an existing uncertain dispatch. This
// test never calls SendAdvice, opens a peer message connection or edits a native
// journal. Normal test runs cannot select a production enrollment implicitly.
func TestEnrolledAdviceReadbackOnly(t *testing.T) {
	if os.Getenv("WEBMUX_CLAUDE_READBACK") != "explicit-owner-readback" {
		t.Skip("requires explicit read-only owner authorization")
	}
	path := os.Getenv("WEBMUX_CLAUDE_READBACK_REQUEST")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16<<10 {
		t.Fatal("private readback request required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Enrollment Enrollment
		ID         string
		Instance   string
		Advice     Advice
		Text       string
	}
	if json.Unmarshal(raw, &request) != nil || request.Enrollment.UID != uint32(os.Geteuid()) || len(request.Instance) != 64 {
		t.Fatal("invalid readback request")
	}
	catalog, err := New(request.Enrollment)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	allow := func() error { return ctx.Err() }
	snapshot, err := catalog.Read(ctx, request.Enrollment.Owner, request.ID, allow)
	if err != nil || snapshot.Instance != request.Instance {
		t.Fatal("original native incarnation unavailable", err)
	}
	cursor := ""
	pages := 0
	var proof Evidence
	for pages < 128 {
		var next *string
		proof, next, err = catalog.ReceiptPage(ctx, request.Enrollment.Owner, snapshot, request.Advice, request.Text, cursor, allow)
		pages++
		if err != nil {
			t.Fatal(err)
		}
		if next == nil {
			break
		}
		cursor = *next
	}
	if proof.Outcome != "delivered" || proof.NativeUserID == "" {
		t.Fatal("delivery remains unknown", proof, pages)
	}
	out, _ := json.MarshalIndent(map[string]any{"evidence": proof, "pages": pages, "native_version": snapshot.Version, "native_instance": snapshot.Instance, "read_only": true, "no_input_replayed": true}, "", "  ")
	if err := os.WriteFile(path+".proof.json", append(out, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("read-only native delivery proof: %s", out)
}
