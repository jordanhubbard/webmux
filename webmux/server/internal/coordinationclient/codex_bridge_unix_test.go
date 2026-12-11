//go:build darwin || linux

package coordinationclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/gorilla/websocket"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

func TestCodexBridgeTemplateLeavesLaunchInheritedAndGrantsPrivate(t *testing.T) {
	b := &codexBridge{directory: "/original", registration: sharedCodexRegistration{Template: true, Server: workerbinding.SharedServer, Helper: "/release/webmux", AccessFile: "/private/access.json", Session: "original", Invocation: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", CredentialFile: "/private/signing.json"}, permit: func() error { return nil }}
	for _, method := range []string{"thread/start", "thread/resume"} {
		raw := []byte(`{"id":1,"method":"` + method + `","params":{"threadId":"11111111-1111-4111-8111-111111111111","config":{"model_reasoning_effort":"high"}}}`)
		modified, id, _ := b.inject(raw)
		if id == "" {
			t.Fatal("scoped request not installed")
		}
		var envelope struct {
			Params struct {
				Config map[string]json.RawMessage `json:"config"`
			} `json:"params"`
		}
		if json.Unmarshal(modified, &envelope) != nil {
			t.Fatal("invalid native request")
		}
		config := envelope.Params.Config
		prefix := "mcp_servers." + workerbinding.SharedServer
		if len(config) != 5 || string(config["features.mcp_tool_list_changed"]) != "true" || string(config[prefix+".enabled"]) != "true" || config[prefix] != nil || config[prefix+".command"] != nil || config[prefix+".args"] != nil || bytes.Contains(modified, []byte(b.registration.Helper)) {
			t.Fatal("launch definition pinned instead of inherited", string(modified))
		}
		var env map[string]string
		if json.Unmarshal(config[prefix+".env"], &env) != nil || env[workerbinding.FileEnv] != b.registration.CredentialFile || env[WorkerInstanceEnv] != b.registration.Invocation {
			t.Fatal("private grant lost")
		}
		var tools map[string]struct {
			Mode string `json:"approval_mode"`
		}
		if json.Unmarshal(config[prefix+".tools"], &tools) != nil || len(tools) != 5 || tools["webmux_work_report"].Mode != "approve" {
			t.Fatal("bounded tool policy lost")
		}
	}
}

func TestCodexBridgeAddsOnlyScopedRegistrationToOwnerRequests(t *testing.T) {
	b := &codexBridge{directory: "/original", registration: sharedCodexRegistration{Server: "webmux_012345abcdef", Helper: "/private/webmux", AccessFile: "/private/access.json", Session: "original", Invocation: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", CredentialFile: "/private/signing.json"}, permit: func() error { return nil }}
	raw := []byte(`{"id":9007199254740993,"method":"thread/start","params":{"model":"owner-model","approvalPolicy":"on-request","sandbox":"read-only","config":{"model_reasoning_effort":"high"},"dynamicTools":[]}}`)
	modified, id, target := b.inject(raw)
	if id != "9007199254740993" || target != "" || bytes.Equal(raw, modified) {
		t.Fatal("native request was not scoped")
	}
	var r struct {
		ID     json.RawMessage            `json:"id"`
		Params map[string]json.RawMessage `json:"params"`
	}
	if json.Unmarshal(modified, &r) != nil {
		t.Fatal("invalid modified request")
	}
	for key, want := range map[string]string{"model": `"owner-model"`, "approvalPolicy": `"on-request"`, "sandbox": `"read-only"`, "dynamicTools": `[]`, "cwd": `"/original"`} {
		if string(r.Params[key]) != want {
			t.Fatal("owner request changed", key, string(r.Params[key]))
		}
	}
	var config map[string]json.RawMessage
	_ = json.Unmarshal(r.Params["config"], &config)
	if len(config) != 3 || string(config["features.mcp_tool_list_changed"]) != "true" || string(config["model_reasoning_effort"]) != `"high"` || config["mcp_servers.webmux_012345abcdef"] == nil {
		t.Fatal("owner config replaced", config)
	}
	var registration struct {
		Tools map[string]struct {
			Mode string `json:"approval_mode"`
		} `json:"tools"`
	}
	if json.Unmarshal(config["mcp_servers.webmux_012345abcdef"], &registration) != nil || len(registration.Tools) != 5 {
		t.Fatal("scoped tool policy missing")
	}
	for _, name := range []string{"webmux_work_report", "webmux_work_request", "webmux_worker_availability", "webmux_assignment_report", "webmux_work_decision"} {
		if registration.Tools[name].Mode != "approve" {
			t.Fatal("scoped coordinator tool not authorized", name)
		}
	}
	if _, ok := registration.Tools["webmux_coordination_act"]; ok {
		t.Fatal("legacy action policy broadened")
	}
	for _, original := range []string{
		`{"id":1,"method":"turn/start","params":{"input":[{"text":"exact user prompt"}]}}`,
		`{"id":2,"method":"thread/resume","params":{"threadId":"not-a-native-id"}}`,
		`{"id":3,"method":"thread/start","params":{"config":{"mcp_servers":{"owner":{"enabled":false}}}}}`,
		`{"id":4,"method":"thread/start","params":{"config":{"mcp_servers.owner.enabled":false}}}`,
		`{"id":5,"method":"thread/resume","params":{"threadId":"11111111-1111-4111-8111-111111111111","path":"/owner/rollout"}}`,
		`{"id":6,"method":"thread/start","params":null}`,
	} {
		got, id, _ := b.inject([]byte(original))
		if string(got) != original || id != "" {
			t.Fatal("unrelated native request rewritten", original)
		}
	}
	b.permit = func() error { return errors.New("revoked") }
	got, id, _ := b.inject(raw)
	if !bytes.Equal(raw, got) || id != "" {
		t.Fatal("coordination failure disrupted terminal transport")
	}
}

func TestCodexBridgePreservesExplicitToolRefreshPolicy(t *testing.T) {
	b := &codexBridge{directory: "/original", registration: sharedCodexRegistration{Server: "webmux_012345abcdef"}, permit: func() error { return nil }}
	for _, ownerConfig := range []string{
		`{"features.mcp_tool_list_changed":false}`,
		`{"features.mcp_tool_list_changed":true}`,
		`{"features.owner_feature":true}`,
		`{"features":{"mcp_tool_list_changed":false,"owner_feature":true}}`,
		`{"features":{"owner_feature":true}}`,
	} {
		t.Run(ownerConfig, func(t *testing.T) {
			raw := []byte(`{"id":1,"method":"thread/start","params":{"config":` + ownerConfig + `}}`)
			modified, id, _ := b.inject(raw)
			if id == "" {
				t.Fatal("explicit feature policy disabled the independent scoped registration")
			}
			var envelope struct {
				Params struct{ Config map[string]json.RawMessage } `json:"params"`
			}
			var expected map[string]json.RawMessage
			if json.Unmarshal(modified, &envelope) != nil || json.Unmarshal([]byte(ownerConfig), &expected) != nil {
				t.Fatal("invalid native config")
			}
			if len(envelope.Params.Config) != len(expected)+1 {
				t.Fatal("added feature policy despite an explicit owner choice")
			}
			for key, want := range expected {
				if !bytes.Equal(envelope.Params.Config[key], want) {
					t.Fatal("owner feature policy changed", key)
				}
			}
		})
	}
}

func TestCodexBridgePrivateSocketRejectsBrowserRequestsAndCloses(t *testing.T) {
	b, err := newCodexBridge("/missing-native.sock", "/original", sharedCodexRegistration{}, func() error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	for path, mode := range map[string]os.FileMode{b.socket: 0600, filepath.Dir(b.socket): 0700} {
		info, e := os.Stat(path)
		if e != nil || info.Mode().Perm() != mode {
			t.Fatal("private endpoint permissions", path, e)
		}
	}
	conn, err := net.Dial("unix", b.socket)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(conn, "GET /rpc HTTP/1.1\r\nHost: localhost\r\nOrigin: http://untrusted.example\r\nConnection: close\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	conn.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatal("browser origin admitted", response.StatusCode)
	}
	b.close()
	if _, err = os.Stat(b.socket); !os.IsNotExist(err) {
		t.Fatal("closed wrapper retained endpoint", err)
	}
}

func TestCodexBridgeReconnectForwardsOnlyNewFrontendInput(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "wmb-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "upstream.sock")
	messages := make(chan string, 8)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer conn.Close()
		for {
			kind, raw, e := conn.ReadMessage()
			if e != nil {
				return
			}
			messages <- string(raw)
			if conn.WriteMessage(kind, raw) != nil {
				return
			}
		}
	})
	start := func() (*http.Server, net.Listener) {
		listener, e := net.Listen("unix", socket)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Chmod(socket, 0600); e != nil {
			t.Fatal(e)
		}
		server := &http.Server{Handler: handler}
		go func() { _ = server.Serve(listener) }()
		return server, listener
	}
	server, listener := start()
	defer func() { server.Close(); listener.Close() }()
	// Stock Codex can publish a control socket through a symlink in a deep
	// home directory. Only its target has to fit in sockaddr_un.
	alias := filepath.Join(root, strings.Repeat("home", 32), "app-server-control.sock")
	if err := os.Mkdir(filepath.Dir(alias), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(socket, alias); err != nil {
		t.Fatal(err)
	}
	if conn, err := net.Dial("unix", alias); err == nil {
		conn.Close()
		t.Fatal("expected the kernel to refuse the overlength symlink pathname")
	}
	var qualified atomic.Bool
	qualified.Store(true)
	b, err := newCodexBridge(alias, "/original", sharedCodexRegistration{}, nil, func(context.Context) error {
		if !qualified.Load() {
			return errors.New("replacement is unqualified")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	dial := func(wantRefusal bool) *websocket.Conn {
		d := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", b.socket)
		}}
		deadline := time.Now().Add(2 * time.Second)
		for {
			conn, response, e := d.Dial("ws://localhost/rpc", nil)
			if e == nil {
				if wantRefusal {
					conn.Close()
					t.Fatal("unqualified replacement admitted")
				}
				return conn
			}
			if response != nil && response.Body != nil {
				response.Body.Close()
				if wantRefusal && response.StatusCode == http.StatusBadGateway {
					return nil
				}
			}
			if time.Now().After(deadline) {
				t.Fatal("frontend reconnect refused", e)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	exchange := func(conn *websocket.Conn, raw string) {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		_, reply, err := conn.ReadMessage()
		if err != nil || string(reply) != raw {
			t.Fatal("native input changed", string(reply), err)
		}
		select {
		case got := <-messages:
			if got != raw {
				t.Fatal("earlier input replayed", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("native input missing")
		}
	}
	first := dial(false)
	exchange(first, `{"id":1,"method":"turn/start","params":{"input":[{"text":"first owner prompt"}]}}`)
	first.Close()
	// Replace only the trusted upstream socket; no request is sent by the bridge
	// while disconnected. A new frontend connection drives the next operation.
	server.Close()
	listener.Close()
	qualified.Store(false)
	server, listener = start()
	dial(true)
	qualified.Store(true)
	second := dial(false)
	defer second.Close()
	exchange(second, `{"id":2,"method":"turn/start","params":{"input":[{"text":"second owner prompt"}]}}`)
	select {
	case got := <-messages:
		t.Fatal("bridge invented/replayed input", got)
	default:
	}
}
