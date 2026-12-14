package httpapi

import (
	"context"
	"fmt"
	"github.com/jordanhubbard/webmux/server/internal/coordinationmcp"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

// Real terminal restoration executes the same child-mode entry point as the
// standalone server, before Go's test flag parser handles the parent process.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "coordinate" && os.Args[2] == "mcp" && os.Getenv(workerbinding.ManagedCoordinationEnv) == "1" {
		if err := coordinationmcp.Run(context.Background()); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	if len(os.Args) == 3 && os.Args[1] == workersupervisor.Helper {
		if workersupervisor.Run(context.Background(), os.Args[2:]) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	// Native coding-CLI opt-in fixtures use the normal terminal launcher. Delegate its
	// child entry points to the separately built real server, since a Go test
	// executable does not implement the server's command-line modes.
	helperVariable := ""
	switch {
	case os.Getenv("WEBMUX_TEST_NATIVE_OPENCODE") == "1" && os.Getenv("WEBMUX_OPENCODE_PLATFORM_LAUNCHER") == "1":
		helperVariable = "WEBMUX_OPENCODE_HELPER_BINARY"
	case os.Getenv("WEBMUX_TEST_NATIVE_PI") == "1" && os.Getenv("WEBMUX_PI_PLATFORM_LAUNCHER") == "1":
		helperVariable = "WEBMUX_PI_HELPER_BINARY"
		if os.Getenv("WEBMUX_TEST_NATIVE_OPENCODE") == "1" {
			helperVariable = "WEBMUX_OPENCODE_HELPER_BINARY"
		}
	case os.Getenv("WEBMUX_NATIVE_PAIR_ROLE") != "" && os.Getenv("WEBMUX_NATIVE_PAIR_ENROLLMENT_ONLY") != "1":
		helperVariable = "WEBMUX_NATIVE_PAIR_HELPER"
	}
	if helperVariable != "" && len(os.Args) > 1 {
		switch os.Args[1] {
		case "--session-shell", "--session-attach", "--browser-shell", "--recovery-rpc":
			helper := os.Getenv(helperVariable)
			if !filepath.IsAbs(helper) {
				os.Exit(2)
			}
			cmd := exec.Command(helper, os.Args[1:]...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	if os.Getenv("WEBMUX_TEST_SSH_COORDINATION") == "1" && len(os.Args) == 3 && os.Args[1] == "--browser-connect" {
		if err := terminal.ConnectBrowser(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if handled, err := federationRendererHelper(); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
