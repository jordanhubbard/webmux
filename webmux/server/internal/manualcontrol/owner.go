// Package manualcontrol binds source Make control to a particular server.
// It never signals a process identified by a PID file.
package manualcontrol

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const Contract = "webmux-manual/v1"
const Path = "/.webmux-manual/v1"
const Record = ".webmux-manual.json"
const maxFrame = 8192

var ErrOwner = errors.New("manual server ownership unavailable")

type connection struct {
	net.Conn
	mu        sync.Mutex
	challenge string
	stopping  bool
}

type Owner struct {
	mu        sync.Mutex
	root      *os.Root
	home      string
	rootInfo  os.FileInfo
	info      os.FileInfo
	pidInfo   os.FileInfo
	record    []byte
	pidRecord []byte
	instance  string
	key       []byte
	pid       int
	stop      func()
	timer     *time.Timer
	stopOnce  sync.Once
	closeOnce sync.Once
	closed    chan struct{}
	closing   bool
	clients   map[*connection]bool
	slots     chan struct{}
	closeErr  error
}

// Begin claims this home before sessions are restored. The private record is
// ephemeral: possession alone never suffices without a fresh live peer proof.
func Begin(home string) (*Owner, error) {
	home, err := filepath.Abs(home)
	if err != nil || !utf8.ValidString(home) {
		return nil, ErrOwner
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil || !utf8.ValidString(home) {
		return nil, ErrOwner
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, ErrOwner
	}
	dir, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, ErrOwner
	}
	info, err := dir.Stat()
	dir.Close()
	if err != nil || !owned(info, true) || os.Getpid() <= 1 {
		root.Close()
		return nil, ErrOwner
	}
	key, id := make([]byte, 32), make([]byte, 16)
	if _, err = rand.Read(key); err == nil {
		_, err = rand.Read(id)
	}
	if err != nil {
		root.Close()
		return nil, ErrOwner
	}
	o := &Owner{root: root, home: home, rootInfo: info, pid: os.Getpid(), key: key, instance: hex.EncodeToString(id), closed: make(chan struct{}), clients: map[*connection]bool{}, slots: make(chan struct{}, 8)}
	f, err := root.OpenFile(Record, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		root.Close()
		return nil, ErrOwner
	}
	o.record = o.encode("")
	_, err = f.Write(o.record)
	if err == nil {
		err = f.Sync()
	}
	o.info, _ = f.Stat()
	f.Close()
	if err != nil {
		o.Close()
		return nil, ErrOwner
	}
	// The instance claims its own PID file after the exclusive owner record.
	// Competing Make starts must never overwrite the winner's PID file.
	pidFile, err := root.OpenFile(".webmux.pid", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		o.pidRecord = []byte(strconv.Itoa(o.pid) + "\n")
		_, err = pidFile.Write(o.pidRecord)
		if err == nil {
			err = pidFile.Sync()
		}
		o.pidInfo, _ = pidFile.Stat()
		pidFile.Close()
	}
	if err != nil {
		o.Close()
		return nil, ErrOwner
	}
	return o, nil
}

func (o *Owner) encode(endpoint string) []byte {
	raw, _ := json.Marshal([]any{Contract, o.pid, o.home, o.instance, endpoint, hex.EncodeToString(o.key)})
	return append(raw, '\n')
}

func (o *Owner) currentLocked() bool {
	info, err := os.Stat(o.home)
	if err != nil || !os.SameFile(info, o.rootInfo) || !owned(info, true) {
		return false
	}
	raw, info, err := readOwned(o.root, Record)
	return err == nil && o.info != nil && os.SameFile(info, o.info) && bytes.Equal(raw, o.record)
}

// Publish uses the existing private loopback coordination listener. stop must
// cancel this very server; it must never resolve a numeric PID into a target.
func (o *Owner) Publish(endpoint string, stop func()) error {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return ErrOwner
	}
	host := u.Hostname()
	port, err := strconv.Atoi(u.Port())
	if (host != "127.0.0.1" && host != "::1") || err != nil || port < 1 || port > 65535 || u.Host != net.JoinHostPort(host, strconv.Itoa(port)) {
		return ErrOwner
	}
	if o.closing || o.stop != nil || stop == nil || !o.currentLocked() {
		return ErrOwner
	}
	name := Record + "." + o.instance
	f, err := o.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrOwner
	}
	raw := o.encode(endpoint)
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	f.Close()
	if err == nil && o.currentLocked() {
		err = o.root.Rename(name, Record)
	} else if err == nil {
		err = ErrOwner
	}
	if err != nil {
		o.root.Remove(name)
		return ErrOwner
	}
	o.info, err = o.root.Lstat(Record)
	if err != nil {
		return ErrOwner
	}
	o.record, o.stop = raw, stop
	return nil
}

func (o *Owner) proof(kind, challenge string) string {
	mac := hmac.New(sha256.New, o.key)
	mac.Write([]byte(strings.Join([]string{Contract, kind, o.instance, strconv.Itoa(o.pid), o.home, challenge}, "\x00")))
	return hex.EncodeToString(mac.Sum(nil))
}

func writeFrame(c *connection, values ...any) error {
	raw, err := json.Marshal(values)
	if err == nil {
		c.SetWriteDeadline(time.Now().Add(time.Second))
		_, err = c.Write(append(raw, '\n'))
	}
	return err
}

func readFrame(r *bufio.Reader) ([]string, error) {
	raw, err := r.ReadSlice('\n')
	var values []string
	if err != nil || len(raw) > maxFrame || json.Unmarshal(raw, &values) != nil {
		return nil, ErrOwner
	}
	return values, nil
}

func validChallenge(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == value
}

func (o *Owner) Wrap(next http.Handler) http.Handler {
	if o == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != Path {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != "GET" || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" || r.Header.Get("Upgrade") != Contract || !strings.EqualFold(r.Header.Get("Connection"), "upgrade") {
			http.Error(w, "manual control refused", http.StatusForbidden)
			return
		}
		select {
		case o.slots <- struct{}{}:
			defer func() { <-o.slots }()
		default:
			http.Error(w, "manual control busy", http.StatusServiceUnavailable)
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "manual control unavailable", http.StatusServiceUnavailable)
			return
		}
		conn, rw, err := hijacker.Hijack()
		if err != nil {
			return
		}
		c := &connection{Conn: conn}
		defer conn.Close()
		o.mu.Lock()
		if o.closing || o.stop == nil || !o.currentLocked() {
			o.mu.Unlock()
			return
		}
		o.clients[c] = true
		o.mu.Unlock()
		defer func() { o.mu.Lock(); delete(o.clients, c); o.mu.Unlock() }()
		if _, err = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", Contract); err != nil || rw.Flush() != nil {
			return
		}
		conn.SetReadDeadline(time.Now().Add(time.Second))
		reader := bufio.NewReaderSize(io.MultiReader(rw.Reader, conn), maxFrame)
		values, err := readFrame(reader)
		if err != nil || len(values) != 3 || values[0] != "probe" || values[1] != o.instance || !validChallenge(values[2]) {
			return
		}
		c.challenge = values[2]
		if writeFrame(c, "proof", o.instance, o.pid, o.home, c.challenge, o.proof("proof", c.challenge)) != nil {
			return
		}
		values, err = readFrame(reader)
		if err != nil || len(values) != 4 || values[0] != "stop" || values[1] != o.instance || values[2] != c.challenge || !hmac.Equal([]byte(values[3]), []byte(o.proof("stop", c.challenge))) {
			return
		}
		c.mu.Lock()
		o.mu.Lock()
		if o.closing || !o.currentLocked() {
			o.mu.Unlock()
			c.mu.Unlock()
			return
		}
		c.stopping = true
		o.stopOnce.Do(func() {
			// This process exits itself after the original five-second manual
			// grace period. No PID lookup or external kill fallback is needed.
			o.timer = time.AfterFunc(5*time.Second, func() { os.Exit(1) })
			go o.stop()
		})
		o.mu.Unlock()
		err = writeFrame(c, "stopping", o.instance, c.challenge, o.proof("stopping", c.challenge))
		c.mu.Unlock()
		if err == nil {
			<-o.closed
		}
	})
}

// Close is deferred before other server resources so it runs last. Ownership
// records belonging to a replacement are never removed.
func (o *Owner) Close() error {
	if o == nil {
		return nil
	}
	o.closeOnce.Do(func() {
		o.mu.Lock()
		o.closing = true
		if o.currentLocked() {
			if raw, info, err := readPID(o.root); err == nil && o.pidInfo != nil && os.SameFile(info, o.pidInfo) && bytes.Equal(raw, o.pidRecord) {
				o.closeErr = errors.Join(o.closeErr, o.root.Remove(".webmux.pid"))
			}
			o.closeErr = errors.Join(o.closeErr, o.root.Remove(Record))
		}
		clients := make([]*connection, 0, len(o.clients))
		for c := range o.clients {
			clients = append(clients, c)
		}
		o.mu.Unlock()
		for _, c := range clients {
			c.mu.Lock()
			if c.stopping {
				writeFrame(c, "stopped", o.instance, c.challenge, o.proof("stopped", c.challenge))
			}
			c.Close()
			c.mu.Unlock()
		}
		close(o.closed)
		o.closeErr = errors.Join(o.closeErr, o.root.Close())
		// Keep self-exit armed across final file/connection cleanup as well.
		o.mu.Lock()
		if o.timer != nil {
			o.timer.Stop()
		}
		o.mu.Unlock()
	})
	return o.closeErr
}
