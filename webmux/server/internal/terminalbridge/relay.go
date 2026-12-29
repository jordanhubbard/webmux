// Package terminalbridge provides pane-bound terminal services without an agent
// coordinator, reviewer, model connection, task ownership or execution permits.
package terminalbridge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const FileEnv = "WEBMUX_BROWSER_CONTEXT_FILE"
const contract = "webmux-terminal-browser/v1"
const maxBody = 128 << 10

var ErrUnavailable = errors.New("terminal browser context unavailable; open the printed sign-in link manually")

type Request struct {
	ID     string `json:"request_id"`
	Thread string `json:"thread_id"`
	URL    string `json:"url"`
}
type Receipt struct {
	ID       string `json:"request_id"`
	Outcome  string `json:"outcome"`
	Replayed bool   `json:"replayed"`
}

// Handler must revalidate the live source and browser permission on both calls.
// execute=false authorizes only a read/replay; execute=true attempts one queue.
type Handler func(context.Context, Request, bool) error

type access struct {
	Contract    string `json:"contract"`
	Endpoint    string `json:"endpoint"`
	Token       string `json:"token"`
	Certificate string `json:"certificate_pem"`
}
type retained struct {
	request Request
	receipt Receipt
}
type Source struct {
	mu              sync.Mutex
	server          *http.Server
	listener        net.Listener
	directory, file string
	access          access
	handle          Handler
	receipts        map[string]retained
	once            sync.Once
}

func validRequest(r Request) bool {
	if len(r.ID) < 8 || len(r.ID) > 128 || !validThread(r.Thread) || len(r.URL) > 16384 {
		return false
	}
	for _, c := range r.ID {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_.:-", c)) {
			return false
		}
	}
	u, err := url.Parse(r.URL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func NewSource(handle Handler) (*Source, error) {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || handle == nil {
		return nil, ErrUnavailable
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "WebMux terminal browser"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(365 * 24 * time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	token := make([]byte, 16)
	if _, err = rand.Read(token); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp("", "webmux-terminal-browser-")
	if err != nil {
		listener.Close()
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(directory)
	if err != nil {
		listener.Close()
		os.RemoveAll(directory)
		return nil, err
	}
	s := &Source{listener: listener, directory: resolved, file: filepath.Join(resolved, "access.json"), handle: handle, receipts: map[string]retained{}}
	s.access = access{Contract: contract, Endpoint: "https://" + listener.Addr().String() + "/browser-open", Token: hex.EncodeToString(token), Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
	s.server = &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: time.Second, MaxHeaderBytes: 4096}
	raw, _ := json.Marshal(s.access)
	if err = os.WriteFile(s.file, raw, 0600); err != nil {
		s.Close()
		listener.Close()
		return nil, err
	}
	tlsListener := tls.NewListener(listener, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	go func() { _ = s.server.Serve(tlsListener) }()
	return s, nil
}
func (s *Source) File() string { return s.file }
func (s *Source) Close() {
	if s != nil {
		s.once.Do(func() {
			if s.listener != nil {
				_ = s.listener.Close()
			}
			_ = s.server.Close()
			_ = os.RemoveAll(s.directory)
		})
	}
}

func (s *Source) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" || r.URL.Path != "/browser-open" || r.URL.RawQuery != "" {
		http.Error(w, "unavailable", 404)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.access.Token)) != 1 {
		http.Error(w, "unavailable", 403)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	var input Request
	if err != nil || len(raw) > maxBody || decodeStrings(raw, &input, "request_id", "thread_id", "url") != nil || !validRequest(input) {
		http.Error(w, "unavailable", 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle(r.Context(), input, false) != nil {
		http.Error(w, "unavailable", 409)
		return
	}
	key := input.Thread + "\n" + input.ID
	if prior, ok := s.receipts[key]; ok {
		if prior.request != input {
			http.Error(w, "unavailable", 409)
			return
		}
		receipt := prior.receipt
		receipt.Replayed = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(receipt)
		return
	}
	if len(s.receipts) >= 128 {
		http.Error(w, "unavailable", 429)
		return
	}
	// Retain intent before the filesystem queue can become visible. Even a failed
	// publication barrier must not make another socket attempt safe to replay.
	receipt := Receipt{ID: input.ID, Outcome: "uncertain"}
	s.receipts[key] = retained{request: input, receipt: receipt}
	if s.handle(r.Context(), input, true) == nil {
		receipt.Outcome = "queued"
		s.receipts[key] = retained{request: input, receipt: receipt}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(receipt)
}

// Both wire objects contain only required string fields. Reject ambiguity,
// aliases, unknown fields and trailing values before interpreting credentials.
func decodeStrings(raw []byte, out any, names ...string) error {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return ErrUnavailable
	}
	allowed := map[string]bool{}
	for _, name := range names {
		allowed[name] = true
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || !allowed[name] || seen[name] {
			return ErrUnavailable
		}
		seen[name] = true
		value, err := d.Token()
		if _, ok := value.(string); err != nil || !ok {
			return ErrUnavailable
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || len(seen) != len(allowed) {
		return ErrUnavailable
	}
	if _, err = d.Token(); err != io.EOF {
		return ErrUnavailable
	}
	return json.Unmarshal(raw, out)
}
