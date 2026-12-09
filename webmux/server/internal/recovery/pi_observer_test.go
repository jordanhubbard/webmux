package recovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPiObserverRespectsNativeOptOuts(t *testing.T) {
	for _, args := range [][]string{{"--no-extensions"}, {"-ne"}, {"--no-session"}, {"--print"}, {"-p"}, {"--mode=rpc"}, {"--mode", "json"}, {"--export", "session"}} {
		if piObserverEligible("0.84.2", args) {
			t.Fatalf("overrode native opt-out: %q", args)
		}
	}
	if piObserverEligible("0.84.3", nil) || !piObserverEligible("0.84.2", []string{"--model", "owner-model", "--session", "owner-path"}) {
		t.Fatal("incorrect version or owner-selector qualification")
	}
}

func TestPiObservedJournalMustMatchNativeIdentityAndProject(t *testing.T) {
	root := t.TempDir()
	status := PiStatus{Session: "a2530ae1-5803-4d2b-83f3-bdbfa19e022b", Generation: "b2530ae1-5803-4d2b-83f3-bdbfa19e022b", Directory: root, File: filepath.Join(root, "session.jsonl"), Phase: "idle"}
	write := func(id, cwd string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"type": "session", "version": 3, "id": id, "cwd": cwd})
		if err := os.WriteFile(status.File, append(raw, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(status.Session, root)
	if got := piObservedStateFile(status, root); got != status.File {
		t.Fatalf("valid journal rejected: %q", got)
	}
	write(status.Generation, root)
	if piObservedStateFile(status, root) != "" {
		t.Fatal("accepted another session's journal")
	}
	write(status.Session, t.TempDir())
	if piObservedStateFile(status, root) != "" {
		t.Fatal("accepted another project's journal")
	}
	status.Phase = "active"
	if status.valid() {
		t.Fatal("active state without native run accepted")
	}
}
