package clauderuntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const journalWindow = 256 * 1024

// journal reads only a bounded tail from the enrolled conversation's native
// file. It never enables logging or follows a journal/project symlink. A missing
// page or record is unknown delivery, never evidence that sending is safe again.
func (c *Catalog) journal(expected Snapshot) ([]byte, bool, bool, error) {
	root := filepath.Join(c.enrollment.ConfigDir, "projects")
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return nil, false, false, nil
	}
	if !protectedDirectory(root) {
		return nil, false, false, ErrUnavailable
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, false, false, ErrUnavailable
	}
	projects, err := dir.ReadDir(257)
	dir.Close()
	if err != nil && err != io.EOF || len(projects) > 256 {
		return nil, false, false, ErrUnavailable
	}
	path := ""
	for _, project := range projects {
		if !project.IsDir() || project.Type()&os.ModeSymlink != 0 {
			continue
		}
		candidate := filepath.Join(root, project.Name(), expected.ID+".jsonl")
		info, e := os.Lstat(candidate)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !info.Mode().IsRegular() {
			return nil, false, false, ErrUnavailable
		}
		if path != "" {
			return nil, false, false, ErrUnavailable
		}
		path = candidate
	}
	if path == "" {
		return nil, false, false, nil
	}
	if !protectedDirectory(filepath.Dir(path)) {
		return nil, false, false, ErrUnavailable
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false, false, ErrUnavailable
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, false, false, ErrUnavailable
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != c.enrollment.UID || info.Mode().Perm()&0022 != 0 {
		return nil, false, false, ErrUnavailable
	}
	start := max(int64(0), info.Size()-journalWindow)
	if _, err = file.Seek(start, io.SeekStart); err != nil {
		return nil, false, false, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(file, journalWindow))
	if err != nil {
		return nil, false, false, ErrUnavailable
	}
	if start > 0 {
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			raw = raw[i+1:]
		} else {
			raw = nil
		}
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(current, info) {
		return nil, false, false, ErrUnavailable
	}
	return raw, true, start > 0, nil
}

// Receipt qualifies a native user message, not a queue-operation/enqueue record
// or a tool/stdout echo. It binds the exact dispatch-tagged content and native
// authenticated peer process to the original conversation incarnation.
func (c *Catalog) Receipt(ctx context.Context, owner string, expected Snapshot, advice Advice, text string, assert func() error) (Evidence, error) {
	out := Evidence{Outcome: "unknown"}
	if !adviceID.MatchString(advice.ID) || advice.SenderPID <= 1 || advice.SenderStart == "" {
		return out, ErrUnavailable
	}
	body := adviceBody(advice.ID, text)
	sum := sha256.Sum256([]byte(body))
	if advice.InputDigest != hex.EncodeToString(sum[:]) {
		return out, ErrUnavailable
	}
	fresh, err := c.Read(ctx, owner, expected.ID, assert)
	if err != nil || fresh.Instance != expected.Instance {
		return out, ErrUnavailable
	}
	raw, available, truncated, err := c.journal(expected)
	out.Available, out.Truncated = available, truncated
	if err != nil {
		return out, err
	}
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		if !bytes.Contains(line, []byte(advice.ID)) {
			continue
		}
		var row struct {
			Type      string `json:"type"`
			ID        string `json:"uuid"`
			Session   string `json:"sessionId"`
			Cwd       string `json:"cwd"`
			Version   string `json:"version"`
			Prompt    string `json:"promptId"`
			Sidechain *bool  `json:"isSidechain"`
			Meta      *bool  `json:"isMeta"`
			Source    string `json:"promptSource"`
			Message   struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			Origin struct {
				Kind  string `json:"kind"`
				PID   int    `json:"verifiedPeerPid"`
				Start string `json:"verifiedPeerProcStart"`
				Local *bool  `json:"verifiedLocal"`
			} `json:"origin"`
		}
		if json.Unmarshal(line, &row) != nil || row.Type != "user" || row.Session != expected.ID || row.Cwd != expected.cwd || row.Version != expected.Version || !nativeID.MatchString(row.ID) || !nativeID.MatchString(row.Prompt) || row.Sidechain == nil || *row.Sidechain || row.Meta == nil || !*row.Meta || row.Source != "system" || row.Message.Role != "user" || row.Origin.Kind != "peer" || (row.Origin.Local != nil && !*row.Origin.Local) || row.Origin.PID != advice.SenderPID || row.Origin.Start != advice.SenderStart || strings.Count(row.Message.Content, body) != 1 {
			continue
		}
		if out.NativeUserID != "" {
			return Evidence{Outcome: "unknown", Available: available, Truncated: truncated}, ErrUnavailable
		}
		out.Outcome, out.NativeUserID, out.PromptID = "delivered", row.ID, row.Prompt
	}
	last, err := c.Read(ctx, owner, expected.ID, assert)
	if err != nil || last.Instance != expected.Instance {
		return Evidence{Outcome: "unknown"}, ErrUnavailable
	}
	return out, nil
}

// History projects a bounded native journal window; absence and truncation stay
// explicit. It never enables either native or terminal recording.
func (c *Catalog) History(ctx context.Context, owner string, expected Snapshot, assert func() error) (History, error) {
	out := History{Items: []HistoryItem{}}
	fresh, err := c.Read(ctx, owner, expected.ID, assert)
	if err != nil || fresh.Instance != expected.Instance {
		return out, ErrUnavailable
	}
	raw, available, truncated, err := c.journal(expected)
	out.Available, out.Truncated = available, truncated
	if err != nil {
		return out, err
	}
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		var row struct {
			ID        string `json:"uuid"`
			Session   string `json:"sessionId"`
			Cwd       string `json:"cwd"`
			Version   string `json:"version"`
			Type      string `json:"type"`
			Sidechain bool   `json:"isSidechain"`
			Time      string `json:"timestamp"`
			Message   struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		// A conversation can cd into a worktree or another directory while its
		// native registration retains the launch directory. History belongs to
		// the enrolled conversation, not to that directory. The protected journal,
		// exact session/version and fresh incarnation checks establish its scope.
		// Receipt matching remains stricter and is independent of this read path.
		if json.Unmarshal(line, &row) != nil || row.Session != expected.ID || row.Version != expected.Version || row.Sidechain || row.Type != "user" && row.Type != "assistant" {
			continue
		}
		text := ""
		if json.Unmarshal(row.Message.Content, &text) != nil {
			var blocks []struct {
				Type    string          `json:"type"`
				Text    string          `json:"text"`
				Name    string          `json:"name"`
				Input   json.RawMessage `json:"input"`
				Content json.RawMessage `json:"content"`
			}
			if json.Unmarshal(row.Message.Content, &blocks) != nil {
				continue
			}
			for _, block := range blocks {
				switch block.Type {
				case "text":
					text += block.Text + "\n"
				case "tool_use":
					text += "Tool " + block.Name + ": " + string(block.Input) + "\n"
				case "tool_result":
					var result string
					if json.Unmarshal(block.Content, &result) == nil {
						text += "Tool result: " + result + "\n"
					}
				}
				if len(text) > 8192 {
					break
				}
			}
		}
		if len(text) > 8192 {
			text = strings.ToValidUTF8(text[:8192], "")
			out.Truncated = true
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		out.Items = append(out.Items, HistoryItem{ID: row.ID, Role: row.Message.Role, Text: text, Timestamp: row.Time})
		if len(out.Items) > 32 {
			out.Items = out.Items[1:]
			out.Truncated = true
		}
	}
	last, err := c.Read(ctx, owner, expected.ID, assert)
	if err != nil || last.Instance != expected.Instance {
		return History{Items: []HistoryItem{}}, ErrUnavailable
	}
	return out, nil
}
