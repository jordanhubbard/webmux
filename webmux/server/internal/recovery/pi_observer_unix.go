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
	path := filepath.Join(directory, "observer.mts")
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
	observer.control = func(pid int, q piControlRequest, permit func() error) (piControlResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		refused := errors.New("fresh native Pi observation unavailable")
		if closed || pid <= 1 {
			return piControlResponse{}, refused
		}
		connection, err := net.DialTimeout("unix", endpoint, 750*time.Millisecond)
		if err != nil {
			return piControlResponse{}, refused
		}
		conn := connection.(*net.UnixConn)
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(750 * time.Millisecond))
		// Authenticate the native listener before disclosing the scoped token.
		peer, err := unixSocketPeerPID(conn)
		if err != nil || peer != pid {
			return piControlResponse{}, refused
		}
		nonce, err := NewInstance()
		if err != nil {
			return piControlResponse{}, err
		}
		q.Token, q.Nonce = token, nonce
		if permit != nil && permit() != nil {
			return piControlResponse{}, ErrPiNotDispatched
		}
		raw, _ := json.Marshal(q)
		n, writeErr := conn.Write(append(raw, '\n'))
		if writeErr != nil || n != len(raw)+1 {
			if n == 0 {
				return piControlResponse{}, ErrPiNotDispatched
			}
			return piControlResponse{}, ErrPiDeliveryUnknown
		}
		var response piControlResponse
		decoder := json.NewDecoder(io.LimitReader(conn, 16<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&response) != nil || response.Nonce != nonce {
			return piControlResponse{}, ErrPiDeliveryUnknown
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			return piControlResponse{}, ErrPiDeliveryUnknown
		}
		fields := 0
		for _, present := range []bool{response.Status != nil, response.Receipt != nil, response.Refused, response.Uncertain} {
			if present {
				fields++
			}
		}
		if fields > 1 {
			return piControlResponse{}, ErrPiDeliveryUnknown
		}
		return response, nil
	}
	observer.read = func(pid int) (PiStatus, error) {
		response, err := observer.control(pid, piControlRequest{Operation: "status"}, nil)
		if err != nil {
			return PiStatus{}, err
		}
		if response.Status == nil || !response.Status.valid() || response.Receipt != nil || response.Refused || response.Uncertain {
			return PiStatus{}, errors.New("fresh native Pi observation unavailable")
		}
		return *response.Status, nil
	}

	return observer
}
