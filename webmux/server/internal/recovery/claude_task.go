package recovery

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const claudeCompleteReason = "native-claude-turn-complete"

// A completed turn needs both an authenticated quiet Stop observation and the
// later settlement records for that exact prompt in the original journal.
func inspectClaudeTask(ctx context.Context, a Activity) *TaskCheckpoint {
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
	if err != nil || !evidence.unmatched && !interrupted && !complete {
		return checkpoint
	}
	after, err := file.Stat()
	current, currentErr := directory.Lstat(relative)
	if err != nil || currentErr != nil || !os.SameFile(before, current) || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) || !after.ModTime().Equal(current.ModTime()) || after.Size() != current.Size() {
		return checkpoint
	}
	switch {
	case evidence.unmatched:
		checkpoint.Reason = "native-claude-tool-outcome-uncertain"
	case interrupted:
		checkpoint.Reason = "native-claude-user-interrupt-recorded"
	case complete:
		checkpoint.Status, checkpoint.Scope, checkpoint.Reason = "complete", "turn", claudeCompleteReason
		checkpoint.TaskID, checkpoint.SourceFile = evidence.promptID, a.NativeStateFile
		checkpoint.SourceBytes, checkpoint.SourceModified = before.Size(), before.ModTime().UnixNano()
		checkpoint.SourceDigest = hex.EncodeToString(digest.Sum(nil))
		checkpoint.BoundaryOffset, checkpoint.Sequence = evidence.settledOffset, evidence.settledSequence
	}
	return checkpoint
}

type claudeJournalEvidence struct {
	promptID        string
	unmatched       bool
	settledOffset   int64
	settledSequence uint64
}

func inspectClaudeJournal(ctx context.Context, reader *bufio.Reader, a Activity) (claudeJournalEvidence, error) {
	var evidence claudeJournalEvidence
	var sawUser, assistantEnded bool
	var stopSummary string
	var offset int64
	var sequence uint64
	tools := make(map[string]bool)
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
			Message               struct {
				Content    json.RawMessage `json:"content"`
				StopReason string          `json:"stop_reason"`
			} `json:"message"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			return claudeJournalEvidence{}, err
		}
		if record.IsSidechain || record.Type != "user" && record.Type != "assistant" && record.Type != "system" {
			continue
		}
		if record.SessionID != a.NativeSessionID || !filepath.IsAbs(record.Cwd) || record.Cwd != a.Cwd && !sameDirectory(record.Cwd, a.Cwd) {
			return claudeJournalEvidence{}, errors.New("Claude journal conversation or project changed")
		}
		if record.Type == "system" {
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
		if len(record.Message.Content) == 0 || record.Message.Content[0] != '[' {
			continue
		}
		var parts []struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			ToolUseID string `json:"tool_use_id"`
		}
		if err := json.Unmarshal(record.Message.Content, &parts); err != nil {
			return claudeJournalEvidence{}, err
		}
		for _, part := range parts {
			switch {
			case record.Type == "user" && record.PromptID == "" && part.Type != "tool_result":
				evidence.promptID = ""
			case record.Type == "assistant" && part.Type == "tool_use":
				if _, found := tools[part.ID]; found || len(tools) >= 10000 || !validTaskID(part.ID) {
					return claudeJournalEvidence{}, errors.New("ambiguous Claude tool invocation")
				}
				tools[part.ID] = false
			case record.Type == "user" && part.Type == "tool_result":
				if matched, found := tools[part.ToolUseID]; !found || matched {
					return claudeJournalEvidence{}, errors.New("ambiguous Claude tool result")
				}
				tools[part.ToolUseID] = true
			}
		}
	}
	if sawUser {
		for _, matched := range tools {
			if !matched {
				evidence.unmatched = true
				break
			}
		}
	}
	return evidence, nil
}
