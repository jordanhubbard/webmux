//go:build darwin || linux

package coordinationclient

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// These requests change the conversation available to this TUI. Ignore native
// notifications and other viewers' activity. Accept only a response to this
// connection's latest selection request.
type codexViewerTracker struct {
	mu        sync.Mutex
	directory string
	publish   func(CodexViewerSelection)
	pending   string
	target    string
	selected  CodexViewerSelection
}

func (s *codexViewerTracker) request(raw []byte) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ThreadID string          `json:"threadId"`
			History  json.RawMessage `json:"history"`
			Path     string          `json:"path"`
		} `json:"params"`
	}
	if json.Unmarshal(raw, &req) != nil {
		return
	}
	switch req.Method {
	case "thread/start", "thread/resume", "thread/fork", "thread/unsubscribe", "thread/archive", "thread/delete":
	default:
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch req.Method {
	case "thread/unsubscribe", "thread/archive", "thread/delete":
		if req.Params.ThreadID != "" && req.Params.ThreadID == s.target {
			s.pending, s.target = "", ""
		}
		if req.Params.ThreadID != "" && req.Params.ThreadID == s.selected.ThreadID {
			s.selected = CodexViewerSelection{}
			s.publish(s.selected)
		}
		return
	}
	s.publish(CodexViewerSelection{})
	id := string(req.ID)
	stale := s.pending == id
	s.pending, s.target = "", ""
	if stale || id == "" || id == "null" || len(id) > 256 {
		s.selected = CodexViewerSelection{}
		return
	}
	switch req.Method {
	case "thread/start":
		s.pending = id
	case "thread/resume":
		if workerbinding.ValidThread(req.Params.ThreadID) && req.Params.Path == "" &&
			(len(req.Params.History) == 0 || string(req.Params.History) == "null") {
			s.pending, s.target = id, req.Params.ThreadID
		}
	case "thread/fork":
		if workerbinding.ValidThread(req.Params.ThreadID) {
			s.pending = id
		}
	}
	if s.pending == "" {
		s.selected = CodexViewerSelection{}
	}
}

func (s *codexViewerTracker) response(raw []byte) {
	var response struct {
		ID     json.RawMessage `json:"id"`
		Error  json.RawMessage `json:"error"`
		Result struct {
			Thread struct {
				ID, Cwd, Path string
				Ephemeral     bool
			} `json:"thread"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &response) != nil || len(response.ID) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if string(response.ID) != s.pending {
		return
	}
	target := s.target
	s.pending, s.target = "", ""
	thread := response.Result.Thread
	if len(response.Error) != 0 || !workerbinding.ValidThread(thread.ID) ||
		(target != "" && target != thread.ID) || !sameViewerDirectory(s.directory, thread.Cwd) {
		s.selected = CodexViewerSelection{}
		return
	}
	// The TUI also creates auxiliary ephemeral threads for internal work.
	// These threads never own a rollout and must not replace the last visible
	// persisted conversation.
	if !thread.Ephemeral {
		s.selected = CodexViewerSelection{ThreadID: thread.ID, Path: thread.Path}
	}
	s.publish(s.selected)
}

func (s *codexViewerTracker) disconnect() {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := CodexViewerSelection{Disconnected: true}
	if s.pending == "" {
		current.ThreadID, current.Path = s.selected.ThreadID, s.selected.Path
	}
	s.publish(current)
}

func sameViewerDirectory(expected, reported string) bool {
	if !filepath.IsAbs(reported) {
		return false
	}
	if expected == reported {
		return true
	}
	a, err := os.Stat(expected)
	if err != nil {
		return false
	}
	b, err := os.Stat(reported)
	return err == nil && a.IsDir() && b.IsDir() && os.SameFile(a, b)
}
