package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

var ErrWorkSourceUnavailable = errors.New("live CLI invocation evidence is unavailable; use the current WebMux CLI helper and wait for native session identification; existing work is preserved")

type WorkSource struct {
	Invocation    string
	Runtime       string
	NativeSession string
	Session       Session
	Instance      string
	BrokerRun     uint64
	ObservedAt    time.Time
}

// ObserveWorkSource binds an availability/report to the actual foreground CLI,
// not the lifetime of its terminal tab. A child-owned authenticated challenge supplies
// its CWD and unique invocation, independently of optional capture or task parsing.
// A source read never creates/resumes a process or changes recovery policy.
func (b *Broker) ObserveWorkSource(parent context.Context, owner, id, expectedInstance string) (WorkSource, error) {
	return b.ObserveBoundWorkSource(parent, owner, id, expectedInstance, "", nil)
}

// WorkSourceBinder is an internal native-owner adapter, never a caller-supplied
// proof. The broker authenticates the source key before calling it and verifies
// the returned signature itself, then challenges the same live source again.
type WorkSourceBinder func(context.Context, recovery.WorkSourceSnapshot, string) (workerbinding.Proof, error)

// ObserveBoundWorkSource uses an incoming thread only as a lookup hint. A signed
// binding identifies a registered MCP conversation, never the selected TUI pane.
func (b *Broker) ObserveBoundWorkSource(parent context.Context, owner, id, expectedInstance, candidate string, bind WorkSourceBinder) (WorkSource, error) {
	if len(expectedInstance) != 32 {
		return WorkSource{}, ErrWorkSourceUnavailable
	}
	if _, err := hex.DecodeString(expectedInstance); err != nil {
		return WorkSource{}, ErrWorkSourceUnavailable
	}
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return WorkSource{}, err
	}
	if b.closed || e.run == nil || e.value.State != "connected" || (e.value.Transport != "local" && e.value.Transport != "exec") || e.value.HasSavedFields() || e.value.RecoveryKey == "" {
		b.mu.Unlock()
		return WorkSource{}, ErrWorkSourceUnavailable
	}
	priorCwd := e.value.ExecCwd
	var priorActivity *CoordinationObservation
	if e.value.CoordinationActivity != nil {
		copy := *e.value.CoordinationActivity
		priorActivity = &copy
	}
	run, generation, key := e.run, e.generation, e.value.RecoveryKey
	controller, ok := run.process.(recoveryController)
	b.mu.Unlock()
	if !ok {
		return WorkSource{}, ErrWorkSourceUnavailable
	}
	read := func() (recovery.WorkSourceSnapshot, error) {
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		defer cancel()
		response := controller.RecoveryRPC(ctx, recovery.RPCRequest{Operation: "work-source", WorkerInstance: expectedInstance})
		native := response.WorkSource
		if ctx.Err() != nil || response.Protocol != 1 || response.Error != "" || native == nil || native.Instance != expectedInstance || !recovery.VerifyWorkSourceSnapshot(*native, key) {
			return recovery.WorkSourceSnapshot{}, ErrWorkSourceUnavailable
		}
		return *native, nil
	}
	native, err := read()
	if err != nil {
		return WorkSource{}, err
	}
	resolved := native.NativeSession
	strong := recovery.ValidNativeID(native.CLI, resolved) && (native.NativeEvidence == "process-state" || native.NativeEvidence == "native-selection" || native.NativeEvidence == "native-hook")
	if native.MCPPublicKey != "" {
		if bind == nil || !workerbinding.ValidThread(candidate) {
			return WorkSource{}, ErrWorkSourceUnavailable
		}
		nonce, e := recovery.NewInstance()
		if e != nil {
			return WorkSource{}, ErrWorkSourceUnavailable
		}
		proof, e := bind(parent, native, nonce)
		if e != nil || !workerbinding.Verify(native.MCPPublicKey, expectedInstance, nonce, candidate, proof) {
			return WorkSource{}, ErrWorkSourceUnavailable
		}
		after, e := read()
		if e != nil || after.Instance != native.Instance || after.CLI != native.CLI || after.Version != native.Version || after.Directory != native.Directory || after.MCPPublicKey != native.MCPPublicKey || after.Nonce == native.Nonce || after.ObservedAt.Before(native.ObservedAt) {
			return WorkSource{}, ErrWorkSourceUnavailable
		}
		native, resolved = after, candidate
	} else if !strong || candidate != "" && candidate != resolved {
		return WorkSource{}, ErrWorkSourceUnavailable
	}
	if parent.Err() != nil {
		return WorkSource{}, ErrWorkSourceUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	current, err := b.ownedLocked(owner, id)
	if err != nil || b.closed || current != e || e.run != run || e.generation != generation || e.value.RecoveryKey != key || (e.value.State != "connected" || e.value.ExecCwd != priorCwd || !reflect.DeepEqual(e.value.CoordinationActivity, priorActivity)) {
		return WorkSource{}, ErrRecoveryConflict
	}
	// Publish only if the source routing stayed unchanged during the RPC.
	// Admission separately checks the observed broker run.
	activity := CoordinationObservation{Directory: native.Directory, CLI: native.CLI, Version: native.Version}
	if e.value.CoordinationActivity != nil {
		activity = *e.value.CoordinationActivity
		activity.Directory = native.Directory
		activity.CLI = native.CLI
		activity.Version = native.Version
	}
	e.value.CoordinationActivity = &activity
	value := e.value.clone()
	value.CoordinationActivity = &activity
	value.CoordinationRun = run.generation
	value.CoordinationLive = true
	instance := sha256.Sum256([]byte(key + "\x00" + native.Instance + "\x00" + native.CLI + "\x00" + resolved))
	return WorkSource{Invocation: native.Instance, Runtime: native.CLI, NativeSession: resolved, Session: value, Instance: hex.EncodeToString(instance[:]), BrokerRun: run.generation, ObservedAt: native.ObservedAt}, nil
}
