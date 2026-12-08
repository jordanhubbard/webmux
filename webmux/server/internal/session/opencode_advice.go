package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

type OpenCodeWorkSource struct {
	Session   Session
	Native    recovery.WorkSourceSnapshot
	Instance  string
	BrokerRun uint64
}

// ObserveOpenCodeSources is an owner-scoped, read-only provider challenge. Missing or
// partial inventory never establishes that work stopped or allows replacement.
func (b *Broker) ObserveOpenCodeSources(parent context.Context, owner, id string) ([]OpenCodeWorkSource, bool, error) {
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
	r := controller.RecoveryRPC(ctx, recovery.RPCRequest{Operation: "opencode-sources-v1"})
	if ctx.Err() != nil || r.Protocol != 1 || r.Error != "" || len(r.OpenCodeSources) > 16 {
		return nil, true, ErrWorkSourceUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	current, err := b.ownedLocked(owner, id)
	if err != nil || b.closed || current != e || e.run != run || e.generation != generation || e.value.RecoveryKey != key || e.value.State != "connected" {
		return nil, true, ErrRecoveryConflict
	}
	out := []OpenCodeWorkSource{}
	for _, native := range r.OpenCodeSources {
		if !recovery.VerifyWorkSourceSnapshot(native, key) || native.CLI != "opencode" || native.Version != "opencode v2.4.1" || native.OpenCode == nil || native.NativeEvidence != "native-api" {
			return nil, true, ErrWorkSourceUnavailable
		}
		identity := sha256.Sum256([]byte(key + "\x00" + native.Instance + "\x00opencode\x00" + native.NativeSession + "\x00" + native.OpenCode.Generation))
		out = append(out, OpenCodeWorkSource{Session: e.value.clone(), Native: native, Instance: hex.EncodeToString(identity[:]), BrokerRun: run.generation})
	}
	return out, r.OpenCodeSourcesPartial, nil
}

func (b *Broker) OpenCodeAdvice(parent context.Context, owner string, source OpenCodeWorkSource, action recovery.OpenCodeAdviceAction, permit func() error) (recovery.OpenCodeAdviceReceipt, error) {
	if permit == nil || permit() != nil {
		return recovery.OpenCodeAdviceReceipt{}, recovery.ErrOpenCodeNotDispatched
	}
	b.mu.Lock()
	e, err := b.ownedLocked(owner, source.Session.ID)
	if err != nil || b.closed || e.run == nil || e.run.generation != source.BrokerRun || e.value.State != "connected" || e.value.CreatedAt != source.Session.CreatedAt || e.value.RecoveryKey == "" {
		b.mu.Unlock()
		return recovery.OpenCodeAdviceReceipt{}, recovery.ErrOpenCodeNotDispatched
	}
	key := e.value.RecoveryKey
	controller, ok := e.run.process.(recoveryController)
	b.mu.Unlock()
	if !ok || source.Native.OpenCode == nil || action.Permit.Binding.Invocation != source.Native.Instance || action.Expected.Session != source.Native.NativeSession || action.Expected.Generation != source.Native.OpenCode.Generation || action.Permit.Binding.Provider.Session != source.Session.ID {
		return recovery.OpenCodeAdviceReceipt{}, recovery.ErrOpenCodeNotDispatched
	}
	nonce, err := recovery.NewInstance()
	if err != nil {
		return recovery.OpenCodeAdviceReceipt{}, err
	}
	action.Nonce = nonce
	op := "opencode-advice-v1"
	if action.Permit.Operation == "receipt" {
		op = "opencode-readback-v1"
	}
	ctx, stop := context.WithTimeout(parent, 12*time.Second)
	defer stop()
	if permit() != nil {
		return recovery.OpenCodeAdviceReceipt{}, recovery.ErrOpenCodeNotDispatched
	}
	r := controller.RecoveryRPC(ctx, recovery.RPCRequest{Operation: op, WorkerInstance: source.Native.Instance, OpenCodeAction: &action})
	if r.Protocol != 1 || r.Error != "" || r.OpenCodeResult == nil || !recovery.VerifyOpenCodeActionResult(*r.OpenCodeResult, key, source.Session.ID, source.Native.Instance, nonce) {
		return recovery.OpenCodeAdviceReceipt{}, recovery.ErrOpenCodeDeliveryUnknown
	}
	if r.OpenCodeResult.NotDispatched && r.OpenCodeResult.Receipt == nil {
		return recovery.OpenCodeAdviceReceipt{}, recovery.ErrOpenCodeNotDispatched
	}
	if r.OpenCodeResult.NotDispatched || r.OpenCodeResult.Receipt == nil || !recovery.VerifyOpenCodeAdviceReceipt(*r.OpenCodeResult.Receipt, action.Expected, action.Permit.Command.Record, action.Text) {
		return recovery.OpenCodeAdviceReceipt{}, recovery.ErrOpenCodeDeliveryUnknown
	}
	return *r.OpenCodeResult.Receipt, nil
}
