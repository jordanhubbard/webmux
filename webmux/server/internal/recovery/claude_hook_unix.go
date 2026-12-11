//go:build darwin || linux

package recovery

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func newClaudeObserver(version string, args []string) *claudeObserver {
	if !claudeHookEligible(version, args) {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		return nil
	}
	directory, err := os.MkdirTemp("/tmp", "wm-claude-")
	if err != nil {
		return nil
	}
	cleanup := func() { _ = os.RemoveAll(directory) }
	endpoint := filepath.Join(directory, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		cleanup()
		return nil
	}
	if os.Chmod(endpoint, 0600) != nil {
		listener.Close()
		cleanup()
		return nil
	}
	token, err := NewInstance()
	if err != nil {
		listener.Close()
		cleanup()
		return nil
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'" }
	command := quote(self) + " --recovery-claude-hook " + quote(endpoint) + " " + quote(token)
	handler := []map[string]any{{"type": "command", "command": command, "timeout": 2}}
	hooks := map[string]any{"SessionStart": []map[string]any{{"hooks": handler}}}
	if release, _, _ := strings.Cut(version, " "); release == claudeTaskObservationVersion {
		hooks["UserPromptSubmit"] = []map[string]any{{"hooks": handler}}
		hooks["Interrupt"] = []map[string]any{{"matcher": "user", "hooks": handler}}
	}
	settings, _ := json.Marshal(map[string]any{"hooks": hooks})
	o := &claudeObserver{settings: string(settings), endpoint: endpoint, token: token, observations: make(chan claudeSessionObservation, 8)}
	done := make(chan struct{})
	var start, stop sync.Once
	o.start = func(pid int) {
		start.Do(func() {
			go func() {
				defer close(done)
				var binding claudeSessionObservation
				for {
					conn, err := listener.AcceptUnix()
					if err != nil {
						return
					}
					func() {
						defer conn.Close()
						_ = conn.SetDeadline(time.Now().Add(time.Second))
						var message claudeHookMessage
						if json.NewDecoder(io.LimitReader(conn, 32<<10)).Decode(&message) != nil || subtle.ConstantTimeCompare([]byte(message.Token), []byte(token)) != 1 || !message.Observation.valid() {
							return
						}
						peer, err := claudeHookPeerPID(conn)
						if err != nil || !nativeProcessDescendant(peer, pid) {
							return
						}
						observation := message.Observation
						if observation.Event == "SessionStart" {
							select {
							case o.observations <- observation:
								binding = observation
								_, _ = conn.Write([]byte{1})
							default:
								binding = claudeSessionObservation{}
							}
							return
						}
						if o.recordTurn != nil && observation.SessionID == binding.SessionID &&
							observation.Cwd == binding.Cwd && observation.Transcript == binding.Transcript &&
							o.recordTurn(observation) {
							_, _ = conn.Write([]byte{1})
						}
					}()
				}
			}()
		})
	}
	o.close = func() { stop.Do(func() { listener.Close(); o.start(0); <-done; cleanup() }) }
	return o
}
