//go:build darwin || linux

package recovery

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func newPiObserver(version string, args []string) *piObserver {
	if !piObserverEligible(version, args) {
		return nil
	}
	directory, err := os.MkdirTemp("/tmp", "wm-pi-")
	if err != nil {
		return nil
	}
	cleanup := func() { _ = os.RemoveAll(directory) }
	left, e1 := NewInstance()
	right, e2 := NewInstance()
	if e1 != nil || e2 != nil {
		cleanup()
		return nil
	}
	endpoint := filepath.Join(directory, "s")
	token := left + right
	config, _ := json.Marshal(map[string]string{"socket": endpoint, "token": token})
	path := filepath.Join(directory, "observer.mjs")
	source := strings.Replace(piExtension, "/* WEBMUX_PI_CONFIGURATION */ null", string(config), 1)
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		cleanup()
		return nil
	}
	var mu sync.Mutex
	closed := false
	observer := &piObserver{extension: path}
	observer.close = func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			closed = true
			cleanup()
		}
	}
	observer.read = func(pid int) (PiStatus, error) {
		mu.Lock()
		defer mu.Unlock()
		refused := errors.New("fresh native Pi observation unavailable")
		if closed || pid <= 1 {
			return PiStatus{}, refused
		}
		connection, err := net.DialTimeout("unix", endpoint, 750*time.Millisecond)
		if err != nil {
			return PiStatus{}, refused
		}
		conn := connection.(*net.UnixConn)
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(750 * time.Millisecond))
		// Authenticate the native listener before disclosing the scoped token.
		peer, err := claudeHookPeerPID(conn)
		if err != nil || peer != pid {
			return PiStatus{}, refused
		}
		nonce, err := NewInstance()
		if err != nil {
			return PiStatus{}, err
		}
		q := map[string]string{"operation": "status", "nonce": nonce, "token": token}
		if json.NewEncoder(conn).Encode(q) != nil {
			return PiStatus{}, refused
		}
		var response struct {
			Nonce  string   `json:"nonce"`
			Status PiStatus `json:"status"`
		}
		decoder := json.NewDecoder(io.LimitReader(conn, 16<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&response) != nil || response.Nonce != nonce || !response.Status.valid() {
			return PiStatus{}, refused
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			return PiStatus{}, refused
		}
		return response.Status, nil
	}
	return observer
}
