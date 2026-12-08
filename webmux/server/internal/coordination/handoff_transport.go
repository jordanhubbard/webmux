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
