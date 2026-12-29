package coordination

import (
	"encoding/json"
	"regexp"
	"time"

	bolt "go.etcd.io/bbolt"
)

var piNativeUUID = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

// PiAdviceBinding identifies one managed invocation and native extension run.
// It confers no goal, task completion, stop or execution-transfer authority.
type PiAdviceBinding struct {
	Provider   Ref    `json:"provider"`
	Invocation string `json:"invocation"`
	Session    string `json:"native_session"`
	Generation string `json:"generation"`
	Run        string `json:"run"`
}

func (b PiAdviceBinding) Valid() bool {
	return validRef(b.Provider) && validHex(b.Invocation, 16) && piNativeUUID.MatchString(b.Session) && piNativeUUID.MatchString(b.Generation) && piNativeUUID.MatchString(b.Run)
}
func (b PiAdviceBinding) SourceKey() string {
	raw, _ := json.Marshal([]any{b.Provider, b.Invocation, b.Session, b.Generation})
	return "native-pi:" + digest(raw)
}

type PiDispatchPermit struct {
	Operation   string          `json:"operation"`
	Binding     PiAdviceBinding `json:"binding"`
	InputDigest string          `json:"input_sha256"`
	Command     TaskCommand     `json:"claim"`
}

// CheckPiDispatchPermit revalidates an already retained dispatch. It neither
// admits an input nor releases uncertain custody. Readback remains possible
// after the steering lease expires; a write requires the live original claim.
func (s *Service) CheckPiDispatchPermit(node, owner string, p PiDispatchPermit) error {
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
		if task.Spec.Runtime != "pi" || task.Spec.Transport != "native-pi-advice" || task.Spec.ScopeKind != "conversation_advice" || task.Spec.Key != p.Binding.SourceKey() || task.Spec.NativeSession != p.Binding.Session || d == nil || d.Pi == nil || *d.Pi != p.Binding || d.State != "uncertain" || d.InputDigest != p.InputDigest || d.ID != p.Command.Record || d.BeginRequest != p.Command.ID || d.Fence != p.Command.Fence || task.Project != p.Command.Project {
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
