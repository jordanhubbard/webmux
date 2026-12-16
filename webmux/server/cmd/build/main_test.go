package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/buildinfo"
)

func TestObserveSourcePreservesArchiveUnknownsAndGitDirtyState(t *testing.T) {
	root := t.TempDir()
	module := filepath.Join(root, "server")
	if err := os.Mkdir(module, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(module, "go.mod"), "module fixture\n")
	value, err := observeSource(module)
	if err != nil || value != (sourceObservation{}) {
		t.Fatal("module copy invented metadata", value, err)
	}
	write(filepath.Join(root, "package.json"), `{"version":"1.4.2"}`)
	value, err = observeSource(module)
	if err != nil || value != (sourceObservation{version: "1.4.2"}) {
		t.Fatal("archive invented Git facts", value, err)
	}
	git := func(arguments ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", root}, arguments...)...)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("fixture Git failed: %v: %s", err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "-b", "main")
	git("add", ".")
	git("-c", "user.name=Build fixture", "-c", "user.email=build@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath="+t.TempDir(), "commit", "-m", "Source fixture")
	// An inherited alternate Git directory must not override the source checkout.
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "unrelated"))
	value, err = observeSource(module)
	if err != nil || value.version != "1.4.2" || !buildinfo.ValidRevision(value.revision) || value.modified != "false" {
		t.Fatal("clean source observation failed", value, err)
	}
	write(filepath.Join(module, "untracked.go"), "package fixture\n")
	dirty, err := observeSource(module)
	if err != nil || dirty.revision != value.revision || dirty.modified != "true" {
		t.Fatal("untracked compiled input hidden", dirty, err)
	}
	write(filepath.Join(root, "package.json"), `{"version":"1.4.2 -X injected"}`)
	if _, err := observeSource(module); err == nil {
		t.Fatal("unsafe linker version accepted")
	}
}

func TestCanonicalBuilderLinksMetadataIntoRunningServer(t *testing.T) {
	module, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(module)
	expected, err := observeSource(module)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	// Build staging must ignore unrelated Git markers above its temporary copy,
	// while the running server still reports the original source metadata below.
	if err := os.Mkdir(filepath.Join(root, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, root)
	}
	defaults := filepath.Join(root, "defaults")
	if err := copyTree(filepath.Join(module, "..", "config.defaults"), defaults); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(defaults, "auth.yaml"), []byte("auth:\n  mode: none\n  users: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	web := filepath.Join(root, "web")
	if err := os.Mkdir(web, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<html>owned builder fixture</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(web, "wasm"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(web, "wasm", "ghostty-vt.wasm"), []byte("\x00asm\x01\x00\x00\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(root, "webmux")
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	if err := build(executable, web, defaults, runtime.GOOS, runtime.GOARCH); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "--home", filepath.Join(root, "home"), "--listen", "127.0.0.1:0")
	for _, variable := range os.Environ() {
		key, _, _ := strings.Cut(variable, "=")
		upper := strings.ToUpper(key)
		if !strings.HasPrefix(upper, "WEBMUX_") && upper != "HTTP_PORT" && upper != "HTTPS_PORT" && upper != "JWT_SECRET" {
			command.Env = append(command.Env, variable)
		}
	}
	command.Env = append(command.Env, "WEBMUX_COORDINATION_DISABLED=1")
	outputPath := filepath.Join(root, "server-stderr.log")
	output, err := os.Create(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	// A regular file keeps child reaping independent of how readiness is read.
	command.Stderr = output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	var waitErr error
	go func() { waitErr = command.Wait(); close(waited) }()
	t.Cleanup(func() {
		pid := command.Process.Pid
		reap := reapOwnedFixture(command.Process.Kill, waited, func() error { return waitErr },
			func() string { return nativeProcessState(pid) }, 5*time.Second, 10*time.Second)
		if failure := reap.failure(); failure != "" {
			t.Errorf("%s stderrTail=%q", failure, fileTail(outputPath, 2048))
		}
	})
	reader, err := os.Open(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	address := regexp.MustCompile(`url=(http://127\.0\.0\.1:[0-9]+)[[:space:]]`)
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	var origin string
	for origin == "" {
		select {
		case <-poll.C:
			log, err := io.ReadAll(io.NewSectionReader(reader, 0, 64<<10))
			if err != nil {
				t.Fatal(err)
			}
			if match := address.FindSubmatch(log); len(match) == 2 {
				origin = string(match[1])
			}
		case <-waited:
			t.Fatalf("owned fixture server exited before listening: %v", waitErr)
		case <-deadline.C:
			t.Fatal("owned fixture server did not listen")
		}
	}
	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Get(origin + "/api/server-info")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var value struct {
		Contract string
		Build    buildinfo.Info
	}
	if err := json.NewDecoder(response.Body).Decode(&value); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || value.Contract != "webmux-server-info/v1" || value.Build.Attested || value.Build.Provenance != "build-producer-self-report" || value.Build.Version == nil || *value.Build.Version != expected.version {
		t.Fatalf("producer metadata not linked: %#v", value)
	}
	if expected.revision == "" {
		if value.Build.Revision != nil || value.Build.Modified != nil {
			t.Fatal("archive build invented Git facts", value.Build)
		}
	} else if value.Build.Revision == nil || *value.Build.Revision != expected.revision || value.Build.Modified == nil || *value.Build.Modified != (expected.modified == "true") {
		t.Fatal("staged build lost original Git observations", value.Build)
	}
	wasmResp, err := client.Get(origin + "/wasm/ghostty-vt.wasm")
	if err != nil {
		t.Fatal(err)
	}
	defer wasmResp.Body.Close()
	if wasmResp.StatusCode != 200 || wasmResp.Header.Get("Content-Type") != "application/wasm" {
		t.Fatalf("embedded server failed to serve ghostty-vt.wasm: status=%d content-type=%q", wasmResp.StatusCode, wasmResp.Header.Get("Content-Type"))
	}
}

// fileTail returns at most limit trailing bytes of path for failure evidence.
func fileTail(path string, limit int64) string {
	file, err := os.Open(path)
	if err != nil {
		return "unreadable: " + err.Error()
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "unreadable: " + err.Error()
	}
	offset := max(info.Size()-limit, 0)
	data, err := io.ReadAll(io.NewSectionReader(file, offset, limit))
	if err != nil {
		return fmt.Sprintf("unreadable at %d: %v", offset, err)
	}
	return string(data)
}
