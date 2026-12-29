package coordination

import (
	"encoding/json"
	"regexp"
	"time"

	bolt "go.etcd.io/bbolt"
)

var openCodeNativeSession = regexp.MustCompile(`^ses_[A-Za-z0-9_-]{8,128}$`)

// OpenCodeAdviceBinding identifies one managed invocation and private native server.
// It confers no goal, task completion, stop or execution-transfer authority.
type OpenCodeAdviceBinding struct {
	Provider   Ref    `json:"provider"`
	Invocation string `json:"invocation"`
	Session    string `json:"native_session"`
	Generation string `json:"generation"`
}

func (b OpenCodeAdviceBinding) Valid() bool {
	return validRef(b.Provider) && validHex(b.Invocation, 16) && openCodeNativeSession.MatchString(b.Session) && validHex(b.Generation, 16)
}
func (b OpenCodeAdviceBinding) SourceKey() string {
	raw, _ := json.Marshal([]any{b.Provider, b.Invocation, b.Session, b.Generation})
	return "native-opencode:" + digest(raw)
}

type OpenCodeDispatchPermit struct {
	Operation   string                `json:"operation"`
	Binding     OpenCodeAdviceBinding `json:"binding"`
	InputDigest string                `json:"input_sha256"`
	Command     TaskCommand           `json:"claim"`
}

// CheckOpenCodeDispatchPermit revalidates an already retained dispatch. It neither
// admits an input nor releases uncertain custody. Readback remains possible
// after the steering lease expires; a write requires the live original claim.
func (s *Service) CheckOpenCodeDispatchPermit(node, owner string, p OpenCodeDispatchPermit) error {
	if !p.Binding.Valid() || p.Binding.Provider.Node != node || p.Binding.Provider.Owner != owner || !validHex(p.InputDigest, 32) || (p.Operation != "steer" && p.Operation != "receipt") {
		return ErrUnauthorized
	}
	return s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		task, ok, err := get[CoordinatorTask](bucket(tx, "tasks"), p.Command.Task)
		if err != nil {
			return err
		}
		if !ok || task.Owner != owner {
			return ErrUnauthorized
		}
		if err := checkTaskAuthority(tx, node, owner, task.Project); err != nil {
			return err
		}
		d := task.Pending
		if p.Operation == "receipt" && (d == nil || d.ID != p.Command.Record) {
			row, exists, err := get[TaskDispatch](bucket(tx, "task_dispatches"), task.ID+":"+p.Command.Record)
			if err != nil {
				return err
			}
			if exists && row.State == "acknowledged" && row.OpenCodeStep == "pending" {
				d = &row
			}
		}
		if task.Spec.Runtime != "opencode" || task.Spec.Transport != "native-opencode-advice" || task.Spec.ScopeKind != "conversation_advice" || task.Spec.Key != p.Binding.SourceKey() || task.Spec.NativeSession != p.Binding.Session || d == nil || d.OpenCode == nil || *d.OpenCode != p.Binding || (d.State != "uncertain" && (p.Operation != "receipt" || d.State != "acknowledged" || d.OpenCodeStep != "pending")) || d.InputDigest != p.InputDigest || d.ID != p.Command.Record || d.BeginRequest != p.Command.ID || d.Fence != p.Command.Fence || task.Project != p.Command.Project {
			return ErrTaskConflict
		}
		if p.Operation == "steer" && (!liveTaskLease(task, p.Command, string(bucket(tx, "meta").Get([]byte("history_epoch"))), now) || task.Revision != p.Command.Revision) {
			return ErrTaskFence
		}
		if p.Operation == "steer" {
			return s.admitTaskBackend(tx, task, nil, "task-dispatch")
		}
		return nil
	})
}
