package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// Optional native metadata adapter. No public request can choose a filesystem
// path, native RPC method or goal/turn identity to assert as its own evidence.
type codexTaskCatalog interface {
	Task(context.Context, string, codexNativeThread, func() error) (json.RawMessage, error)
}

type codexLoadedCatalog interface {
	Loaded(context.Context, string, func() error) (codexNativeInventory, error)
}

func (s *Server) commonNativeTask(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.requireCoordinator(w) {
		return
	}
	if r.PathValue("runtime") != codexRuntimeID || !protocol.ValidOpaqueID(r.PathValue("id")) || r.URL.RawQuery != "" {
		writeError(w, 400, "invalid_native_task_query")
		return
	}
	scope, release, err := s.coordinatorContext(r.Context())
	if err != nil {
		writeError(w, 409, "coordinator_disabled")
		return
	}
	defer release()
	ctx, stop := context.WithTimeout(scope, 8*time.Second)
	defer stop()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	view, err := s.commonCodexRuntime(r, owner, g)
	if err != nil {
		writeError(w, 503, "codex_runtime_unavailable")
		return
	}
	reader, ok := view.catalog.(codexTaskCatalog)
	if !ok {
		writeError(w, 501, "native_task_unsupported")
		return
	}
	assert := s.codexAssertion(r, owner, g, view)
	thread, revision, err := view.catalog.Read(ctx, owner, r.PathValue("id"), assert)
	if err != nil || revision != view.revision {
		writeError(w, 404, "session_not_found_or_unavailable")
		return
	}
	metadata, err := reader.Task(ctx, owner, thread, assert)
	if err != nil {
		writeError(w, 503, "native_task_unavailable")
		return
	}
	if assert() != nil || !s.coordinatorEnabled() {
		writeError(w, 409, "native_task_authority_changed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"contract": "webmux-native-task/v1", "runtime": view.runtime, "task": metadata})
}
