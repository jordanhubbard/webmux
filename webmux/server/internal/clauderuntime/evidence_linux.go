package clauderuntime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const journalWindow = 256 * 1024

// openJournal selects one owned, unambiguous native conversation file without
// enabling logging or following a journal/project symlink.
func (c *Catalog) openJournal(expected Snapshot) (*os.File, error) {
	root := filepath.Join(c.enrollment.ConfigDir, "projects")
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return nil, os.ErrNotExist
	}
	if !protectedDirectory(root) {
		return nil, ErrUnavailable
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, ErrUnavailable
	}
	projects, err := dir.ReadDir(257)
	dir.Close()
	if err != nil && err != io.EOF || len(projects) > 256 {
		return nil, ErrUnavailable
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
			return nil, ErrUnavailable
		}
		if path != "" {
			return nil, ErrUnavailable
		}
		path = candidate
	}
	if path == "" {
		return nil, os.ErrNotExist
	}
	if !protectedDirectory(filepath.Dir(path)) {
		return nil, ErrUnavailable
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrUnavailable
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, ErrUnavailable
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != c.enrollment.UID || info.Mode().Perm()&0022 != 0 {
		file.Close()
		return nil, ErrUnavailable
	}
	return file, nil
}

// Display history remains a bounded tail. Receipt reconciliation uses its own
// resumable scan; missing evidence never permits another native input attempt.
func (c *Catalog) journal(expected Snapshot) ([]byte, bool, bool, error) {
	file, err := c.openJournal(expected)
	if os.IsNotExist(err) {
		return nil, false, false, nil
	}
	if err != nil {
		return nil, false, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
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
	current, err := os.Lstat(file.Name())
	if err != nil || !os.SameFile(current, info) {
		return nil, false, false, ErrUnavailable
	}
	return raw, true, start > 0, nil
}

// Receipt is a bounded convenience read. Persistent reconciliation must use
// ReceiptPage and retain its private cursor when more native records remain.
func (c *Catalog) Receipt(ctx context.Context, owner string, expected Snapshot, advice Advice, text string, assert func() error) (Evidence, error) {
	cursor := ""
	var result Evidence
	for page := 0; page < 4; page++ {
		evidence, next, err := c.ReceiptPage(ctx, owner, expected, advice, text, cursor, assert)
		if err != nil || next == nil {
			return evidence, err
		}
		result, cursor = evidence, *next
	}
	return result, nil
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
