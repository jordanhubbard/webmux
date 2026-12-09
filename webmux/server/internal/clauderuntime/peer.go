// Package clauderuntime reads and messages explicitly enrolled native Claude
// conversations. Session-bound advice can continue a qualified idle conversation;
// it never creates, interrupts or stops a coding process or resumes a native goal.
package clauderuntime

import (
	"errors"
	"time"
)

var ErrUnavailable = errors.New("claude native evidence unavailable")
var ErrNotDispatched = errors.New("claude native advice not dispatched")

// Enrollment is service-owner configuration, never an API/model request body.
// Discovering another session in the native registry grants no access to it.
type Enrollment struct {
	Owner         string
	UID           uint32
	ConfigDir     string
	SessionIDs    []string
	AllowMessages bool
}

type Snapshot struct {
	ID                                       string    `json:"id"`
	Instance                                 string    `json:"native_instance"`
	Version                                  string    `json:"version"`
	Status                                   string    `json:"native_status"`
	StatusChangedAt                          int64     `json:"status_changed_at_ms,omitempty"`
	ObservedAt                               time.Time `json:"observed_at"`
	cwd, socket, processStart, processDomain string
	pid                                      int
}

func (s Snapshot) Directory() string { return s.cwd }

// CanAdvise describes qualified native queue states, not execution authority.
// Idle delivery is separately qualified against the exact installed binaries.
func (s Snapshot) CanAdvise() bool {
	switch s.Version {
	case "2.1.278":
		return s.Status == "busy"
	case "2.1.337":
		return s.Status == "busy" || s.Status == "idle"
	case "2.1.339":
		return s.Status == "busy" || s.Status == "idle" || s.Status == "shell"
	default:
		return false
	}
}

// Advice is conversation-scoped workflow guidance. Claude's peer protocol has
// an atomic session-ID guard, but no expected-turn precondition. This type is
// deliberately separate from an exact-turn task, execution permit or handoff.
type Advice struct {
	ID          string `json:"dispatch_id"`
	MessageID   string `json:"native_message_id"`
	InputDigest string `json:"input_sha256"`
	Outcome     string `json:"outcome"`
	SenderPID   int    `json:"sender_pid"`
	SenderStart string `json:"sender_process_start"`
}

type Evidence struct {
	RecordKind   string `json:"native_record_kind,omitempty"`
	Outcome      string `json:"outcome"`
	NativeUserID string `json:"native_user_message_id,omitempty"`
	PromptID     string `json:"native_prompt_id,omitempty"`
	Truncated    bool   `json:"truncated"`
	Available    bool   `json:"available"`
}

type HistoryItem struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	Timestamp string `json:"timestamp,omitempty"`
}
type History struct {
	Available bool          `json:"available"`
	Truncated bool          `json:"truncated"`
	Items     []HistoryItem `json:"items"`
}
