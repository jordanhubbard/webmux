// Package workersupervisor retains execution lifetime witnesses independently
// of the HTTP server. It never adopts an existing process or infers termination
// from a missing PID, socket, unit or lease.
package workersupervisor

import (
	"encoding/hex"
	"errors"
	"path"
	"strings"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

const Helper = "--execution-supervisor"
const Contract = "webmux-execution-supervisor/v1"

var ErrRetained = errors.New("supervisor operation is retained or uncertain; reconcile without relaunching execution")
var ErrInvalid = errors.New("invalid supervisor operation")

// Binding comes from the original task's durable handoff permit, not a model
// assertion. Only an authenticated local controller may submit it. A supervisor
// can bind once; another task/fence/goal cannot reuse its checkpoint boundary.
type Binding struct {
	Handoff        string `json:"handoff"`
	Task           string `json:"task"`
	Scope          string `json:"scope_sha256"`
	NativeInstance string `json:"native_instance"`
	Fence          uint64 `json:"fence"`
}

func hexadecimal(s string, bytes int) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == bytes && s == strings.ToLower(s)
}

func (b Binding) valid() bool {
	return len(b.Handoff) >= 8 && len(b.Handoff) <= 128 && !strings.ContainsAny(b.Handoff, "\x00\r\n") && hexadecimal(b.Task, 32) && hexadecimal(b.Scope, 32) && hexadecimal(b.NativeInstance, 32) && b.Fence != 0
}

type Ticket struct {
	ID        string `json:"id"`
	Directory string `json:"-"`
}

// WorkerExit is an authenticated observation from the original live supervisor,
// or same-boot host evidence that the supervisor and its worker are both gone.
// It confers no authority to recover a fenced handoff or to replay work.
type WorkerExit struct {
	ticket Ticket
	domain executiondomain.Identity
}

func (p WorkerExit) Matches(ticket Ticket, domain executiondomain.Identity) bool {
	return ticket.ID != "" && p.ticket == ticket && p.domain == domain
}

// State contains no command line, environment, native authentication or local
// capability token. Receipt is exposed only after its durable write succeeds.
type State struct {
	InputProxy   bool                         `json:"input_proxy,omitempty"`
	InputFenced  bool                         `json:"input_fenced,omitempty"`
	InputDrained bool                         `json:"input_drained,omitempty"`
	Contract     string                       `json:"contract"`
	ID           string                       `json:"id"`
	Phase        string                       `json:"phase"`
	Domain       executiondomain.Identity     `json:"domain"`
	Binding      *Binding                     `json:"binding,omitempty"`
	Checkpoint   string                       `json:"checkpoint_sha256,omitempty"`
	Accounting   string                       `json:"accounting_sha256,omitempty"`
	Receipt      *executiondomain.StopReceipt `json:"stop_receipt,omitempty"`
}

// ViewerLaunch is private local metadata for a server-authorized interactive
// attachment. It excludes the real native controller socket and credentials.
type ViewerLaunch struct {
	Binary, BinarySHA256, AccountHome, NativeHome, Directory, Socket string
	Domain                                                           executiondomain.Identity
}

type request struct {
	Binding    Binding `json:"binding"`
	Checkpoint string  `json:"checkpoint_sha256,omitempty"`
	Accounting string  `json:"accounting_sha256,omitempty"`
}

type launch struct {
	ReviewDiscardSHA string               `json:"review_discard_sha256,omitempty"`
	InputSocket      string               `json:"input_socket,omitempty"`
	Contract         string               `json:"contract"`
	ID               string               `json:"id"`
	Token            string               `json:"token"`
	SHA256           string               `json:"executable_sha256"`
	Spec             executiondomain.Spec `json:"spec"`
}

type reviewDiscardRequest struct {
	Key string `json:"key"`
}

func (s State) verifiedStop(ticket Ticket) bool {
	id := s.Domain
	nonce := strings.TrimSuffix(strings.TrimPrefix(id.Unit, "webmux-work-"), ".service")
	validDomain := id.Unit == "webmux-work-"+nonce+".service" && hexadecimal(nonce, 16) && hexadecimal(id.Invocation, 16) && id.Boot != "" && len(id.Boot) <= 64 && path.IsAbs(id.Group) && path.Clean(id.Group) == id.Group && path.Base(id.Group) == id.Unit && id.Device != 0 && id.Inode != 0
	return validDomain && s.Contract == Contract && s.ID == ticket.ID && s.Receipt != nil && s.Receipt.Source == s.Domain && !s.Receipt.VerifiedAt.IsZero() && (s.Receipt.Verification == "pinned-cgroup-empty-after-manager-stop" || s.Receipt.Verification == "pinned-cgroup-removed-after-manager-stop")
}

func (s State) stopped(ticket Ticket) bool {
	return s.verifiedStop(ticket) && s.Receipt.Frozen && s.Phase == "stopped" && s.Binding != nil && s.Binding.valid() && hexadecimal(s.Checkpoint, 32) && hexadecimal(s.Accounting, 32)
}
