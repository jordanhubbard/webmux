package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// EvaluatorTarget is a fresh local native-pane binding, never inferred from
// output, titles or cached CLI reports. Unsupported transports fail closed.
type EvaluatorTarget struct {
	Selection string
	CLI       string
}

func evaluatorSelection(s Session, generation uint64, native externalTmuxSnapshot, pane string) string {
	v := fmt.Sprintf("%s|%d|%s|%s", externalSelection(s, native), generation, native.Identity, pane)
	hash := sha256.Sum256([]byte(v))
	return hex.EncodeToString(hash[:])
}
func (b *Broker) EvaluatorTarget(ctx context.Context, owner, id string) (EvaluatorTarget, error) {
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return EvaluatorTarget{}, err
	}
	s, generation := e.value.clone(), e.generation
	live := e.run != nil
	b.mu.Unlock()
	if !live {
		return EvaluatorTarget{}, errors.New("terminal is not live")
	}
	native, err := b.inspectExternal(ctx, s)
	if err != nil || s.ExternalTmux == nil || s.ExternalTmux.Selection != externalSelection(s, native) {
		return EvaluatorTarget{}, ErrExternalTmuxReview
	}
	pane, cli, err := evaluatorPane(ctx, s, native)
	if err != nil {
		return EvaluatorTarget{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	current, err := b.ownedLocked(owner, id)
	if err != nil || current != e || current.generation != generation || current.run == nil || externalRoute(current.value) != externalRoute(s) {
		return EvaluatorTarget{}, ErrRecoveryConflict
	}
	return EvaluatorTarget{Selection: evaluatorSelection(s, generation, native, pane), CLI: cli}, nil
}
func (b *Broker) SteerEvaluator(ctx context.Context, owner, id, expected, message string) (string, error) {
	if len(message) > 4096 || strings.ContainsAny(message, "\r\n\x00\x1b") {
		return "", errors.New("invalid evaluator message")
	}
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return "", err
	}
	s, generation := e.value.clone(), e.generation
	live := e.run != nil
	b.mu.Unlock()
	if !live {
		return "", ErrRecoveryConflict
	}
	native, err := b.inspectExternal(ctx, s)
	if err != nil || s.ExternalTmux == nil || s.ExternalTmux.Selection != externalSelection(s, native) {
		return "", ErrExternalTmuxReview
	}
	pane, _, err := evaluatorPane(ctx, s, native)
	if err != nil || expected == "" || evaluatorSelection(s, generation, native, pane) != expected {
		return "", ErrRecoveryConflict
	}
	b.mu.Lock()
	current := b.entries[id]
	valid := current == e && current.generation == generation && current.run != nil && externalRoute(current.value) == externalRoute(s)
	b.mu.Unlock()
	if !valid {
		return "", ErrRecoveryConflict
	}
	return sendEvaluatorPane(ctx, s, native, pane, message)
}
