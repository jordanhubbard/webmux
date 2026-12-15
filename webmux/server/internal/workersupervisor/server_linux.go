//go:build linux

package workersupervisor

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"golang.org/x/sys/unix"
)

type lifetime interface {
	Identity() executiondomain.Identity
	Freeze(context.Context) error
	CheckFrozen() error
	Stop(context.Context) (executiondomain.StopReceipt, error)
	Close() error
}

type supervisor struct {
	input            *nativeInputProxy
	mu               sync.Mutex
	ctx              context.Context
	directory        string
	root             *os.Root
	token            string
	reviewDiscardSHA string
	reviewOwner      *os.File
	domain           lifetime
	state            State
	dirty            bool
	stopIssued       bool
	pending          *executiondomain.StopReceipt
	save             func(State) error
	done             chan struct{}
	finish           sync.Once
}

type peerKey struct{}

func address(id string) string { return fmt.Sprintf("@webmux-supervisor-%d-%s", os.Geteuid(), id) }

func sameUID(conn net.Conn) bool {
	local, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := local.SyscallConn()
	if err != nil {
		return false
	}
	valid := false
	if err = raw.Control(func(fd uintptr) {
		peer, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		valid = e == nil && peer != nil && peer.Uid == uint32(os.Geteuid())
	}); err != nil {
		return false
	}
	return valid
}

func (s *supervisor) persist() error {
	s.dirty = true
	if err := s.save(s.state); err != nil {
		return ErrRetained
	}
	s.dirty = false
	return nil
}

func (s *supervisor) snapshot() (State, error) {
	if s.pending != nil {
		// Reconcile only a failed receipt write. The native stop is never sent
		// again, even if persistence failed after the kernel proof was obtained.
		s.state.Receipt = s.pending
		s.state.Phase = "stopped"
	}
	if s.dirty || s.pending != nil {
		if err := s.persist(); err != nil {
			return State{}, err
		}
		s.pending = nil
	}
	if s.state.Phase == "frozen" || s.state.Phase == "sealed" {
		if s.domain.CheckFrozen() != nil {
			return State{}, ErrRetained
		}
	}
	return s.state, nil
}

func (s *supervisor) operation(action string, in request) (State, error) {
	if !in.Binding.valid() {
		return State{}, ErrInvalid
	}
	if s.state.Binding != nil && *s.state.Binding != in.Binding {
		return State{}, ErrRetained
	}
	if s.dirty {
		if _, err := s.snapshot(); err != nil {
			return State{}, err
		}
	}
	ctx, cancel := context.WithTimeout(s.ctx, 12*time.Second)
	defer cancel()
	switch action {
	case "fence-input":
		if in.Checkpoint != "" || in.Accounting != "" {
			return State{}, ErrInvalid
		}
		if s.input == nil || !s.state.InputProxy {
			return State{}, ErrRetained
		}
		if s.state.InputDrained {
			return s.snapshot()
		}
		if s.state.Phase != "running" {
			return State{}, ErrRetained
		}
		binding := in.Binding
		s.state.Binding = &binding
		s.state.InputFenced = true
		// Persist intent before positively acknowledging the gate. A failed write
		// still closes admission in memory and cannot grant a checkpoint boundary.
		if err := s.persist(); err != nil {
			_ = s.input.Fence(ctx)
			return State{}, err
		}
		if err := s.input.Fence(ctx); err != nil {
			return State{}, err
		}
		s.state.InputDrained = true
		if err := s.persist(); err != nil {
			return State{}, err
		}
		return s.snapshot()
	case "freeze":
		if s.state.InputProxy && (!s.state.InputFenced || !s.state.InputDrained) {
			return State{}, ErrRetained
		}
		if in.Checkpoint != "" || in.Accounting != "" {
			return State{}, ErrInvalid
		}
		if s.state.Phase == "frozen" || s.state.Phase == "sealed" {
			return s.snapshot()
		}
		if s.state.Phase != "running" && s.state.Phase != "freeze-pending" && s.state.Phase != "freeze-uncertain" {
			return State{}, ErrRetained
		}
		binding := in.Binding
		s.state.Binding = &binding
		s.state.Phase = "freeze-pending"
		if err := s.persist(); err != nil {
			return State{}, err
		}
		if err := s.domain.Freeze(ctx); err != nil {
			s.state.Phase = "freeze-uncertain"
			_ = s.persist()
			return State{}, ErrRetained
		}
		s.state.Phase = "frozen"
		if err := s.persist(); err != nil {
			return State{}, err
		}
		return s.snapshot()
	case "seal":
		if !hexadecimal(in.Checkpoint, 32) || !hexadecimal(in.Accounting, 32) || s.state.Binding == nil {
			return State{}, ErrInvalid
		}
		if s.state.Phase == "sealed" {
			if s.state.Checkpoint != in.Checkpoint || s.state.Accounting != in.Accounting {
				return State{}, ErrRetained
			}
			return s.snapshot()
		}
		if s.state.Phase != "frozen" || s.domain.CheckFrozen() != nil {
			return State{}, ErrRetained
		}
		// The supervisor independently reads the immutable, owner-private
		// capsule named by digest. Caller-provided digests alone cannot seal it.
		sum, err := archiveSHA(s.root, in.Checkpoint, in.Binding, in.Accounting)
		if err != nil || sum != in.Checkpoint || s.domain.CheckFrozen() != nil {
			return State{}, ErrRetained
		}
		s.state.Checkpoint, s.state.Accounting, s.state.Phase = in.Checkpoint, in.Accounting, "sealed"
		if err = s.persist(); err != nil {
			return State{}, err
		}
		return s.snapshot()
	case "stop":
		if s.state.Binding == nil || in.Checkpoint != s.state.Checkpoint || in.Accounting != s.state.Accounting || !hexadecimal(in.Checkpoint, 32) {
			return State{}, ErrRetained
		}
		if s.state.Phase == "stopped" {
			return s.snapshot()
		}
		if s.stopIssued || (s.state.Phase != "sealed" && s.state.Phase != "stop-pending") {
			return State{}, ErrRetained
		}
		if s.domain.CheckFrozen() != nil {
			return State{}, ErrRetained
		}
		if sum, err := archiveSHA(s.root, in.Checkpoint, in.Binding, in.Accounting); err != nil || sum != in.Checkpoint {
			return State{}, ErrRetained
		}
		s.state.Phase = "stop-pending"
		if err := s.persist(); err != nil {
			return State{}, err
		}
		s.stopIssued = true
		receipt, err := s.domain.Stop(ctx)
		if err != nil || !receipt.Frozen || receipt.Source != s.state.Domain {
			s.state.Phase = "stop-uncertain"
			_ = s.persist()
			return State{}, ErrRetained
		}
		s.pending = &receipt
		s.state.Receipt = &receipt
		s.state.Phase = "stopped"
		if err = s.persist(); err != nil {
			return State{}, err
		}
		s.pending = nil
		return s.snapshot()
	default:
		return State{}, ErrInvalid
	}
}

func (s *supervisor) discardReview(key string) (State, error) {
	digest := sha256.Sum256([]byte(key))
	if !hexadecimal(key, 16) || subtle.ConstantTimeCompare([]byte(s.reviewDiscardSHA), []byte(hex.EncodeToString(digest[:]))) != 1 {
		return State{}, ErrInvalid
	}
	return s.discardUnpublishedReview()
}

func (s *supervisor) discardUnpublishedReview() (State, error) {
	if s.state.Phase == "review-discarded" {
		return s.snapshot()
	}
	if s.reviewOwner == nil || s.dirty || s.stopIssued || s.state.Phase != "running" || s.state.Binding != nil || s.state.InputFenced || s.state.Receipt != nil {
		return State{}, ErrRetained
	}
	info, err := s.reviewOwner.Stat()
	if err != nil || info.Size() != 0 {
		return State{}, ErrRetained
	}
	s.state.Phase = "review-discard-pending"
	if err := s.persist(); err != nil {
		return State{}, err
	}
	s.stopIssued = true
	ctx, cancel := context.WithTimeout(s.ctx, 12*time.Second)
	defer cancel()
	receipt, err := s.domain.Stop(ctx)
	if err != nil || receipt.Source != s.state.Domain || receipt.VerifiedAt.IsZero() {
		s.state.Phase = "review-discard-uncertain"
		_ = s.persist()
		return State{}, ErrRetained
	}
	s.state.Receipt = &receipt
	s.state.Phase = "review-discarded"
	if err := s.persist(); err != nil {
		return State{}, err
	}
	return s.state, nil
}

// checkReviewOwner stops checking after acquiring the controller's lock. The
// same descriptor then distinguishes a provisional review from publication.
func (s *supervisor) checkReviewOwner() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := unix.Flock(int(s.reviewOwner.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
		return false
	}
	if err == nil {
		if state, err := s.discardUnpublishedReview(); err == nil && state.Phase == "review-discarded" {
			s.finish.Do(func() { close(s.done) })
		}
	}
	_ = s.reviewOwner.Close()
	s.reviewOwner = nil
	return true
}

func (s *supervisor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	values := r.Header.Values("Authorization")
	if r.Context().Value(peerKey{}) != true || len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte("Bearer "+s.token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "invalid request", 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var state State
	var err error
	if r.Method == "GET" && r.URL.Path == "/v1/state" {
		state, err = s.snapshot()
	} else if r.Method == "GET" && r.URL.Path == "/v1/worker-exited" {
		state, err = s.workerExited(r.Context())
	} else if r.Method == "POST" && r.URL.Path == "/v1/discard-review" {
		var input reviewDiscardRequest
		raw, readErr := io.ReadAll(io.LimitReader(r.Body, 1025))
		if readErr != nil || len(raw) > 1024 || decode(raw, &input) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		state, err = s.discardReview(input.Key)
	} else if r.Method == "POST" {
		in := request{}
		raw, readErr := io.ReadAll(io.LimitReader(r.Body, (16<<10)+1))
		if readErr != nil || len(raw) > 16<<10 || decodeRequest(raw, &in) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		switch r.URL.Path {
		case "/v1/fence-input":
			state, err = s.operation("fence-input", in)
		case "/v1/freeze":
			state, err = s.operation("freeze", in)
		case "/v1/seal":
			state, err = s.operation("seal", in)
		case "/v1/stop":
			state, err = s.operation("stop", in)
		default:
			http.Error(w, "unknown operation", 404)
			return
		}
	} else {
		http.Error(w, "unknown operation", 404)
		return
	}
	if err != nil {
		status := 409
		if errors.Is(err, ErrInvalid) {
			status = 400
		}
		http.Error(w, "operation retained; reconcile state", status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
	if state.Phase == "stopped" || state.Phase == "review-discarded" {
		s.finish.Do(func() { close(s.done) })
	}
}

func (s *supervisor) workerExited(ctx context.Context) (State, error) {
	if s.dirty || s.stopIssued || s.state.Phase != "running" || s.state.Binding != nil || s.state.InputFenced || s.state.Receipt != nil {
		return State{}, ErrRetained
	}
	domain, ok := s.domain.(interface{ VerifyExited(context.Context) error })
	if !ok || domain.VerifyExited(ctx) != nil {
		return State{}, ErrRetained
	}
	return s.state, nil
}

// Run is an independent service entry point. The started marker is exclusive:
// restarting a dead supervisor cannot relaunch execution or reconstruct its
// original cgroup witness. HTTP request cancellation cannot cancel a committed
// freeze/stop; these operations use the supervisor's own lifetime context.
func Run(ctx context.Context, args []string) error {
	if len(args) != 1 || privateDirectory(args[0]) != nil {
		return ErrInvalid
	}
	directory := args[0]
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	var config launch
	if readPrivate(root, "launch.json", &config) != nil || config.Contract != Contract || !hexadecimal(config.ID, 16) || !hexadecimal(config.Token, 32) || !hexadecimal(config.SHA256, 32) || len(config.Spec.Command) == 0 || !filepath.IsAbs(config.Spec.Command[0]) {
		return ErrInvalid
	}
	if config.InputSocket != "" && (!validInputSocket(config.InputSocket) || nativeTarget(config.Spec) == "" || config.InputSocket == nativeTarget(config.Spec)) {
		return ErrInvalid
	}
	if config.ReviewDiscardSHA != "" && (!hexadecimal(config.ReviewDiscardSHA, 32) || config.InputSocket == "") {
		return ErrInvalid
	}
	var reviewOwner *os.File
	if config.ReviewDiscardSHA != "" {
		reviewOwner, err = observeReviewLifetime(root)
		if err != nil {
			return err
		}
		defer reviewOwner.Close()
	}
	if err = exclusive(directory, "started", []byte(config.ID)); err != nil {
		return ErrRetained
	}
	state := State{Contract: Contract, ID: config.ID, Phase: "launch-pending"}
	if err = writeState(directory, state); err != nil {
		return err
	}
	sum, err := executableSHA(config.Spec.Command[0])
	if err != nil || sum != config.SHA256 {
		return ErrInvalid
	}
	domain, err := executiondomain.Launch(ctx, config.Spec)
	if domain != nil {
		defer domain.Close()
		state.Domain = domain.Identity()
	}
	if err != nil {
		state.Phase = "launch-uncertain"
		_ = writeState(directory, state)
		return ErrRetained
	}
	state.InputProxy = config.InputSocket != ""
	state.Phase = "running"
	if err = writeState(directory, state); err != nil {
		return err
	}
	listener, err := net.Listen("unix", address(config.ID))
	if err != nil {
		return err
	}
	defer listener.Close()
	s := &supervisor{ctx: ctx, directory: directory, root: root, token: config.Token, reviewDiscardSHA: config.ReviewDiscardSHA, reviewOwner: reviewOwner, domain: domain, state: state, done: make(chan struct{}), save: func(state State) error { return writeState(directory, state) }}
	if config.InputSocket != "" {
		inputListener, err := net.Listen("unix", config.InputSocket)
		if err != nil {
			return err
		}
		defer func() { _ = inputListener.Close(); _ = os.Remove(filepath.Dir(config.InputSocket)) }()
		if err = os.Chmod(config.InputSocket, 0600); err != nil {
			return err
		}
		s.input = newNativeInputProxy(nativeTarget(config.Spec), state.Domain.Group)
		inputServer := &http.Server{Handler: s.input, ReadHeaderTimeout: time.Second, MaxHeaderBytes: 8192, ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, peerKey{}, sameUID(conn))
		}}
		defer inputServer.Close()
		defer s.input.Close()
		go inputServer.Serve(inputListener)
	}
	server := &http.Server{Handler: s, ReadHeaderTimeout: time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 20 * time.Second, MaxHeaderBytes: 8192, ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
		return context.WithValue(ctx, peerKey{}, sameUID(conn))
	}}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	var reviewTicker *time.Ticker
	var reviewTick <-chan time.Time
	if reviewOwner != nil {
		reviewTicker = time.NewTicker(100 * time.Millisecond)
		defer reviewTicker.Stop()
		reviewTick = reviewTicker.C
	}
serve:
	for {
		select {
		case <-ctx.Done():
			break serve
		case <-s.done:
			break serve
		case <-reviewTick:
			if s.checkReviewOwner() {
				reviewTicker.Stop()
				reviewTick = nil
			}
		case err := <-served:
			if !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return server.Shutdown(shutdown)
}
