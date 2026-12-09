package clauderuntime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Invoked only by scripts/qualify-claude-peer.py, which owns the disposable
// daemon, provider, isolated native home and release handshake. Never accepts an
// enrolled production directory from the normal unit/race test environment.
func TestNativePeerIsolatedExecutable(t *testing.T) {
	if os.Getenv("WEBMUX_CLAUDE_FIXTURE") != "owner-fixture" {
		t.Skip("requires explicit disposable native qualification")
	}
	root, config, id := os.Getenv("WEBMUX_CLAUDE_FIXTURE_ROOT"), os.Getenv("WEBMUX_CLAUDE_CONFIG_DIR"), os.Getenv("WEBMUX_CLAUDE_SESSION_ID")
	if !filepath.IsAbs(root) || filepath.Dir(config) != root || filepath.Base(root) == "" {
		t.Fatal("invalid isolated fixture layout")
	}
	marker := os.Getenv("WEBMUX_CLAUDE_MARKER")
	if len(marker) < 16 {
		t.Fatal("missing fixture correlation")
	}
	catalog, err := New(Enrollment{Owner: "fixture-owner", UID: uint32(os.Geteuid()), ConfigDir: config, SessionIDs: []string{id}, AllowMessages: true})
	if err != nil {
		t.Fatal("isolated enrollment", err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 12*time.Second)
	defer stop()
	allow := func() error { return nil }
	snapshot, err := catalog.Read(ctx, "fixture-owner", id, allow)
	if err != nil {
		t.Fatal("native registry", err)
	}
	text := marker + ": preserve the original disposable task scope and required validation."
	advice, err := catalog.SendAdvice(ctx, "fixture-owner", snapshot, "qualification-"+id, text, allow)
	if err != nil || advice.Outcome != "uncertain" {
		t.Fatal("native session-bound advice", advice.Outcome, snapshot.Status, err)
	}
	raw, _ := json.Marshal(advice)
	if err = os.WriteFile(filepath.Join(root, "go-send-ready.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	var receipt Evidence
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		receipt, err = catalog.Receipt(ctx, "fixture-owner", snapshot, advice, text, allow)
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if receipt.Outcome == "delivered" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if receipt.Outcome != "delivered" || receipt.NativeUserID == "" {
		t.Fatal("native transcript receipt absent", receipt)
	}
	// A later reader can retain the original sender identity: it need not replay
	// input or pretend the reviewer restarted the original coding worker.
	again, err := catalog.Receipt(ctx, "fixture-owner", snapshot, advice, text, allow)
	if err != nil || again.NativeUserID != receipt.NativeUserID {
		t.Fatal("native readback changed", again, err)
	}
	t.Logf("actual native peer advice and independent user-message receipt: version=%s, outcome=%s, native message=%s", snapshot.Version, receipt.Outcome, receipt.NativeUserID)
}
