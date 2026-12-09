//go:build linux || darwin

package recovery

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) < 2 {
		os.Exit(m.Run())
	}

	switch os.Args[1] {
	case "--recovery-opencode-backend":
		if err := RunOpenCodeBackend(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	case "--test-opencode-owner":
		binary, err := os.Executable()
		if err != nil {
			panic(err)
		}
		owner, done, err := launchOpenCodeBackend(binary, "", os.Environ(), os.Stdout)
		if err != nil {
			panic(err)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = owner.Close()
		<-done
		os.Exit(0)
	case "serve":
		if os.Getenv("WEBMUX_TEST_OPENCODE_BACKEND") == "1" {
			binary, err := os.Executable()
			if err != nil {
				panic(err)
			}
			child := exec.Command(binary, "--test-opencode-descendant")
			child.Stdout, child.Stderr = os.Stdout, os.Stderr
			if err := child.Run(); err != nil {
				os.Exit(1)
			}
			os.Exit(0)
		}
	case "--test-opencode-descendant":
		// Keep the backend's stdout open even after its original child exits.
		// The guardian must end this remaining member of the private group.
		signal.Ignore(os.Interrupt)
		fmt.Println("owned descendant ready")
		for {
			time.Sleep(time.Hour)
		}
	}

	os.Exit(m.Run())
}

func TestOpenCodeBackendEndsWithOwnedWrapper(t *testing.T) {
	for _, abrupt := range []bool{false, true} {
		label := "pipe closed"
		if abrupt {
			label = "wrapper killed"
		}
		t.Run(label, func(t *testing.T) {
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(binary, "--test-opencode-owner")
			cmd.Env = append(os.Environ(), "WEBMUX_TEST_OPENCODE_BACKEND=1")
			cmd.Stderr = os.Stderr
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = input.Close()
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}()

			ready := make(chan string, 1)
			ended := make(chan error, 1)
			go func() {
				reader := bufio.NewReader(output)
				line, _ := reader.ReadString('\n')
				ready <- line
				_, err := io.Copy(io.Discard, reader)
				ended <- err
			}()
			select {
			case line := <-ready:
				if strings.TrimSpace(line) != "owned descendant ready" {
					t.Fatalf("OpenCode descendant did not start: %q", line)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("OpenCode fixture did not start")
			}

			if abrupt {
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			} else if err := input.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-ended:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the backend group still holds the output pipe after wrapper termination")
			}
			if err := cmd.Wait(); (err != nil) != abrupt {
				t.Fatalf("wrapper exit: %v", err)
			}
		})
	}
}
