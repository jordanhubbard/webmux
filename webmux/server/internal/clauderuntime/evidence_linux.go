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
