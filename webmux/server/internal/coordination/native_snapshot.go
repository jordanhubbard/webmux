package coordination

import "time"

// NativeProjectContext is read-only evidence about enrolled, retained work.
// Missing tasks never establish absence: unadopted, unloaded, revoked, changed
// and unverified conversations are outside this bounded projection.
type NativeProjectContext struct {
	Coverage   string              `json:"coverage"`
	Incomplete bool                `json:"incomplete"`
	ObservedAt time.Time           `json:"observed_at"`
	Tasks      []NativeProjectTask `json:"tasks"`
}
type NativeProjectTask struct {
	ID           string `json:"id"`
	Runtime      string `json:"runtime"`
	ScopeKind    string `json:"scope_kind"`
	NativeState  string `json:"native_state"`
	PendingInput bool   `json:"pending_input"`
}

func (s NativeProjectContext) Fresh(now time.Time) bool {
	return !s.ObservedAt.IsZero() && !s.ObservedAt.After(now.Add(time.Second)) && now.Sub(s.ObservedAt) <= 30*time.Second
}
func (s NativeProjectContext) Valid() bool {
	if s.Coverage != "enrolled-retained-tasks" || !s.Incomplete || s.ObservedAt.IsZero() || len(s.Tasks) > 16 {
		return false
	}
	seen := map[string]bool{}
	for _, task := range s.Tasks {
		if !validHex(task.ID, 32) || seen[task.ID] {
			return false
		}
		seen[task.ID] = true
		if task.Runtime == "codex" {
			if task.ScopeKind != "native_task" {
				return false
			}
		} else if task.Runtime == "claude" {
			if task.ScopeKind != "conversation_advice" {
				return false
			}
		} else {
			return false
		}
		switch task.NativeState {
		case "active", "idle", "busy", "paused", "blocked", "usageLimited", "budgetLimited", "complete", "inProgress", "completed", "interrupted", "failed", "unknown":
		default:
			return false
		}
	}
	return true
}
