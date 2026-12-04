package session

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

// Signed lifecycle fixtures need the same executable identity shape as real
// observations. The file supplies metadata only; it is never run as a provider.
func boundTaskConfiguration(t *testing.T) *recovery.NativeConfiguration {
	t.Helper()
	data := []byte("owned lifecycle identity fixture")
	path := filepath.Join(t.TempDir(), "native-entrypoint")
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	return &recovery.NativeConfiguration{Version: 2, Roots: map[string]string{},
		Executable: &recovery.NativeExecutable{Path: path, SHA256: hex.EncodeToString(digest[:])}}
}

func TestLegacyTaskSnapshotRemainsManualAtStartup(t *testing.T) {
	for _, version := range []int{-1, 0, 1} {
		t.Run(map[int]string{-1: "missing", 0: "v0", 1: "v1"}[version], func(t *testing.T) {
			b, store, _ := fixture(t)
			enableLogging(t, store)
			p := &controlProcess{fakeProcess: fake(), revision: 7, mode: "waiting", nativeEvidence: "process-state", task: syntheticUnfinishedTask(t)}
			if version >= 0 {
				p.configuration = &recovery.NativeConfiguration{Version: version, Roots: map[string]string{}}
			}
			b.launch = func(request terminal.LaunchRequest, _ string) (process, error) {
				p.key = request.RecoveryKey
				return p, nil
			}
			b.mu.Lock()
			b.uncleanExit = true
			b.mu.Unlock()
			s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
			if err != nil {
				t.Fatal(err)
			}
			b.mu.Lock()
			e := b.entries[s.ID]
			r := e.run
			b.mu.Unlock()
			b.syncRecovery(e, r)
			b.syncRecovery(e, r)
			p.mu.Lock()
			actions := p.actions
			p.mu.Unlock()
			view, err := b.Recovery("owner", s.ID)
			if err != nil || actions != 0 || !view.Waiting || !view.CanResumeCLI || view.State.Task.Status != "in-progress" {
				t.Fatal("legacy automatic recovery ran or erased manual recovery", err, actions)
			}
		})
	}
}
