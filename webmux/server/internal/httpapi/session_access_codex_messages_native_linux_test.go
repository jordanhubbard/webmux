//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

type ownedNativeMessageFixture struct {
	Contract      string `json:"contract"`
	AllowMutation bool   `json:"allow_mutation"`
	Root          string `json:"root"`
	Home          string `json:"home"`
	OwnerSocket   string `json:"owner_socket"`
	SenderSocket  string `json:"sender_socket"`
	OwnerPID      int    `json:"owner_pid"`
	SenderPID     int    `json:"sender_pid"`
	ThreadID      string `json:"thread_id"`
}

func verifyOwnedNativeMessageProcess(t *testing.T, pid int, home, socket string) {
	t.Helper()
	process := "/proc/" + strconv.Itoa(pid)
	info, err := os.Stat(process)
	if err != nil {
		t.Fatal("owned native process missing")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		t.Fatal("native process account mismatch")
	}
	env, err := os.ReadFile(process + "/environ")
	if err != nil {
		t.Fatal("native fixture environment unavailable")
	}
	found := false
	for _, item := range bytes.Split(env, []byte{0}) {
		if string(item) == "CODEX_HOME="+home {
			found = true
		}
	}
	if !found {
		t.Fatal("native process does not own isolated CODEX_HOME")
	}
	args, err := os.ReadFile(process + "/cmdline")
	if err != nil || !bytes.Contains(args, []byte("app-server\x00")) || !bytes.Contains(args, []byte("unix://"+socket+"\x00")) {
		t.Fatal("native process not serving exact owned fixture socket")
	}
}
func TestCommonCodexOwnedNativePeerBridgeMessageAdmission(t *testing.T) {
	file := os.Getenv("OMNI_CODEX_OWNED_MESSAGE_FIXTURE")
	if file == "" {
		t.Skip("explicit disposable native fixture not configured")
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		t.Fatal("owned native fixture metadata is not private")
	}
	var fixtureData ownedNativeMessageFixture
	raw, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(raw, &fixtureData) != nil || fixtureData.Contract != "webmux-owned-native-message-fixture/v1" || !fixtureData.AllowMutation {
		t.Fatal("explicit owned mutation fixture required")
	}
	root, err := filepath.EvalSymlinks(fixtureData.Root)
	if err != nil || root != fixtureData.Root || !strings.HasPrefix(filepath.Base(root), "wm-native-message-api-") ||
		fixtureData.Home != filepath.Join(root, "home") || fixtureData.OwnerSocket != filepath.Join(root, "owner.sock") ||
		fixtureData.SenderSocket != filepath.Join(root, "sender.sock") || fixtureData.ThreadID == "" {
		t.Fatal("native fixture path or identity mismatch")
	}
	if fixtureData.OwnerPID == fixtureData.SenderPID {
		t.Fatal("separate native writer/sender processes required")
	}
	verifyOwnedNativeMessageProcess(t, fixtureData.OwnerPID, fixtureData.Home, fixtureData.OwnerSocket)
	verifyOwnedNativeMessageProcess(t, fixtureData.SenderPID, fixtureData.Home, fixtureData.SenderSocket)
	target, targetHandler := fixture(t, "local")
	federationAccounts(t, target)
	targetKey := commonTerminalGrant(t, target)
	sourceDoc := filepath.Join(root, "reservations.json")
	raw = []byte(`{"contract":"cooperating-session-reservations/v1","application_id":"webmux-qualification","catalog":"codex","complete":true,"excluded_session_ids":[],"private_roots":[]}`)
	if err = os.WriteFile(sourceDoc, raw, 0600); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Geteuid())
	profile := codexRuntimeProfile{Version: 1, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: fixtureData.SenderSocket, AllowMessages: true,
		Reservations: []codexReservationProfile{{Path: sourceDoc, ApplicationID: "webmux-qualification"}}}
	if err = target.store.WriteConfig("codex-runtime.yaml", profile); err != nil {
		t.Fatal(err)
	}
	td, _ := target.serverDirectory()
	td.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message")
	td.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	federationConfig(t, target, td)
	if _, err = target.store.InitializeOriginalOperations(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, _ := codexHTTPPage(t, request(targetHandler, "GET", "/session-access/v1/runtimes/codex/sessions", "", targetKey))
	if len(rows) != 1 || rows[0].ID != fixtureData.ThreadID {
		t.Fatal("native fixture catalog contains an unexpected target")
	}
	receiver := httptest.NewServer(targetHandler)
	defer receiver.Close()
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	nativeRuntime, err := target.commonTerminalRuntime("owner", td.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	d, _ := source.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message")
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	d.Servers = []serverPeer{{ID: "remote", Name: "Owned native peer", URL: receiver.URL, AllowHTTP: true, Credential: targetKey,
		SessionOwner: "owner", SessionPrincipal: nativeRuntime.Owner, SessionRuntimes: fixtureSessionSet(t, "webmux", "codex")}}
	federationConfig(t, source, d)
	runNativeCodexBridgeMessageProbe(t, h, key)
	verifyOwnedNativeMessageProcess(t, fixtureData.OwnerPID, fixtureData.Home, fixtureData.OwnerSocket)
	verifyOwnedNativeMessageProcess(t, fixtureData.SenderPID, fixtureData.Home, fixtureData.SenderSocket)
	t.Log("actual bridge client traversed two WebMux services to installed native foreign-writer queue; original repeat and receipt read preserved admission without taking the writer")
}
