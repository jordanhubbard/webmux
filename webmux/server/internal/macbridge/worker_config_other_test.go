//go:build !linux && !darwin

package macbridge

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerCustodyRefusesUnsupportedPlatform(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.json")
	if err := os.WriteFile(path, []byte(`{"token":"must-not-be-read"}`), 0600); err != nil {
		t.Fatal(err)
	}
	status := WorkerConnection(context.Background(), path, "test", nil)
	if status.Discovered || status.Enabled || status.Connection != "unsupported_platform" {
		t.Fatalf("%+v", status)
	}
}
