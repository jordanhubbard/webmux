package recovery

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	claudeCompleteReason             = "native-claude-turn-complete"
	claudePromptPendingReason        = "native-claude-prompt-awaiting-model"
	claudeFollowupPendingReason      = "native-claude-tool-result-awaiting-model"
	claudeBackgroundPendingReason    = "native-claude-background-work-pending"
	claudeToolOutcomeUncertainReason = "native-claude-tool-outcome-uncertain"
	claudeUserInterruptedReason      = "native-claude-user-interrupt-recorded"
)

// Bind the latest authenticated hook to committed records for the same prompt.
// Pending observations provide a checkpoint without granting execution authority.
func inspectClaudeTask(ctx context.Context, a Activity, previous *TaskCheckpoint) *TaskCheckpoint {
	checkpoint := unknownTask(a, "provider-task-evidence-unavailable")
	version, _, _ := strings.Cut(a.CLIVersion, " ")
	if version != claudeTaskObservationVersion || a.NativeEvidence != "native-hook" || !ValidNativeID("claude", a.NativeSessionID) ||
		a.Configuration == nil || a.Configuration.Version != 2 || a.Configuration.Validate("claude") != nil ||
		!filepath.IsAbs(a.Cwd) || !filepath.IsAbs(a.NativeStateFile) {
		return checkpoint
	}
	home := a.Configuration.Roots["CLAUDE_CONFIG_DIR"]
	if home == "" {
		if !filepath.IsAbs(a.Configuration.Roots["HOME"]) {
			return checkpoint
		}
		home = filepath.Join(a.Configuration.Roots["HOME"], ".claude")
	}
	if !filepath.IsAbs(home) {
		return checkpoint
	}
	root := filepath.Join(home, "projects")
	relative, err := filepath.Rel(root, a.NativeStateFile)
	project := filepath.Dir(relative)
	if err != nil || !filepath.IsLocal(relative) || project == "." || filepath.Dir(project) != "." ||
		filepath.Base(relative) != a.NativeSessionID+".jsonl" {
		return checkpoint
	}
	directory, err := os.OpenRoot(root)
	if err != nil {
		return checkpoint
	}
	defer directory.Close()
	projectInfo, err := directory.Lstat(project)
	if err != nil || !projectInfo.IsDir() {
		return checkpoint
	}
	entry, err := directory.Lstat(relative)
	if err != nil || !entry.Mode().IsRegular() {
		return checkpoint
	}
	file, err := directory.Open(relative)
	if err != nil {
		return checkpoint
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !os.SameFile(entry, before) || before.Size() > 64<<20 {
		return checkpoint
	}
	digest := sha256.New()
	reader := io.TeeReader(io.LimitReader(file, before.Size()+1), digest)
	evidence, err := inspectClaudeJournal(ctx, bufio.NewReaderSize(reader, 64<<10), a)
	sameTurn := a.claudeTurn != nil && evidence.promptID == a.claudeTurn.PromptID
	interrupted := sameTurn && a.claudeTurn.Interrupted
	complete := sameTurn && a.claudeTurn.Quiescent && evidence.settledOffset > 0
	pending := sameTurn && a.claudeTurn.Event == "UserPromptSubmit" && evidence.pendingOffset > 0
	uncertainTool := evidence.unmatched || (pending && evidence.failedToolPrompt == evidence.promptID)
	if err != nil || !uncertainTool && !evidence.background && !interrupted && !complete && !pending {
		return checkpoint
	}
	// A quiet Stop still has to extend the previously authenticated journal.
	if (complete || pending) && !uncertainTool && previous != nil && previous.Provider == a.CLI &&
		previous.NativeSessionID == a.NativeSessionID && taskHistoryAnchor(previous) {
		if before.Size() < previous.SourceBytes {
			return unknownTask(a, "native-journal-behind-checkpoint")
		}
		prefix := sha256.New()
		if previous.SourceFile != a.NativeStateFile ||
			copyClaudePrefix(ctx, file, previous.SourceBytes, prefix) != nil ||
			hex.EncodeToString(prefix.Sum(nil)) != previous.SourceDigest {
			return unknownTask(a, "native-journal-history-conflict")
		}
	}
	after, err := file.Stat()
	current, currentErr := directory.Lstat(relative)
	if err != nil || currentErr != nil || !os.SameFile(before, current) || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) || !after.ModTime().Equal(current.ModTime()) || after.Size() != current.Size() {
		return checkpoint
	}
	switch {
	case uncertainTool:
		checkpoint.Reason = claudeToolOutcomeUncertainReason
	case evidence.background:
		checkpoint.Reason = claudeBackgroundPendingReason
	case interrupted:
		checkpoint.Reason = claudeUserInterruptedReason
	case complete:
		checkpoint.Status, checkpoint.Scope, checkpoint.Reason = "complete", "turn", claudeCompleteReason
		checkpoint.BoundaryOffset, checkpoint.Sequence = evidence.settledOffset, evidence.settledSequence
	case pending:
		checkpoint.Status, checkpoint.Scope, checkpoint.Reason = "in-progress", "turn", evidence.pendingReason
		checkpoint.BoundaryOffset, checkpoint.Sequence = evidence.pendingOffset, evidence.pendingSequence
		checkpoint.ClaudeTransportProof = a.claudeTurn.TransportProof
		checkpoint.ClaudePermissionMode = a.claudeTurn.PermissionMode
		checkpoint.ClaudeSettingsProof = a.claudeTurn.SettingsProof
	}
	if checkpoint.Status != "unknown" {
		checkpoint.TaskID, checkpoint.SourceFile = evidence.promptID, a.NativeStateFile
		checkpoint.SourceBytes, checkpoint.SourceModified = before.Size(), before.ModTime().UnixNano()
		checkpoint.SourceDigest = hex.EncodeToString(digest.Sum(nil))
	}
	return checkpoint
}

func copyClaudePrefix(ctx context.Context, file *os.File, size int64, destination io.Writer) error {
	reader := io.NewSectionReader(file, 0, size)
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.CopyN(destination, reader, min(size, 64<<10))
		if err != nil {
			return err
		}
		size -= n
	}
	return nil
}

type claudeJournalEvidence struct {
	failedToolPrompt string
	promptID         string
	unmatched        bool
	background       bool
	settledOffset    int64
	settledSequence  uint64
	pendingOffset    int64
	pendingSequence  uint64
	pendingReason    string
}

func inspectClaudeJournal(ctx context.Context, reader *bufio.Reader, a Activity) (claudeJournalEvidence, error) {
	var evidence claudeJournalEvidence
	var sawUser, assistantEnded bool
	var stopSummary string
	var pendingPrompt, pendingTail string
	var awaitingToolResult bool
	var offset int64
	var sequence uint64
	type toolObservation struct {
		prompt  string
		name    string
		matched bool
	}
	tools := make(map[string]toolObservation)
	background := make(map[string]string)
	pendingAgents := 0
	for {
		line, complete, err := taskRecord(ctx, reader)
		if !complete {
			if len(line) != 0 || !errors.Is(err, io.EOF) {
				return claudeJournalEvidence{}, errors.New("unreadable or incomplete Claude journal record")
			}
			break
		}
		offset += int64(len(line))
		sequence++
		var record struct {
			UUID                  string            `json:"uuid"`
			ParentUUID            string            `json:"parentUuid"`
			Subtype               string            `json:"subtype"`
			IsMeta                *bool             `json:"isMeta"`
			Duration              *int64            `json:"durationMs"`
			PreventedContinuation *bool             `json:"preventedContinuation"`
			StopReason            *string           `json:"stopReason"`
			HookErrors            []json.RawMessage `json:"hookErrors"`
			FailedHookIndexes     []json.RawMessage `json:"failedHookErrorIndexes"`
			Type                  string            `json:"type"`
			SessionID             string            `json:"sessionId"`
			Cwd                   string            `json:"cwd"`
			IsSidechain           bool              `json:"isSidechain"`
			PromptID              string            `json:"promptId"`
			ToolUseResult         json.RawMessage   `json:"toolUseResult"`
			PendingAgents         int               `json:"pendingBackgroundAgentCount"`
			PromptSource          string            `json:"promptSource"`
			RowSource             string            `json:"rowSource"`
			TurnOrigin            string            `json:"turnOrigin"`
			Origin                struct {
				Kind     string `json:"kind"`
				Producer string `json:"producer"`
				RunID    string `json:"runId"`
			} `json:"origin"`
			Attachment struct {
				Type string `json:"type"`
			} `json:"attachment"`
			Message struct {
				Content    json.RawMessage `json:"content"`
				StopReason string          `json:"stop_reason"`
			} `json:"message"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			return claudeJournalEvidence{}, err
		}
		if !record.IsSidechain && record.Type == "attachment" {
			// Claude inserts these context records into the main parent chain
			// between a submitted prompt and the following assistant response.
			planContext := record.Attachment.Type == "plan_mode" && a.claudeTurn != nil &&
				a.claudeTurn.Event == "UserPromptSubmit" && a.claudeTurn.PermissionMode == "plan" &&
				a.claudeTurn.PromptID == pendingPrompt
			if pendingTail != "" && record.ParentUUID == pendingTail && validTaskID(record.UUID) &&
				record.SessionID == a.NativeSessionID && record.Cwd == a.Cwd &&
				(claudePendingContextAttachment(record.Attachment.Type) || planContext) {
				pendingTail = record.UUID
			} else {
				pendingTail = ""
				evidence.pendingOffset = 0
			}
			continue
		}
		if record.IsSidechain || record.Type != "user" && record.Type != "assistant" && record.Type != "system" {
			continue
		}
		if record.SessionID != a.NativeSessionID || !filepath.IsAbs(record.Cwd) || record.Cwd != a.Cwd && !sameDirectory(record.Cwd, a.Cwd) {
			return claudeJournalEvidence{}, errors.New("Claude journal conversation or project changed")
		}
		evidence.pendingOffset = 0
		if record.Type == "system" {
			pendingTail = ""
			switch record.Subtype {
			case "stop_hook_summary":
				evidence.settledOffset = 0
				stopSummary = ""
				if assistantEnded && validTaskID(record.UUID) && record.PreventedContinuation != nil && !*record.PreventedContinuation &&
					record.StopReason != nil && *record.StopReason == "" &&
					record.HookErrors != nil && len(record.HookErrors) == 0 &&
					record.FailedHookIndexes != nil && len(record.FailedHookIndexes) == 0 {
					stopSummary = record.UUID
				}
			case "turn_duration":
				pendingAgents = record.PendingAgents
				evidence.settledOffset = 0
				if stopSummary != "" && record.ParentUUID == stopSummary && record.IsMeta != nil && !*record.IsMeta &&
					record.Duration != nil && *record.Duration >= 0 {
					evidence.settledOffset, evidence.settledSequence = offset, sequence
				}
				stopSummary = ""
				assistantEnded = false
			default:
				evidence.settledOffset = 0
				stopSummary = ""
				assistantEnded = false
			}
			continue
		}
		if record.Type == "user" && record.PromptSource == "system" && record.RowSource == "recorded" &&
			record.TurnOrigin == "task_notification" && record.Origin.Kind == "task-notification" &&
			record.Origin.Producer == "session-task" && validTaskID(record.Origin.RunID) {
			taskID, toolID := claudeCompletedBackgroundTask(record.Message.Content)
			if toolID != "" && background[taskID] == toolID {
				delete(background, taskID)
			}
		}
		evidence.settledOffset = 0
		stopSummary = ""
		assistantEnded = record.Type == "assistant" && record.Message.StopReason == "end_turn"
		sawUser = sawUser || record.Type == "user"
		if record.Type == "user" && record.PromptID != "" {
			if !validTaskID(record.PromptID) {
				return claudeJournalEvidence{}, errors.New("invalid Claude prompt identity")
			}
			evidence.promptID = record.PromptID
		}
		if record.Type == "user" && record.PromptID == "" && len(record.Message.Content) > 0 && record.Message.Content[0] == '"' {
			evidence.promptID = ""
		}
		var parts []struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			Name      string `json:"name"`
			ToolUseID string `json:"tool_use_id"`
			IsError   bool   `json:"is_error"`
		}
		if len(record.Message.Content) != 0 && record.Message.Content[0] == '[' {
			if err := json.Unmarshal(record.Message.Content, &parts); err != nil {
				return claudeJournalEvidence{}, err
			}
		}
		follows := pendingTail != "" && record.ParentUUID == pendingTail
		allPendingToolResults, allPromptParts, sawToolUse := len(parts) > 0, len(parts) > 0, false
		for _, part := range parts {
			allPendingToolResults = allPendingToolResults && part.Type == "tool_result"
			allPromptParts = allPromptParts && (part.Type == "text" || part.Type == "image" || part.Type == "document")
			switch {
			case record.Type == "user" && record.PromptID == "" && part.Type != "tool_result":
				evidence.promptID = ""
			case record.Type == "assistant" && part.Type == "tool_use":
				sawToolUse = true
				if _, found := tools[part.ID]; found || len(tools) >= 10000 || !validTaskID(part.ID) {
					return claudeJournalEvidence{}, errors.New("ambiguous Claude tool invocation")
				}
				tool := toolObservation{name: part.Name}
				if follows && record.Message.StopReason == "tool_use" {
					tool.prompt = pendingPrompt
				}
				tools[part.ID] = tool
			case record.Type == "user" && part.Type == "tool_result":
				tool, found := tools[part.ToolUseID]
				if !found || tool.matched {
					return claudeJournalEvidence{}, errors.New("ambiguous Claude tool result")
				}
				allPendingToolResults = allPendingToolResults && tool.prompt != "" && tool.prompt == pendingPrompt
				// An error result can be written after a command already made
				// external changes. It does not establish a safe continuation.
				if part.IsError && tool.prompt != "" && tool.prompt == pendingPrompt {
					evidence.failedToolPrompt = tool.prompt
				}
				tool.matched = true
				tools[part.ToolUseID] = tool
				if len(parts) == 1 {
					id, err := claudeBackgroundTaskID(tool.name, record.ToolUseResult)
					if err != nil {
						return claudeJournalEvidence{}, err
					}
					if id != "" {
						if _, exists := background[id]; exists || !validTaskID(id) {
							return claudeJournalEvidence{}, errors.New("ambiguous Claude background task")
						}
						background[id] = part.ToolUseID
					}
				}
			}
		}
		plainPrompt := len(record.Message.Content) != 0 && record.Message.Content[0] == '"'
		switch {
		case !validTaskID(record.UUID) || record.IsMeta != nil && *record.IsMeta:
			pendingTail = ""
		case record.Type == "user" && record.PromptID != "" && (plainPrompt || allPromptParts):
			pendingPrompt, pendingTail, awaitingToolResult = record.PromptID, record.UUID, false
			evidence.pendingOffset, evidence.pendingSequence, evidence.pendingReason = offset, sequence, claudePromptPendingReason
		case record.Type == "assistant" && follows && record.Message.StopReason == "tool_use" && sawToolUse:
			pendingTail, awaitingToolResult = record.UUID, true
		case record.Type == "user" && follows && awaitingToolResult && record.PromptID == pendingPrompt && allPendingToolResults:
			pendingTail = record.UUID
			evidence.pendingOffset, evidence.pendingSequence, evidence.pendingReason = offset, sequence, claudeFollowupPendingReason
		default:
			pendingTail = ""
		}
	}
	if sawUser {
		for _, tool := range tools {
			if !tool.matched {
				evidence.unmatched = true
				break
			}
		}
	}
	evidence.background = len(background) != 0 || pendingAgents > 0
	return evidence, nil
}

// Each qualified Claude tool reports a different structured launch receipt.
func claudeBackgroundTaskID(tool string, raw json.RawMessage) (string, error) {
	if len(raw) == 0 || raw[0] != '{' {
		return "", nil
	}
	switch tool {
	case "Bash", "Monitor", "Agent":
	default:
		return "", nil
	}
	var result struct {
		BackgroundTaskID string `json:"backgroundTaskId"`
		TaskID           string `json:"taskId"`
		Persistent       *bool  `json:"persistent"`
		TimeoutMS        *int64 `json:"timeoutMs"`
		AgentID          string `json:"agentId"`
		IsAsync          bool   `json:"isAsync"`
		Status           string `json:"status"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	switch {
	case tool == "Bash":
		return result.BackgroundTaskID, nil
	case tool == "Monitor" && result.Persistent != nil && result.TimeoutMS != nil && *result.TimeoutMS > 0:
		return result.TaskID, nil
	case tool == "Agent" && result.IsAsync && result.Status == "async_launched":
		return result.AgentID, nil
	default:
		return "", nil
	}
}

// The caller verifies the notification origin. Only a terminal notification
// with both provider-assigned IDs can settle an observed background command.
func claudeCompletedBackgroundTask(content json.RawMessage) (string, string) {
	var message string
	if json.Unmarshal(content, &message) != nil || !strings.HasPrefix(strings.TrimSpace(message), "<task-notification>") {
		return "", ""
	}
	var notice struct {
		XMLName xml.Name `xml:"task-notification"`
		Tasks   []string `xml:"task-id"`
		Tools   []string `xml:"tool-use-id"`
		Status  []string `xml:"status"`
	}
	if xml.Unmarshal([]byte(message), &notice) != nil || len(notice.Tasks) != 1 || len(notice.Tools) != 1 ||
		len(notice.Status) != 1 || notice.Status[0] != "completed" {
		return "", ""
	}
	return notice.Tasks[0], notice.Tools[0]
}

func claudePendingContextAttachment(kind string) bool {
	switch kind {
	case "environment", "model", "total_tokens_reminder", "session_context", "date", "remote_session_change", "prompt_snapshot":
		return true
	default:
		return false
	}
}
