package coordination

import checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"

const HandoffSnapshotContract = "webmux-handoff-source/v1"

// HandoffSnapshot is read from the authenticated source authority, never taken
// as an owner/model supplied proof. It omits supervisor paths and credentials.
type HandoffSnapshot struct {
	Contract   string             `json:"contract"`
	Task       CoordinatorTask    `json:"task"`
	Checkpoint checkpoint.Receipt `json:"checkpoint"`
}

func (s HandoffSnapshot) Valid(sourceNode, sourceOwner, destinationNode, destinationOwner string) bool {
	if s.Checkpoint.Bytes > 2<<30 || s.Checkpoint.Entries > 65538 || s.Contract != HandoffSnapshotContract || sourceOwner != destinationOwner || s.Task.Authority != sourceNode || s.Task.Owner != sourceOwner || !validDestinationSource(s.Task, destinationNode, destinationOwner, s.Checkpoint) {
		return false
	}
	h := s.Task.Handoff
	switch h.State {
	case "source-stopped", "destination-ready":
		return s.Task.Custodian == h.Source
	case "destination-start-pending", "destination-running", "result-ready", "complete":
		c := h.Continuation
		return c != nil && validRef(c.Ref) && c.Ref.Node == destinationNode && c.Ref.Owner == destinationOwner && c.Ref.Session == "codex:"+s.Task.Spec.NativeSession && c.Goal.ThreadID == s.Task.Spec.NativeSession && c.Goal.valid() && c.Ref.Incarnation == c.Goal.NativeInstance[:32] && validHandoffDomain(c.Domain) && c.Domain != h.Domain && c.Generation == 1 && c.validAccounting() && validHex(c.Accounting, 32) && s.Task.Custodian == c.Ref && digest(marshalTaskScope(c.Goal.ThreadID, s.Task.Spec.NativeTask, c.Goal.ObjectiveSHA256)) == s.Task.Spec.NativeRevision && digest(marshalTaskScope(c.Goal.ThreadID, c.Goal.GoalID, c.Goal.ObjectiveSHA256)) == c.Goal.Revision
	}
	return false
}

// HandoffSourceRoute retains the exact pinned source channel before import.
// A discovery result or replacement key/account cannot silently replace it.
type HandoffSourceRoute struct {
	Peer   string `json:"peer"`
	Node   string `json:"node"`
	Owner  string `json:"owner"`
	TLSKey string `json:"tls_key_sha256"`
}

func (r HandoffSourceRoute) Valid() bool {
	return validText(r.Peer, 64) && validHex(r.Node, 16) && validText(r.Owner, 256) && validHex(r.TLSKey, 32)
}

const HandoffReceiverContract = "webmux-handoff-receiver/v1"

// HandoffReceiverSnapshot exposes only the exact admitted native continuation.
// Its exporter obtains native readiness/start evidence, not an HTTP proof body.
type HandoffReceiverSnapshot struct {
	Contract     string              `json:"contract"`
	Task         string              `json:"original_task_id"`
	Handoff      string              `json:"handoff_id"`
	Fence        uint64              `json:"fence"`
	Node         string              `json:"node"`
	Owner        string              `json:"owner"`
	State        string              `json:"state"`
	Checkpoint   string              `json:"checkpoint_sha256"`
	Accounting   string              `json:"source_accounting_sha256"`
	Continuation HandoffContinuation `json:"continuation"`
	Started      bool                `json:"native_start_observed"`
}

func (s HandoffReceiverSnapshot) Valid(task CoordinatorTask) bool {
	h := task.Handoff
	c := s.Continuation
	if h == nil || s.Contract != HandoffReceiverContract || s.Task != task.ID || s.Handoff != h.ID || s.Fence != task.Fence || s.Fence != h.Fence || s.Node != h.Destination.Node || s.Owner != h.Destination.Owner || s.Checkpoint != h.Checkpoint || s.Accounting != h.GoalAccounting || !validRef(c.Ref) || c.Ref.Node != s.Node || c.Ref.Owner != s.Owner || c.Ref.Session != "codex:"+task.Spec.NativeSession || !c.Goal.valid() || c.Goal.ThreadID != task.Spec.NativeSession || c.Ref.Incarnation != c.Goal.NativeInstance[:32] || c.Goal.NativeInstance == task.Spec.NativeIncarnation || !validHandoffDomain(c.Domain) || c.Domain == h.Domain || c.Generation != 1 || !c.validAccounting() || !validHex(c.Accounting, 32) || digest(marshalTaskScope(c.Goal.ThreadID, task.Spec.NativeTask, c.Goal.ObjectiveSHA256)) != task.Spec.NativeRevision || digest(marshalTaskScope(c.Goal.ThreadID, c.Goal.GoalID, c.Goal.ObjectiveSHA256)) != c.Goal.Revision {
		return false
	}
	return (s.State == "prepared" && !s.Started) || s.State == "start-pending" || (s.State == "active" && s.Started)
}

const HandoffFinalContract = "webmux-handoff-final/v1"

type HandoffFinalSnapshot struct {
	Contract         string             `json:"contract"`
	Task             string             `json:"original_task_id"`
	Handoff          string             `json:"handoff_id"`
	Fence            uint64             `json:"fence"`
	Node             string             `json:"node"`
	Owner            string             `json:"owner"`
	SourceCheckpoint string             `json:"source_checkpoint_sha256"`
	Continuation     string             `json:"continuation_sha256"`
	Result           HandoffResult      `json:"result"`
	Capsule          checkpoint.Receipt `json:"capsule"`
}

func (s HandoffFinalSnapshot) Valid(task CoordinatorTask) bool {
	h := task.Handoff
	b := s.Capsule.Binding
	if h == nil || h.Continuation == nil || s.Contract != HandoffFinalContract || s.Task != task.ID || s.Handoff != h.ID || s.Fence != task.Fence || s.Fence != h.Fence || s.Node != h.Destination.Node || s.Owner != task.Owner || s.Owner != h.Destination.Owner || s.SourceCheckpoint != h.Checkpoint || s.Continuation != h.Continuation.Digest() || !s.Result.ValidFor(task) {
		return false
	}
	if h.Result != nil && h.Result.Digest() != s.Result.Digest() {
		return false
	}
	return s.Capsule.Contract == checkpoint.Contract && s.Capsule.SHA256 == s.Result.Checkpoint && s.Capsule.AccountingSHA256 == s.Result.Accounting && validHex(s.Capsule.ManifestSHA256, 32) && s.Capsule.Bytes > 0 && s.Capsule.Bytes <= 2<<30 && s.Capsule.Entries >= 2 && s.Capsule.Entries <= 65536 && b.Purpose == checkpoint.ResultPurpose && b.Task == task.ID && b.Owner == task.Owner && b.SourceNode == s.Node && b.Thread == task.Spec.NativeSession && b.OriginalGoal == task.Spec.NativeTask && b.CurrentGoal == s.Result.Goal.GoalID && b.NativeRevision == s.Result.Goal.Revision && b.NativeIncarnation == s.Result.Goal.NativeInstance && b.ScopeSHA256 == task.Spec.NativeRevision
}
