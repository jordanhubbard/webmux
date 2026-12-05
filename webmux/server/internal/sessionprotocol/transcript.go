package sessionprotocol

import "unicode/utf8"

// TranscriptItem is bounded conversation data, never tool execution authority.
// Reasoning, attachments and arbitrary credential fields are excluded.
// Text/output can itself contain secrets and stays inside the authorized owner path.
type TranscriptItem struct {
	ID              string `json:"id"`
	TurnID          string `json:"turn_id,omitempty"`
	Type            string `json:"type"`
	Text            string `json:"text"`
	ClientMessageID string `json:"client_message_id,omitempty"`
	Status          string `json:"status,omitempty"`
	ExitCode        *int   `json:"exit_code,omitempty"`
	Truncated       bool   `json:"truncated"`
}

func (v TranscriptItem) Valid() bool {
	if !ValidOpaqueID(v.ID) || v.TurnID != "" && !ValidOpaqueID(v.TurnID) || v.ClientMessageID != "" && !ValidOpaqueID(v.ClientMessageID) || !utf8.ValidString(v.Text) || len(v.Text) > 4096 {
		return false
	}
	switch v.Type {
	case "userMessage", "agentMessage":
		return v.Status == "" && v.ExitCode == nil && (v.Type == "userMessage" || v.ClientMessageID == "")
	case "commandExecution":
		return v.ClientMessageID == "" && (v.Status == "inProgress" || v.Status == "completed" || v.Status == "failed" || v.Status == "declined") && (v.ExitCode == nil || int64(*v.ExitCode) >= -2147483648 && int64(*v.ExitCode) <= 2147483647)
	}
	return false
}
