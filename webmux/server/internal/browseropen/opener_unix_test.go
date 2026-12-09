//go:build !windows

package browseropen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedBackendBrowserRefusalNeverUsesAmbientPane(t *testing.T) {
	root := t.TempDir()
	witness := filepath.Join(root, "tmux-used")
	t.Setenv("OWNER_OPEN_WITNESS", witness)
	t.Setenv("PATH", root)
	t.Setenv("TMUX", "first-source")
	t.Setenv("TMUX_PANE", "%123")
	t.Setenv("WEBMUX_BROWSER_UNBOUND", "1")
	t.Setenv("WEBMUX_BROWSER_CONTROL", "0")
	if err := os.WriteFile(filepath.Join(root, "tmux"), []byte("#!/bin/sh\nprintf called > \"$OWNER_OPEN_WITNESS\"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	privateURL := "https://login.example/authorize?state=private-authorization"
	err := Open([]string{privateURL})
	if err == nil || !strings.Contains(err.Error(), "no verified WebMux pane") || strings.Contains(err.Error(), privateURL) {
		t.Fatal("missing safe, private browser fallback", err)
	}
	if _, err := os.Stat(witness); !os.IsNotExist(err) {
		t.Fatal("shared backend used first pane's tmux", err)
	}
}

func TestOrdinaryTerminalControlZeroPreservesBrowserHandoff(t *testing.T) {
	root := t.TempDir()
	tty := filepath.Join(root, "bound-tty")
	if err := os.WriteFile(tty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("TMUX", "bound-source")
	t.Setenv("TMUX_PANE", "%123")
	t.Setenv("WEBMUX_BROWSER_CONTROL", "0")
	t.Setenv("WEBMUX_BROWSER_UNBOUND", "")
	t.Setenv("FIXTURE_BOUND_TTY", tty)
	if err := os.WriteFile(filepath.Join(root, "tmux"), []byte("#!/bin/sh\nif [ \"$1\" = display-message ]; then printf 'fixture-session\\n'; else printf '%s\\n' \"$FIXTURE_BOUND_TTY\"; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	url := "https://login.example/authorize?state=fixture"
	if err := Open([]string{url}); err != nil {
		t.Fatal("ordinary terminal browser request refused", err)
	}
	raw, err := os.ReadFile(tty)
	if err != nil || string(raw) != Packet(url) {
		t.Fatal("browser request did not reach the bound terminal", err)
	}
}

func TestNonURLRequestsUseOwnerPATHWithoutPaneBootstrap(t *testing.T) {
	root := t.TempDir()
	shim, native := filepath.Join(root, "shims"), filepath.Join(root, "native")
	for _, dir := range []string{shim, native} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A shim in the owner's PATH must not recurse into itself.
	if err = os.Symlink(self, filepath.Join(shim, "open")); err != nil {
		t.Fatal(err)
	}
	witness := filepath.Join(root, "opened")
	t.Setenv("OWNER_OPEN_WITNESS", witness)
	t.Setenv("WEBMUX_BROWSER_ORIGINAL_PATH", "")
	t.Setenv("WEBMUX_BROWSER_UNBOUND", "1")
	t.Setenv("PATH", shim+string(os.PathListSeparator)+native)
	if err = os.WriteFile(filepath.Join(native, "open"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$OWNER_OPEN_WITNESS\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"-a", "Owner App", "report with spaces; literal.txt"}
	if err = Handle("open", args); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(witness)
	if err != nil || string(raw) != strings.Join(args, "\n")+"\n" {
		t.Fatal("owner opener arguments changed", err)
	}
}
