package recovery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDarwinOpenCodeCatalogMount(t *testing.T) {
	if os.Getenv("WEBMUX_QUALIFY_OPENCODE") != "1" {
		t.Skip("requires a macOS session with disk image attachment")
	}
	const catalog = `{"fixture":{}}`
	path, closeMount, err := mountOpenCodeCatalog([]byte(catalog))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeMount)
	for range 2 {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != catalog {
			t.Fatalf("mounted catalog changed: %q, %v", data, err)
		}
	}
	if err := os.WriteFile(path, []byte(`{}`), 0600); err == nil {
		t.Fatal("mounted catalog accepts writes")
	}
	closeMount()
	dir := filepath.Dir(path)
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("catalog mount remained after its owner closed")
}
