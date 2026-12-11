package recovery

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// This journal observation explains why a task needs review. A matching tool
// result alone does not attest to completion or authorize automatic recovery.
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
	unmatched, promptID, err := inspectClaudeJournal(ctx, bufio.NewReaderSize(io.LimitReader(file, before.Size()+1), 64<<10), a)
	interrupted := a.claudeTurn != nil && a.claudeTurn.Interrupted && promptID == a.claudeTurn.PromptID
	if err != nil || !unmatched && !interrupted {
		return checkpoint
	}
	after, err := file.Stat()
	current, currentErr := directory.Lstat(relative)
	if err != nil || currentErr != nil || !os.SameFile(before, current) || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) || !after.ModTime().Equal(current.ModTime()) || after.Size() != current.Size() {
		return checkpoint
	}
	if unmatched {
		checkpoint.Reason = "native-claude-tool-outcome-uncertain"
	} else {
		checkpoint.Reason = "native-claude-user-interrupt-recorded"
	}
	return checkpoint
}

func inspectClaudeJournal(ctx context.Context, reader *bufio.Reader, a Activity) (bool, string, error) {
	var sawUser bool
	var lastPrompt string
	tools := make(map[string]bool)
	for {
		line, complete, err := taskRecord(ctx, reader)
		if !complete {
			if len(line) != 0 || !errors.Is(err, io.EOF) {
				return false, "", errors.New("unreadable or incomplete Claude journal record")
			}
			break
		}
		var record struct {
			Type        string `json:"type"`
			SessionID   string `json:"sessionId"`
			Cwd         string `json:"cwd"`
			IsSidechain bool   `json:"isSidechain"`
			PromptID    string `json:"promptId"`
			Message     struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			return false, "", err
		}
		if record.IsSidechain || record.Type != "user" && record.Type != "assistant" {
			continue
		}
		if record.SessionID != a.NativeSessionID || !filepath.IsAbs(record.Cwd) || record.Cwd != a.Cwd && !sameDirectory(record.Cwd, a.Cwd) {
			return false, "", errors.New("Claude journal conversation or project changed")
		}
		sawUser = sawUser || record.Type == "user"
		if record.Type == "user" && record.PromptID != "" {
			if !validTaskID(record.PromptID) {
				return false, "", errors.New("invalid Claude prompt identity")
			}
			lastPrompt = record.PromptID
		}
		if record.Type == "user" && record.PromptID == "" && len(record.Message.Content) > 0 && record.Message.Content[0] == '"' {
			lastPrompt = ""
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
			return false, "", err
		}
		for _, part := range parts {
			switch {
			case record.Type == "user" && record.PromptID == "" && part.Type != "tool_result":
				lastPrompt = ""
			case record.Type == "assistant" && part.Type == "tool_use":
				if _, found := tools[part.ID]; found || len(tools) >= 10000 || !validTaskID(part.ID) {
					return false, "", errors.New("ambiguous Claude tool invocation")
				}
				tools[part.ID] = false
			case record.Type == "user" && part.Type == "tool_result":
				if matched, found := tools[part.ToolUseID]; !found || matched {
					return false, "", errors.New("ambiguous Claude tool result")
				}
				tools[part.ToolUseID] = true
			}
		}
	}
	if sawUser {
		for _, matched := range tools {
			if !matched {
				return true, lastPrompt, nil
			}
		}
	}
	return false, lastPrompt, nil
}
