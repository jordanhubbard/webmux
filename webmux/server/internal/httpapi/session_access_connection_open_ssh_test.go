package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

type commonOwnedSSHFixture struct {
	Owned  bool   `json:"owned_fixture"`
	Binary string `json:"webmux_binary"`
	SHA    string `json:"webmux_sha256"`
	Root   string `json:"source_root"`
}

func loadCommonOwnedSSHFixture(t *testing.T) commonOwnedSSHFixture {
	t.Helper()
	path := os.Getenv("OMNI_COMMON_SSH_FIXTURE_FILE")
	if path == "" {
		t.Skip("requires an explicitly pinned owned production WebMux/SSH fixture")
	}
	if runtime.GOOS == "windows" {
		t.Skip("native Unix PTY/SSH qualification; Windows requires its native fixture")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 8192 {
		t.Fatal("owned SSH fixture manifest unavailable")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture commonOwnedSSHFixture
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&fixture) != nil || decoder.Decode(new(any)) != io.EOF || !fixture.Owned || !filepath.IsAbs(fixture.Binary) || !filepath.IsAbs(fixture.Root) {
		t.Fatal("invalid owned SSH fixture")
	}
	binary, err := os.ReadFile(fixture.Binary)
	if err != nil {
		t.Fatal("pinned production binary unavailable")
	}
	digest := sha256.Sum256(binary)
	if hex.EncodeToString(digest[:]) != fixture.SHA {
		t.Fatal("production binary changed")
	}
	return fixture
}
func ownedSSHKey(t *testing.T) (ssh.Signer, []byte) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "owned disposable fixture")
	if err != nil {
		t.Fatal(err)
	}
	return signer, pem.EncodeToMemory(block)
}

type commonLoopbackSSH struct {
	Address       string
	Host          ssh.Signer
	Authenticated atomic.Int32
	Shells        atomic.Int32
	InputBytes    atomic.Int64
	Shell         chan struct{}
}

func startCommonLoopbackSSH(t *testing.T, public ssh.PublicKey) *commonLoopbackSSH {
	t.Helper()
	host, _ := ownedSSHKey(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &commonLoopbackSSH{Address: listener.Addr().String(), Host: host, Shell: make(chan struct{}, 8)}
	config := &ssh.ServerConfig{PublicKeyCallback: func(metadata ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if metadata.User() != "owned-fixture" || !bytes.Equal(key.Marshal(), public.Marshal()) {
			return nil, errors.New("owned key required")
		}
		return &ssh.Permissions{}, nil
	}}
	config.AddHostKey(host)
	var mu sync.Mutex
	connections := map[net.Conn]bool{}
	t.Cleanup(func() {
		_ = listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for connection := range connections {
			_ = connection.Close()
		}
	})
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections[raw] = true
			mu.Unlock()
			go func() {
				defer func() { _ = raw.Close(); mu.Lock(); delete(connections, raw); mu.Unlock() }()
				_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
				connection, channels, requests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					return
				}
				_ = raw.SetDeadline(time.Time{})
				f.Authenticated.Add(1)
				defer connection.Close()
				go ssh.DiscardRequests(requests)
				for incoming := range channels {
					if incoming.ChannelType() != "session" {
						_ = incoming.Reject(ssh.UnknownChannelType, "owned session only")
						continue
					}
					channel, requests, err := incoming.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer channel.Close()
						for request := range requests {
							switch request.Type {
							case "pty-req", "env", "window-change":
								_ = request.Reply(true, nil)
							case "exec":
								// Recovery/browser probes cannot execute arbitrary commands here.
								_ = request.Reply(true, nil)
								_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{127}))
								return
							case "shell":
								if len(request.Payload) != 0 {
									_ = request.Reply(false, nil)
									return
								}
								_ = request.Reply(true, nil)
								f.Shells.Add(1)
								f.Shell <- struct{}{}
								_, _ = io.WriteString(channel, "OWNED_SAVED_SSH_READY\r\n")
								buffer := make([]byte, 4096)
								for {
									n, err := channel.Read(buffer)
									f.InputBytes.Add(int64(n))
									if err != nil {
										return
									}
								}
							default:
								_ = request.Reply(false, nil)
							}
						}
					}()
				}
			}()
		}
	}()
	return f
}
func commonFixtureShellQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", "'\\''") + "'" }
func commonFixtureProductionServer(t *testing.T, fixture commonOwnedSSHFixture, home, wrapper string) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	command := exec.CommandContext(ctx, fixture.Binary, "--root", fixture.Root, "--home", home, "--listen", "127.0.0.1:0")
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "WEBMUX_") || key == "SSH_AUTH_SOCK" || key == "HTTP_PORT" || key == "HTTPS_PORT" || key == "JWT_SECRET" || key == "PATH" {
			continue
		}
		command.Env = append(command.Env, entry)
	}
	command.Env = append(command.Env, "WEBMUX_COORDINATION_DISABLED=1", "PATH="+wrapper+string(os.PathListSeparator)+os.Getenv("PATH"), "JWT_SECRET=owned-disposable-http-qualification-secret")
	stderr, err := command.StderrPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err = command.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	addresses := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	go func() {
		scanner := bufio.NewScanner(stderr)
		pattern := regexp.MustCompile(`url=(http://127\.0\.0\.1:[0-9]+)`)
		for scanner.Scan() {
			if match := pattern.FindStringSubmatch(scanner.Text()); len(match) == 2 {
				select {
				case addresses <- match[1]:
				default:
				}
			}
		}
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = command.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = command.Process.Kill()
				select {
				case <-done:
				case <-time.After(2 * time.Second):
				}
			}
			cancel()
		})
	}
	t.Cleanup(stop)
	select {
	case address := <-addresses:
		return address, stop
	case err := <-done:
		cancel()
		t.Fatal("production server stopped before private listen", err)
	case <-time.After(12 * time.Second):
		stop()
		t.Fatal("production private listener unavailable")
	}
	return "", stop
}
func commonFixtureHTTP(t *testing.T, method, address, path, key string, body []byte) (int, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, address+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableKeepAlives = true
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal("owned production HTTP request unavailable", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 512*1024+1))
	if err != nil || len(raw) > 512*1024 {
		t.Fatal("owned response outside bounds")
	}
	for _, secret := range []string{"PRIVATE KEY", "private_key_path", "passphrase", "password"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("private SSH metadata escaped")
		}
	}
	return response.StatusCode, raw
}
func TestCommonConnectionOpenProductionSSHAuthenticationAndOriginalAcrossRestart(t *testing.T) {
	fixture := loadCommonOwnedSSHFixture(t)
	for _, mode := range []string{"reference", "native-defaults"} {
		t.Run(mode, func(t *testing.T) { commonProductionSSHAuthentication(t, fixture, mode) })
	}
}

type commonSSHContinuation func(*testing.T, *Server, string, string, string, *commonLoopbackSSH)

func commonProductionSSHAuthentication(t *testing.T, fixture commonOwnedSSHFixture, mode string, present ...commonSSHContinuation) {
	signer, private := ownedSSHKey(t)
	agentPrivate := private
	if mode == "native-defaults" {
		// A deliberately wrong configured default proves the explicit choice
		// clears that key instead of accidentally authenticating with it.
		_, private = ownedSSHKey(t)
	}
	server := startCommonLoopbackSSH(t, signer.PublicKey())
	root := t.TempDir()
	wrapper := filepath.Join(root, "bin")
	if err := os.Mkdir(wrapper, 0700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(root, "owned-key")
	if err := os.WriteFile(keyPath, private, 0600); err != nil {
		t.Fatal(err)
	}
	known := filepath.Join(root, "known_hosts")
	_, port, _ := net.SplitHostPort(server.Address)
	line := "[127.0.0.1]:" + port + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.Host.PublicKey()))) + "\n"
	if err := os.WriteFile(known, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	systemSSH, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	// Isolate all SSH config, agent and trust state. Only this test's saved key
	// can authenticate; the normal account's SSH files are never modified.
	script := "#!/bin/sh\nexec " + commonFixtureShellQuote(systemSSH) + " -F /dev/null -o " + commonFixtureShellQuote("UserKnownHostsFile="+known) + " -o GlobalKnownHostsFile=/dev/null -o IdentityAgent=none -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o ControlMaster=no -o ControlPath=none \"$@\"\n"
	if mode == "native-defaults" {
		socket := startCommonOwnedSSHAgent(t, agentPrivate)
		// Only this owned agent is reachable. Refuse any provider-supplied -i:
		// success must use native defaults, not the configured saved key.
		script = "#!/bin/sh\nfor arg do [ \"$arg\" != '-i' ] || exit 90; done\nexec " + commonFixtureShellQuote(systemSSH) +
			" -F /dev/null -o " + commonFixtureShellQuote("UserKnownHostsFile="+known) +
			" -o GlobalKnownHostsFile=/dev/null -o " + commonFixtureShellQuote("IdentityAgent="+socket) +
			" -o IdentitiesOnly=no -o IdentityFile=none -o StrictHostKeyChecking=yes -o ControlMaster=no -o ControlPath=none \"$@\"\n"
	}
	if err = os.WriteFile(filepath.Join(wrapper, "ssh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	s, _ := fixtureServerForCommonSSH(t)
	if err = s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	federationAccounts(t, s)
	key := commonTerminalGrant(t, s)
	enableOpeningGrant(t, s)
	numericPort := server.PortForCommonFixture(t)
	if err = s.store.WriteConfig("hosts.yaml", hostsConfig{Hosts: []catalogRecord{{"id": "owned-ssh", "hostname": "127.0.0.1", "port": numericPort, "username": "owned-fixture", "transport": "ssh", "key_id": "owned-key"}}}); err != nil {
		t.Fatal(err)
	}
	if err = s.store.WriteConfig("keys.yaml", keysConfig{Keys: []catalogRecord{{"id": "owned-key", "type": "ed25519", "description": "Owned temporary SSH fixture", "encrypted": false, "private_key_path": keyPath}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.InitializeOriginalOperations(context.Background()); err != nil {
		t.Fatal(err)
	}
	address, stop := commonFixtureProductionServer(t, fixture, s.store.Home, wrapper)
	base := "/session-access/v1/runtimes/webmux"
	code, raw := commonFixtureHTTP(t, "GET", address, base+"/connections", key, nil)
	if code != 200 {
		t.Fatalf("owned production catalog status %d", code)
	}
	var page commonConnectionPage
	if json.Unmarshal(raw, &page) != nil || len(page.Connections) != 1 || len(page.Credentials) != 1 {
		t.Fatal("owned production catalog incomplete")
	}
	operation := protocol.ConnectionOpenOperation{RequestID: "owned:production:ssh", Selection: page.Connections[0].Selection,
		Credential: protocol.CredentialChoice{Mode: "reference", Selection: &page.Credentials[0].Selection}, Options: protocol.ConnectionOpenOptions{}}
	if mode == "native-defaults" {
		operation.Credential = protocol.CredentialChoice{Mode: "native-defaults"}
	}
	body, _ := json.Marshal(operation)
	code, raw = commonFixtureHTTP(t, "POST", address, base+"/connections/owned-ssh/open", key, body)
	var receipt struct {
		Receipt struct{ Disposition, ID string }
	}
	if code != 202 || json.Unmarshal(raw, &receipt) != nil || receipt.Receipt.Disposition != "admitted" || receipt.Receipt.ID == "" {
		t.Fatalf("owned production opening status %d", code)
	}
	id := receipt.Receipt.ID
	select {
	case <-server.Shell:
	case <-time.After(20 * time.Second):
		t.Fatal("selected credential mode did not authenticate a production SSH shell")
	}
	if server.Authenticated.Load() < 1 || server.Shells.Load() != 1 {
		t.Fatal("SSH signature or exact shell admission missing")
	}
	code, raw = commonFixtureHTTP(t, "POST", address, base+"/connections/owned-ssh/open", key, body)
	if code != 202 || json.Unmarshal(raw, &receipt) != nil || receipt.Receipt.ID != id {
		t.Fatal("original admission identity changed")
	}
	// Presentation consumes the connected original; persisted receipt readback
	// after shutdown must not be mistaken for a live SSH provider.
	for _, continuation := range present {
		continuation(t, s, address, key, id, server)
	}
	stop()
	address, stop = commonFixtureProductionServer(t, fixture, s.store.Home, wrapper)
	defer stop()
	code, raw = commonFixtureHTTP(t, "GET", address, base+"/operations/"+operation.RequestID+"?kind=connection.open", key, nil)
	if code != 200 || json.Unmarshal(raw, &receipt) != nil || receipt.Receipt.ID != id || receipt.Receipt.Disposition != "admitted" {
		t.Fatal("production original lost across restart")
	}
	if server.Shells.Load() != 1 {
		t.Fatal("restart or original readback launched another SSH shell")
	}
}
func fixtureServerForCommonSSH(t *testing.T) (*Server, http.Handler) { return fixture(t, "local") }
func (s *commonLoopbackSSH) PortForCommonFixture(t *testing.T) int {
	t.Helper()
	_, port, err := net.SplitHostPort(s.Address)
	if err != nil {
		t.Fatal(err)
	}
	var value int
	if _, err = fmt.Sscan(port, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func startCommonOwnedSSHAgent(t *testing.T, private []byte) string {
	t.Helper()
	// Keep Unix socket paths below macOS's length limit, even when t.TempDir
	// lives under a long per-user temporary directory.
	root, err := os.MkdirTemp("/tmp", "omni-owned-agent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	socket := filepath.Join(root, "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(socket, 0600); err != nil {
		t.Fatal(err)
	}
	key, err := ssh.ParseRawPrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	keyring := agent.NewKeyring()
	if err = keyring.Add(agent.AddedKey{PrivateKey: key, Comment: "owned fixture only"}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	connections := map[net.Conn]bool{}
	t.Cleanup(func() {
		_ = listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for connection := range connections {
			_ = connection.Close()
		}
	})
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections[connection] = true
			mu.Unlock()
			go func() {
				defer func() { _ = connection.Close(); mu.Lock(); delete(connections, connection); mu.Unlock() }()
				_ = agent.ServeAgent(keyring, connection)
			}()
		}
	}()
	return socket
}
