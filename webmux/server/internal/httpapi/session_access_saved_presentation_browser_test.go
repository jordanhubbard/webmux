package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jordanhubbard/webmux/server/internal/auth"
)

type savedPresentationBrowserFixture struct {
	Owned      bool   `json:"owned_fixture"`
	Node       string `json:"node_binary"`
	NodeSHA    string `json:"node_sha256"`
	Browser    string `json:"browser_binary"`
	BrowserSHA string `json:"browser_sha256"`
}

func loadSavedPresentationBrowser(t *testing.T) savedPresentationBrowserFixture {
	t.Helper()
	file := os.Getenv("WEBMUX_SAVED_PRESENTATION_FIXTURE_FILE")
	if file == "" {
		t.Skip("requires explicitly pinned owned native SSH and sandboxed browser fixtures")
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 8192 {
		t.Fatal("saved-presentation fixture manifest unavailable")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal("saved-presentation fixture manifest unreadable")
	}
	var fixture savedPresentationBrowserFixture
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&fixture) != nil || decoder.Decode(new(any)) != io.EOF || !fixture.Owned {
		t.Fatal("invalid saved-presentation fixture manifest")
	}
	for _, selected := range []struct{ file, digest string }{{fixture.Node, fixture.NodeSHA}, {fixture.Browser, fixture.BrowserSHA}} {
		if !filepath.IsAbs(selected.file) || len(selected.digest) != 64 {
			t.Fatal("incomplete native tool identity")
		}
		f, err := os.Open(selected.file)
		if err != nil {
			t.Fatal("selected native tool unavailable")
		}
		stat, err := f.Stat()
		if err != nil || !stat.Mode().IsRegular() || stat.Size() > 512<<20 {
			f.Close()
			t.Fatal("invalid native tool image")
		}
		digest := sha256.New()
		_, err = io.Copy(digest, f)
		f.Close()
		if err != nil || hex.EncodeToString(digest.Sum(nil)) != selected.digest {
			t.Fatal("selected native tool changed")
		}
	}
	return fixture
}

// This combines production connection.open, authenticated SSH, persisted
// original readback, separate owner-granted presentation and real browser UI.
// The SSH peer is owned and discards input; the application and browser are real.
func TestSavedConnectionOriginalPresentedInExactNativeBrowser(t *testing.T) {
	browser := loadSavedPresentationBrowser(t)
	fixture := loadCommonOwnedSSHFixture(t)
	commonProductionSSHAuthentication(t, fixture, "reference", func(t *testing.T, s *Server, address, key, id string, peer *commonLoopbackSSH) {
		issuer, err := auth.New(s.store, "owned-disposable-http-qualification-secret")
		if err != nil {
			t.Fatal("owned browser authority unavailable")
		}
		jwt, err := issuer.Sign("owner")
		if err != nil {
			t.Fatal("owned browser authentication unavailable")
		}
		target, err := url.Parse(address)
		if err != nil {
			t.Fatal("owned browser origin unavailable")
		}
		target.Scheme = "ws"
		target.Path = "/api/term/" + id
		target.RawQuery = url.Values{"token": {jwt}}.Encode()
		// A bounded, benign owner-authorized positive control proves the SSH
		// input observer works before measuring the presentation-only effect.
		connection, _, err := websocket.DefaultDialer.Dial(target.String(), http.Header{"Origin": {address}})
		if err != nil {
			t.Fatal("owned input observation control unavailable")
		}
		deadline := time.Now().Add(5 * time.Second)
		_ = connection.SetReadDeadline(deadline)
		connection.SetReadLimit(1 << 20)
		connected := false
		for i := 0; i < 12; i++ {
			var event struct {
				Type  string `json:"type"`
				State string `json:"state"`
			}
			if connection.ReadJSON(&event) != nil {
				break
			}
			if event.Type == "error" {
				break
			}
			if event.Type == "status" {
				connected = event.State == "connected"
				break
			}
		}
		if !connected {
			connection.Close()
			t.Fatal("owned terminal did not report connected before input observation control")
		}
		const control = "OWNED_INPUT_OBSERVATION_CONTROL"
		want := peer.InputBytes.Load() + int64(len(control))
		if err = connection.WriteJSON(map[string]string{"type": "input", "data": control}); err != nil {
			connection.Close()
			t.Fatal("owned input observation control failed")
		}
		for peer.InputBytes.Load() < want && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		connection.Close()
		if peer.InputBytes.Load() < want {
			t.Fatal("complete SSH input observation positive control missing")
		}
		inputs, authenticated, shells := peer.InputBytes.Load(), peer.Authenticated.Load(), peer.Shells.Load()
		ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
		defer cancel()
		script := filepath.Clean(filepath.Join(fixture.Root, "..", "scripts", "qualify-saved-connection-presentation.mts"))
		command := exec.CommandContext(ctx, browser.Node, script)
		payload, _ := json.Marshal(map[string]string{"base": address, "ownerToken": jwt, "connectionToken": key, "session": id, "browser": browser.Browser})
		command.Stdin = bytes.NewReader(payload)
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "NODE_OPTIONS=") && !strings.HasPrefix(entry, "NODE_PATH=") {
				command.Env = append(command.Env, entry)
			}
		}
		output, err := command.Output()
		if err != nil {
			if failure, ok := err.(*exec.ExitError); ok {
				t.Logf("bounded browser stage: %.200s", failure.Stderr)
			}
			t.Fatal("native saved-connection presentation failed")
		}
		var result struct {
			BrowserVersion           string `json:"browserVersion"`
			NodeVersion              string `json:"nodeVersion"`
			Passed                   bool   `json:"passed"`
			ChosenTabs               int    `json:"chosenTabs"`
			OtherTabs                int    `json:"otherTabs"`
			OriginalConnection       bool   `json:"originalConnectionPreserved"`
			SameOriginalView         bool   `json:"sameOriginalView"`
			ViewPhase                string `json:"viewPhase"`
			SandboxArgumentsChecked  bool   `json:"sandboxArgumentsChecked"`
			ConnectionOnlyDenied     bool   `json:"connectionOnlyDenied"`
			ViewCannotOpenConnection bool   `json:"viewCannotOpenConnection"`
		}
		if len(output) > 8192 || json.Unmarshal(output, &result) != nil || !result.Passed || result.ChosenTabs != 1 || result.OtherTabs != 0 || !result.OriginalConnection || !result.SameOriginalView || result.ViewPhase != "rendered" || !result.SandboxArgumentsChecked || !result.ConnectionOnlyDenied || !result.ViewCannotOpenConnection {
			t.Fatal("native saved-connection presentation evidence incomplete")
		}
		if len(result.BrowserVersion) == 0 || len(result.BrowserVersion) > 64 || strings.Trim(result.BrowserVersion, "0123456789.") != "" || len(result.NodeVersion) == 0 || len(result.NodeVersion) > 64 || strings.Trim(result.NodeVersion, "v0123456789.") != "" {
			t.Fatal("native browser or Node version observation unavailable")
		}
		if peer.Shells.Load() != shells || shells != 1 || peer.Authenticated.Load() != authenticated {
			t.Fatal("presenting the original created another SSH connection or shell")
		}
		if peer.InputBytes.Load() != inputs {
			t.Fatal("presentation sent terminal input")
		}
		evidence, _ := json.Marshal(result)
		t.Logf("saved presentation browser evidence: %s", evidence)
		t.Log("native saved connection original preserved; chosen additional tab=1 other=0; duplicates stable; sandbox launch observed; SSH connection/shell/input unchanged")
	})
}
