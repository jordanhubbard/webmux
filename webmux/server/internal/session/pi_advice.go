package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

type PiWorkSource struct {
	Session   Session
	Native    recovery.WorkSourceSnapshot
	Instance  string
	BrokerRun uint64
}

// ObservePiSources is an owner-scoped, read-only provider challenge. Missing or
// partial inventory never establishes that work stopped or allows replacement.
func (b *Broker) ObservePiSources(parent context.Context, owner, id string) ([]PiWorkSource, bool, error) {
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return nil, true, err
	}
	if b.closed || e.run == nil || e.value.State != "connected" || (e.value.Transport != "local" && e.value.Transport != "exec") || e.value.HasSavedFields() || e.value.RecoveryKey == "" {
		b.mu.Unlock()
		return nil, true, ErrWorkSourceUnavailable
	}
	run, generation, key := e.run, e.generation, e.value.RecoveryKey
	controller, ok := run.process.(recoveryController)
	b.mu.Unlock()
	if !ok {
		return nil, true, ErrWorkSourceUnavailable
	}
	ctx, stop := context.WithTimeout(parent, 4*time.Second)
	defer stop()
	r := controller.RecoveryRPC(ctx, recovery.RPCRequest{Operation: "pi-sources-v1"})
	if ctx.Err() != nil || r.Protocol != 1 || r.Error != "" || len(r.PiSources) > 16 {
		return nil, true, ErrWorkSourceUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	current, err := b.ownedLocked(owner, id)
	if err != nil || b.closed || current != e || e.run != run || e.generation != generation || e.value.RecoveryKey != key || e.value.State != "connected" {
		return nil, true, ErrRecoveryConflict
	}
	out := []PiWorkSource{}
	for _, native := range r.PiSources {
		if !recovery.VerifyWorkSourceSnapshot(native, key) || native.CLI != "pi" || native.Version != "0.84.2" || native.Pi == nil || native.NativeEvidence != "native-hook" {
			return nil, true, ErrWorkSourceUnavailable
		}
		identity := sha256.Sum256([]byte(key + "\x00" + native.Instance + "\x00pi\x00" + native.NativeSession + "\x00" + native.Pi.Generation))
		out = append(out, PiWorkSource{Session: e.value.clone(), Native: native, Instance: hex.EncodeToString(identity[:]), BrokerRun: run.generation})
	}
	return out, r.PiSourcesPartial, nil
}

func (b *Broker) PiAdvice(parent context.Context, owner string, source PiWorkSource, action recovery.PiAdviceAction, permit func() error) (recovery.PiAdviceReceipt, error) {
	if permit == nil || permit() != nil {
		return recovery.PiAdviceReceipt{}, recovery.ErrPiNotDispatched
	}
	b.mu.Lock()
	e, err := b.ownedLocked(owner, source.Session.ID)
	if err != nil || b.closed || e.run == nil || e.run.generation != source.BrokerRun || e.value.State != "connected" || e.value.CreatedAt != source.Session.CreatedAt || e.value.RecoveryKey == "" {
		b.mu.Unlock()
		return recovery.PiAdviceReceipt{}, recovery.ErrPiNotDispatched
	}
	key := e.value.RecoveryKey
	controller, ok := e.run.process.(recoveryController)
	b.mu.Unlock()
	if !ok || source.Native.Pi == nil || action.Permit.Binding.Invocation != source.Native.Instance || action.Expected.Session != source.Native.NativeSession || action.Expected.Generation != source.Native.Pi.Generation || action.Permit.Binding.Provider.Session != source.Session.ID {
		return recovery.PiAdviceReceipt{}, recovery.ErrPiNotDispatched
	}
	nonce, err := recovery.NewInstance()
	if err != nil {
		return recovery.PiAdviceReceipt{}, err
	}
	action.Nonce = nonce
	op := "pi-advice-v1"
	if action.Permit.Operation == "receipt" {
		op = "pi-readback-v1"
	}
	ctx, stop := context.WithTimeout(parent, 12*time.Second)
	defer stop()
	if permit() != nil {
		return recovery.PiAdviceReceipt{}, recovery.ErrPiNotDispatched
	}
	r := controller.RecoveryRPC(ctx, recovery.RPCRequest{Operation: op, WorkerInstance: source.Native.Instance, PiAction: &action})
	if r.Protocol != 1 || r.Error != "" || r.PiResult == nil || !recovery.VerifyPiActionResult(*r.PiResult, key, source.Session.ID, source.Native.Instance, nonce) {
		return recovery.PiAdviceReceipt{}, recovery.ErrPiDeliveryUnknown
	}
	if r.PiResult.NotDispatched && r.PiResult.Receipt == nil {
		return recovery.PiAdviceReceipt{}, recovery.ErrPiNotDispatched
	}
	if r.PiResult.NotDispatched || r.PiResult.Receipt == nil || !recovery.VerifyPiAdviceReceipt(*r.PiResult.Receipt, action.Expected, action.Permit.Command.Record, action.Text) {
		return recovery.PiAdviceReceipt{}, recovery.ErrPiDeliveryUnknown
	}
	return *r.PiResult.Receipt, nil
}
