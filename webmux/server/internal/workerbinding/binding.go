// Package workerbinding authenticates a fresh native MCP registration challenge.
// A proof identifies a conversation attached to an invocation, never pane focus,
// goal ownership, work availability, execution admission or completion.
package workerbinding

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const Contract = "webmux-native-mcp-binding/v1"
const FileEnv = "WEBMUX_WORKER_BINDING_FILE"
const InvocationEnv = "WEBMUX_WORKER_INSTANCE"
const ManagedCoordinationEnv = "WEBMUX_MANAGED_COORDINATION"
const Tool = "webmux_worker_binding"
const CodexVersion = "0.174.0"

// SharedServer is a disabled launch template, not a grant. Each conversation
// supplies its own private invocation environment when enabling it.
const SharedServer = "webmux_c006d1a71001"

var ErrUnavailable = errors.New("native worker binding is unavailable")

type Proof struct {
	Contract   string `json:"contract"`
	Invocation string `json:"invocation"`
	Nonce      string `json:"nonce"`
	Thread     string `json:"thread_id"`
	Version    string `json:"version"`
	Signature  string `json:"signature"`
}
type credential struct {
	Contract   string `json:"contract"`
	Invocation string `json:"invocation"`
	PrivateKey string `json:"private_key"`
}

func validHex(s string, n int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == n && strings.ToLower(s) == s
}
func ValidServerName(name string) bool {
	return strings.HasPrefix(name, "webmux_") && len(name) == 19 && validHex(strings.TrimPrefix(name, "webmux_"), 6)
}
func ValidPublicKey(key string) bool { return validHex(key, ed25519.PublicKeySize) }
func ValidNonce(value string) bool   { return validHex(value, 16) }
func ValidThread(s string) bool {
	if len(s) != 36 {
		return false
	}
	for _, i := range []int{8, 13, 18, 23} {
		if s[i] != '-' {
			return false
		}
	}
	return validHex(strings.ReplaceAll(s, "-", ""), 16)
}
func (p Proof) valid() bool {
	return p.Contract == Contract && ValidNonce(p.Invocation) && ValidNonce(p.Nonce) && ValidThread(p.Thread) && p.Version == CodexVersion
}
func payload(p Proof) []byte {
	p.Signature = ""
	raw, _ := json.Marshal(p)
	return append([]byte(Contract+"\x00"), raw...)
}

// New creates an invocation-only private credential. The wrapper deletes it as
// soon as its child exits. The MCP adapter reloads it for every challenge, so an
// old shared-daemon MCP pipe cannot continue signing after invocation teardown.
func New(invocation string) (path, public string, cleanup func(), err error) {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || !ValidNonce(invocation) {
		return "", "", nil, ErrUnavailable
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", nil, ErrUnavailable
	}
	dir, err := os.MkdirTemp("", "webmux-worker-binding-")
	if err != nil {
		return "", "", nil, ErrUnavailable
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	path = filepath.Join(dir, "credential.json")
	data, _ := json.Marshal(credential{Contract: Contract, Invocation: invocation, PrivateKey: hex.EncodeToString(priv)})
	if err = os.WriteFile(path, data, 0600); err != nil {
		cleanup()
		return "", "", nil, ErrUnavailable
	}
	return path, hex.EncodeToString(pub), cleanup, nil
}

func Sign(path, invocation, nonce, thread, version string) (Proof, error) {
	p := Proof{Contract: Contract, Invocation: invocation, Nonce: nonce, Thread: thread, Version: version}
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || !p.valid() || !filepath.IsAbs(path) {
		return Proof{}, ErrUnavailable
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2048 || info.Mode().Perm()&0077 != 0 {
		return Proof{}, ErrUnavailable
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 2048 {
		return Proof{}, ErrUnavailable
	}
	var c credential
	if json.Unmarshal(data, &c) != nil || c.Contract != Contract || c.Invocation != invocation || !validHex(c.PrivateKey, ed25519.PrivateKeySize) {
		return Proof{}, ErrUnavailable
	}
	raw, _ := hex.DecodeString(c.PrivateKey)
	key := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
	if !strings.EqualFold(hex.EncodeToString(key), c.PrivateKey) {
		return Proof{}, ErrUnavailable
	}
	p.Signature = hex.EncodeToString(ed25519.Sign(key, payload(p)))
	return p, nil
}
func Verify(public, invocation, nonce, thread string, p Proof) bool {
	if !ValidPublicKey(public) || !p.valid() || p.Invocation != invocation || p.Nonce != nonce || p.Thread != thread || !validHex(p.Signature, ed25519.SignatureSize) {
		return false
	}
	pub, _ := hex.DecodeString(public)
	sig, _ := hex.DecodeString(p.Signature)
	return ed25519.Verify(pub, payload(p), sig)
}
