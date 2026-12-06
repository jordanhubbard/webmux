package httpapi

import (
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strconv"
)

func (s *Server) registerSessionLogs(mux *router) {
	mux.Handle("GET /api/session-logs/{id}", s.protected(false, s.sessionLogs))
	mux.Handle("GET /api/session-logs/{id}/{log}", s.protected(false, s.sessionLog))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/sessions/{id}/logs", s.sessionAccessInbound(s.scopedSessionLogs, "terminal.observe", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/sessions/{id}/logs/{log}", s.sessionAccessInbound(s.scopedSessionLogs, "terminal.observe", true))
}
func (s *Server) scopedSessionLogs(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") != "webmux" {
		writeError(w, 404, "runtime_not_found")
		return
	}
	if !s.sessionAccessCurrent(r, r.Context().Value(federationContextKey{}).(serverGrant)) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	if r.PathValue("log") == "" {
		s.sessionLogs(w, r, owner)
	} else {
		s.sessionLog(w, r, owner)
	}
}
func (s *Server) sessionLogs(w http.ResponseWriter, r *http.Request, owner string) {
	limit := 100
	for key, values := range r.URL.Query() {
		if (key != "after" && key != "limit") || len(values) != 1 {
			writeError(w, 400, "invalid_log_query")
			return
		}
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 1 || n > 100 {
			writeError(w, 400, "invalid_log_limit")
			return
		}
		limit = n
	}
	result, err := s.sessions.Logs(owner, r.PathValue("id"), r.URL.Query().Get("after"), limit)
	if err != nil {
		s.sessionError(w, err, "Could not inspect session logs")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}
func (s *Server) sessionLog(w http.ResponseWriter, r *http.Request, owner string) {
	if _, err := s.sessions.Get(owner, r.PathValue("id")); err != nil {
		s.sessionError(w, err, "Session not found")
		return
	}
	q := r.URL.Query()
	for key, values := range q {
		if (key != "offset" && key != "limit" && key != "download") || len(values) != 1 {
			writeError(w, 400, "invalid_log_query")
			return
		}
	}
	offset, limit := int64(0), int64(65536)
	for _, item := range []struct {
		key    string
		target *int64
	}{{"offset", &offset}, {"limit", &limit}} {
		if q.Has(item.key) {
			n, e := strconv.ParseInt(q.Get(item.key), 10, 64)
			if e != nil || n < 0 {
				writeError(w, 400, "invalid_log_range")
				return
			}
			*item.target = n
		}
	}
	if limit < 1 || limit > 1<<20 || q.Has("download") && q.Get("download") != "1" || q.Has("download") && (q.Has("offset") || q.Has("limit")) {
		writeError(w, 400, "invalid_log_range")
		return
	}
	f, err := s.sessions.OpenLog(owner, r.PathValue("id"), r.PathValue("log"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			writeError(w, 404, "log_not_found")
		} else if errors.Is(err, fs.ErrPermission) {
			writeError(w, 403, "log_unreadable")
		} else {
			writeError(w, 500, "log_unavailable")
		}
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeError(w, 500, "log_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if q.Get("download") == "1" {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="transcript.log"`)
		// Freeze the length so downloading an actively appended file terminates.
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		_, _ = io.CopyN(w, f, info.Size())
		return
	}
	if offset > info.Size() {
		writeError(w, 416, "log_offset_beyond_end")
		return
	}
	data, err := io.ReadAll(io.NewSectionReader(f, offset, min(limit, info.Size()-offset)))
	if err != nil {
		writeError(w, 500, "log_unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"name": info.Name(), "size": info.Size(), "offset": offset, "next_offset": offset + int64(len(data)), "eof": offset+int64(len(data)) >= info.Size(), "encoding": "base64", "data": base64.StdEncoding.EncodeToString(data)})
}
