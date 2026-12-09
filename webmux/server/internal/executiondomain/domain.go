// Package executiondomain owns the local process lifetime of a single managed
// worker. It does not adopt an existing process tree or transfer task custody.
// A coding CLI's background-command list cannot prove that detached work stopped.
package executiondomain

import (
	"errors"
	"time"
)

var (
	ErrUnsupported = errors.New("verified worker execution domains are unavailable on this host")
	ErrIdentity    = errors.New("managed worker execution identity changed; retain custody and freeze migration")
	ErrUncertain   = errors.New("worker stop is unverified; retain custody and freeze migration")
)

// Spec is constructed by the local worker launcher, never by a model response.
// Command must start a new, dedicated worker, not attach to a shared daemon.
// Local descendants inherit its domain, including setsid/double-fork children.
// Remote execution and explicit escape through another service manager are not
// covered. A migration adapter must independently refuse those cases.
type Spec struct {
	Command     []string
	Dir         string
	Environment map[string]string
}

// Identity binds an observed, populated kernel group to one systemd invocation
// on one boot. This metadata alone cannot authorize Stop or manufacture proof.
type Identity struct {
	Unit       string `json:"unit"`
	Invocation string `json:"invocation_id"`
	Boot       string `json:"boot_id"`
	Group      string `json:"control_group"`
	Device     uint64 `json:"device"`
	Inode      uint64 `json:"inode"`
}

// StopReceipt is emitted only after a positive manager stop completion and an
// independent read of the originally opened kernel group. Persist the receipt
// durably before destination admission; loss of this process before persistence
// leaves uncertainty, not permission to infer stop from a missing unit or PID.
type StopReceipt struct {
	Source       Identity  `json:"source"`
	VerifiedAt   time.Time `json:"verified_at"`
	Verification string    `json:"verification"`
	Frozen       bool      `json:"frozen_checkpoint_boundary"`
}
