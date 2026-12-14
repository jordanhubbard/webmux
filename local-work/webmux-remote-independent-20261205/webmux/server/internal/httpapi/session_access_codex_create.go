package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

var errCodexCreateAcknowledged = errors.New("codex_create_acknowledged_publication_unavailable")

type codexCreateCatalog interface {
	CreateIndependent(context.Context, string, string, func() error) (codexNativeThread, error)
}

func runtimeCreateTarget(v commonRuntime) protocol.RuntimeTarget {
	return protocol.RuntimeTarget{AuthorityID: v.AuthorityID, HostID: v.HostID, RuntimeID: v.RuntimeID, RuntimeIncarnation: v.RuntimeIncarnation, Owner: v.Owner}
}
func readCreateOperation(w http.ResponseWriter, r *http.Request) (protocol.CreateOperation, bool) {
	if r.URL.RawQuery != "" || !protocol.ValidOpaqueID(r.PathValue("runtime")) {
		writeError(w, 400, "invalid_operation")
		return protocol.CreateOperation{}, false
	}
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer control.SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		writeError(w, 413, "operation_body_unavailable_or_too_large")
		return protocol.CreateOperation{}, false
	}
	op, err := protocol.DecodeCreateOperation(raw)
	if err != nil || op.Target.RuntimeID != r.PathValue("runtime") {
		writeError(w, 400, "invalid_operation")
		return op, false
	}
	return op, true
}
func createReceipt(w http.ResponseWriter, status int, requestID string, target protocol.RuntimeTarget, record storage.OriginalAdmission) {
	receipt := map[string]any{"request_id": requestID, "operation": "session.create", "target": target, "disposition": record.Disposition}
	if record.NativeID != "" && record.NativeID != "pending:"+codexDigest([]string{record.Scope, record.RequestID}) && record.Disposition != "rejected" {
		receipt["id"] = record.NativeID
		receipt["native_acknowledged"] = true
	}
	writeJSON(w, status, map[string]any{"contract": protocol.Contract, "receipt": receipt})
}

type codexCreateContext struct {
	Operation protocol.CreateOperation `json:"operation"`
	Cwd       string                   `json:"cwd"`
}

func decodeCreateContext(record storage.OriginalAdmission) (codexCreateContext, error) {
	var value codexCreateContext
	if json.Unmarshal([]byte(record.Context), &value) != nil || !value.Operation.Target.Valid() || !protocol.ValidOpaqueID(value.Operation.RequestID) || !filepath.IsAbs(value.Cwd) || filepath.Clean(value.Cwd) != value.Cwd {
		return value, errCodexUnavailable
	}
	return value, nil
}

// A journal proves the original was consumed; current native private exclusions
// still govern publication of its newly-created ID. No read can create/replay it.
func (s *Server) publishCodexCreation(w http.ResponseWriter, status int, r *http.Request, owner string, g serverGrant, requestID string, target protocol.RuntimeTarget, record storage.OriginalAdmission) {
	if record.Disposition == "rejected" || record.NativeID == "" || record.NativeID == "pending:"+codexDigest([]string{record.Scope, record.RequestID}) {
		createReceipt(w, status, requestID, target, record)
		return
	}
	metadata, err := decodeCreateContext(record)
	v, e := s.commonCodexRuntime(r, owner, g)
	visible := err == nil && e == nil && runtimeCreateTarget(v.runtime).AuthorityID == target.AuthorityID && v.runtime.HostID == target.HostID && v.runtime.Owner == target.Owner
	if visible {
		thread, _, readErr := v.catalog.Read(r.Context(), owner, record.NativeID, s.codexAssertion(r, owner, g, v))
		visible = readErr == nil && thread.ID == record.NativeID && thread.Cwd == metadata.Cwd && s.sessionAccessCurrent(r, g)
	}
	if !visible {
		createReceipt(w, status, requestID, target, storage.OriginalAdmission{Disposition: "uncertain"})
		return
	}
	createReceipt(w, status, requestID, target, record)
}

// The workspace is allocated only inside the already-durable original callback.
// os.Root confines every operation, and explicit lstat rejects symlink aliases.
func independentCodexDirectory(inbox, key string) (string, func() error, error) {
	info, err := os.Lstat(inbox)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0700 {
		return "", nil, errCodexUnavailable
	}
	real, err := filepath.EvalSymlinks(inbox)
	if err != nil || real != inbox {
		return "", nil, errCodexUnavailable
	}
	root, err := os.OpenRoot(inbox)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return "", nil, errCodexUnavailable
	}
	if err = root.Mkdir(key, 0700); err != nil {
		return "", nil, err
	}
	current, err := os.Lstat(inbox)
	if err != nil || !os.SameFile(info, current) {
		return "", nil, errCodexUnavailable
	}
	child, err := root.Lstat(key)
	if err != nil || !child.IsDir() || child.Mode().Perm() != 0700 {
		return "", nil, errCodexUnavailable
	}
	cwd := filepath.Join(inbox, key)
	custody := func() error {
		parent, e := os.Lstat(inbox)
		if e != nil || !os.SameFile(info, parent) || parent.Mode() != info.Mode() {
			return errCodexUnavailable
		}
		current, e := os.Lstat(cwd)
		if e != nil || !os.SameFile(child, current) || current.Mode() != child.Mode() {
			return errCodexUnavailable
		}
		real, e := filepath.EvalSymlinks(inbox)
		if e != nil || real != inbox {
			return errCodexUnavailable
		}
		return nil
	}
	return cwd, custody, nil
}
func (s *Server) commonCodexCreate(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") != codexRuntimeID {
		writeError(w, 501, "operation_unsupported")
		return
	}
	op, ok := readCreateOperation(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	p, _, err := s.codexRuntimeProfile(owner)
	if err != nil || !p.AllowCreate {
		writeError(w, 501, "operation_unsupported")
		return
	}
	scope, err := s.codexOriginalScope(g)
	if err != nil {
		writeError(w, 503, "original_identity_unavailable")
		return
	}
	scope = codexDigest([]string{"session.create", scope})
	if prior, e := s.store.ReadOriginal(ctx, scope, op.RequestID); e == nil {
		if prior.Digest != codexDigest(op) {
			writeError(w, 409, "original_create_conflict")
			return
		}
		if !s.sessionAccessCurrent(r, g) {
			writeError(w, 403, "session_authority_changed")
			return
		}
		s.publishCodexCreation(w, 202, r, owner, g, op.RequestID, op.Target, prior)
		return
	} else if !errors.Is(e, storage.ErrOriginalNotFound) {
		writeError(w, 503, "original_receipt_unavailable")
		return
	}
	v, err := s.commonCodexRuntime(r, owner, g)
	if err != nil {
		writeError(w, 503, "codex_runtime_unavailable")
		return
	}
	creator, ok := v.catalog.(codexCreateCatalog)
	if !ok || !containsCapability(v.runtime.Capabilities, "session.create") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if op.Target != runtimeCreateTarget(v.runtime) {
		writeError(w, 409, "runtime_identity_changed")
		return
	}
	assert := s.codexAssertion(r, owner, g, v)
	cwd := filepath.Join(p.WorkInbox, codexDigest([]string{scope, op.RequestID}))
	encoded, _ := json.Marshal(codexCreateContext{Operation: op, Cwd: cwd})
	input := storage.OriginalAdmission{Scope: scope, RequestID: op.RequestID, Digest: codexDigest(op), NativeID: "pending:" + codexDigest([]string{scope, op.RequestID}), Context: string(encoded)}
	publishable := true
	record, err := s.store.AdmitOriginalResult(ctx, input, func() (string, error) {
		if assert() != nil {
			return "", storage.ErrOriginalRejected
		}
		cwd, custody, e := independentCodexDirectory(p.WorkInbox, codexDigest([]string{scope, op.RequestID}))
		if e != nil {
			return "", storage.ErrOriginalRejected
		}
		thread, e := creator.CreateIndependent(ctx, owner, cwd, func() error {
			if e := custody(); e != nil {
				return e
			}
			return assert()
		})
		if errors.Is(e, errCodexNotDispatched) {
			return "", storage.ErrOriginalRejected
		}
		if errors.Is(e, errCodexCreateAcknowledged) {
			publishable = false
			return thread.ID, nil
		}
		if e != nil {
			return "", e
		}
		return thread.ID, nil
	})
	if record.NativeID == "" {
		if errors.Is(err, storage.ErrOriginalConflict) {
			writeError(w, 409, "original_create_conflict")
		} else {
			writeError(w, 503, "original_admission_unavailable")
		}
		return
	}
	// Preserve a known native acknowledgment even when durable settlement failed.
	// Its original remains consumed; the caller must not resend creation.
	if !publishable || assert() != nil {
		// Only echo the caller's already-known destination. This is a consumed
		// original with unavailable publication, never a definitive unsent 403.
		createReceipt(w, 202, op.RequestID, op.Target, storage.OriginalAdmission{Disposition: "uncertain"})
		return
	}
	s.publishCodexCreation(w, 202, r, owner, g, op.RequestID, op.Target, record)
}
