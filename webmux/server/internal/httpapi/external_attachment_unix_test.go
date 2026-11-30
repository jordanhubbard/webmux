//go:build !windows

package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/session"
)

func TestNativeExternalAttachmentHTTPRequiresOwnerReview(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("native tmux required")
	}
	root, err := os.MkdirTemp("", "wmx464-")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "server.sock")
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, tmux, append([]string{"-N", "-S", socket}, args...)...)
		o, e := c.CombinedOutput()
		return strings.TrimSpace(string(o)), e
	}
	// Only fixture creation may start a server; all inspected application paths
	// remain non-starting and operate on this one owned private endpoint.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	out, err := exec.CommandContext(ctx, tmux, "-S", socket, "-f", "/dev/null", "new-session", "-d", "-s", "kept", "sleep", "60").CombinedOutput()
	cancel()
	if err != nil {
		t.Fatalf("private server: %q %v", out, err)
	}
	serverPID, err := run("display-message", "-p", "#{pid}")
	if err != nil || serverPID == "" {
		t.Fatal("missing fixture server identity")
	}
	t.Cleanup(func() {
		pid, e := run("display-message", "-p", "#{pid}")
		if e != nil || pid != serverPID {
			t.Errorf("fixture ownership changed; retained %s", root)
			return
		}
		if _, e := run("kill-server"); e != nil {
			t.Error(e)
			return
		}
		_ = os.RemoveAll(root)
	})
	s, h := fixture(t, "local")
	owner := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	requireStatus(t, request(h, "POST", "/api/auth/register", `{"username":"other","password":"other-password"}`, owner), 201)
	created := request(h, "POST", "/api/sessions", `{"hostname":"localhost","username":"fixture","transport":"exec"}`, owner)
	requireStatus(t, created, 201)
	var saved session.Session
	if err := json.Unmarshal(created.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	saved.SavedFields = map[string]any{"source": map[string]any{"provider": "external-system", "target": "kept", "host": "localhost", "name": "kept", "runtime": "shell"}}
	saved.ExecArgv = []string{tmux, "-S", socket, "attach-session", "-t", "kept"}
	if err := s.store.WriteSessions(struct {
		Sessions []session.Session `yaml:"sessions"`
	}{[]session.Session{saved}}); err != nil {
		t.Fatal(err)
	}
	next, err := New(s.store, Options{Name: "fixture", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	h = next.Handler()
	if err := next.RestoreSessions(); err != nil {
		t.Fatal(err)
	}
	owner = responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"owner","password":"owner-password"}`, ""))
	other := responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"other","password":"other-password"}`, ""))
	path := "/api/sessions/" + saved.ID
	requireStatus(t, request(h, "GET", "/api/session-external-attachments/"+saved.ID, "", ""), 401)
	requireStatus(t, request(h, "GET", "/api/session-external-attachments/"+saved.ID, "", other), 404)
	requireStatus(t, request(h, "POST", path+"/reconnect", `{}`, owner), 409)
	previewResponse := request(h, "GET", "/api/session-external-attachments/"+saved.ID, "", owner)
	requireStatus(t, previewResponse, 200)
	if previewResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("native review may be cached")
	}
	var preview session.ExternalTmuxPreview
	if err := json.Unmarshal(previewResponse.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Status != "unverified" || preview.Target != "kept" || len(preview.Selection) != 64 || preview.Server != socket {
		t.Fatalf("wrong review: %+v", preview)
	}
	body, _ := json.Marshal(map[string]string{"externalSelection": preview.Selection})
	requireStatus(t, request(h, "POST", path+"/reconnect", string(body), other), 404)
	attached := request(h, "POST", path+"/reconnect", string(body), owner)
	requireStatus(t, attached, 200)
	var connected session.Session
	if err := json.Unmarshal(attached.Body.Bytes(), &connected); err != nil || connected.ID != saved.ID || connected.State != "connected" {
		t.Fatalf("verified native attachment returned stale state: %s %v", attached.Body.String(), err)
	}
	if strings.Contains(attached.Body.String(), preview.Selection) || strings.Contains(attached.Body.String(), "external_tmux") {
		t.Fatal("private stored binding leaked in session JSON")
	}
	review := request(h, "GET", "/api/session-external-attachments/"+saved.ID, "", owner)
	requireStatus(t, review, 200)
	if !strings.Contains(review.Body.String(), `"status":"approved"`) {
		t.Fatalf("approval did not persist: %s", review.Body.String())
	}
	if now, err := run("display-message", "-p", "#{pid}"); err != nil || now != serverPID {
		t.Fatal("HTTP attachment replaced provider")
	}
}
