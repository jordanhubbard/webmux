package clauderuntime

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const receiptPageBytes = 256 << 10
const receiptMaxLine = 8 << 20

// Private pagination is retained by the coordinator, never interpreted as an
// execution permit. Candidate/context offsets are re-read and verified before
// producing a receipt; serialized cursor claims alone cannot acknowledge input.
type receiptCursor struct {
	Key       string `json:"key"`
	Offset    int64  `json:"offset"`
	End       int64  `json:"end"`
	Anchor    string `json:"anchor"`
	Candidate int64  `json:"candidate"`
	Context   int64  `json:"context"`
	Rendered  string `json:"rendered"`
	Count     int    `json:"count"`
}

func receiptLine(reader *bufio.Reader) ([]byte, error) {
	var raw []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(raw)+len(fragment) > receiptMaxLine {
			return nil, ErrUnavailable
		}
		raw = append(raw, fragment...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return raw, err
	}
}

func journalAnchor(file *os.File, end int64) string {
	first, last := make([]byte, min(end, 128)), make([]byte, min(end, 128))
	if _, err := file.ReadAt(first, 0); err != nil && err != io.EOF {
		return ""
	}
	if _, err := file.ReadAt(last, max(int64(0), end-128)); err != nil && err != io.EOF {
		return ""
	}
	sum := sha256.Sum256(append(first, last...))
	return hex.EncodeToString(sum[:])
}

// ReceiptPage scans an append-bounded native journal instead of assuming that
// pending advice remains in a recent display-log tail. A page may finish one
// larger native record (up to 8 MiB). Partial/oversized records stay unknown.
func (c *Catalog) ReceiptPage(ctx context.Context, owner string, expected Snapshot, advice Advice, text, cursor string, assert func() error) (Evidence, *string, error) {
	out := Evidence{Outcome: "unknown"}
	if assert == nil {
		return out, nil, ErrUnavailable
	}
	body := adviceBody(advice.ID, text)
	sum := sha256.Sum256([]byte(body))
	if !adviceID.MatchString(advice.ID) || advice.SenderPID <= 1 || advice.SenderStart == "" || advice.InputDigest != hex.EncodeToString(sum[:]) {
		return out, nil, ErrUnavailable
	}
	fresh, err := c.Read(ctx, owner, expected.ID, assert)
	if err != nil || fresh.Instance != expected.Instance {
		return out, nil, ErrUnavailable
	}
	file, err := c.openJournal(expected)
	if os.IsNotExist(err) {
		return out, nil, nil
	}
	if err != nil {
		return out, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return out, nil, ErrUnavailable
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return out, nil, ErrUnavailable
	}
	key := digest([]any{expected.ID, expected.Instance, advice.ID, advice.InputDigest, advice.SenderPID, advice.SenderStart, st.Dev, st.Ino})
	page := receiptCursor{Key: key, End: info.Size(), Candidate: -1, Context: -1}
	if cursor != "" {
		if len(cursor) > 4096 {
			return out, nil, ErrUnavailable
		}
		raw, e := base64.RawURLEncoding.DecodeString(cursor)
		if e != nil || json.Unmarshal(raw, &page) != nil || page.Key != key || page.Offset < 0 || page.End < page.Offset || page.End > info.Size() || page.Candidate < -1 || page.Context < -1 || page.Candidate >= page.Offset || page.Context >= page.Offset || page.Count < 0 || page.Count > 1 {
			return out, nil, ErrUnavailable
		}
		if journalAnchor(file, page.End) != page.Anchor {
			return out, nil, ErrUnavailable
		}
	} else {
		page.Anchor = journalAnchor(file, page.End)
	}
	if page.Anchor == "" {
		return out, nil, ErrUnavailable
	}
	out.Available = true
	start := page.Offset
	reader := bufio.NewReaderSize(io.NewSectionReader(file, page.Offset, page.End-page.Offset), 64<<10)
	for page.Offset < page.End && page.Offset-start < receiptPageBytes {
		if ctx.Err() != nil || assert() != nil {
			return out, nil, ErrUnavailable
		}
		offset := page.Offset
		raw, e := receiptLine(reader)
		if e != nil {
			return out, nil, ErrUnavailable
		}
		page.Offset += int64(len(raw))
		if entry, rendered, valid := matchReceiptRecord(raw, expected, advice, body); valid {
			page.Count++
			if page.Count > 1 {
				return out, nil, ErrUnavailable
			}
			page.Candidate, page.Rendered = offset, rendered
			if entry.PromptID != "" {
				page.Context = -1
			}
		} else if page.Rendered != "" && matchReceiptContext(raw, expected.ID, page.Rendered) {
			page.Context = offset
		}
	}
	current, err := os.Lstat(file.Name())
	last, nativeErr := c.Read(ctx, owner, expected.ID, assert)
	if err != nil || !os.SameFile(info, current) || current.Size() < page.End || journalAnchor(file, page.End) != page.Anchor || nativeErr != nil || last.Instance != expected.Instance {
		return Evidence{Outcome: "unknown"}, nil, ErrUnavailable
	}
	if page.Offset < page.End {
		out.Truncated = true
		raw, _ := json.Marshal(page)
		next := base64.RawURLEncoding.EncodeToString(raw)
		return out, &next, nil
	}
	if page.Count != 1 || page.Candidate < 0 {
		return out, nil, nil
	}
	// Re-read proof records from the pinned file. A stale or modified private
	// cursor must not substitute its remembered result for native evidence.
	readAt := func(offset int64) []byte {
		if offset < 0 || offset >= page.End {
			return nil
		}
		raw, e := receiptLine(bufio.NewReaderSize(io.NewSectionReader(file, offset, page.End-offset), 64<<10))
		if e != nil {
			return nil
		}
		return raw
	}
	proof, rendered, valid := matchReceiptRecord(readAt(page.Candidate), expected, advice, body)
	if !valid {
		return out, nil, ErrUnavailable
	}
	if rendered != "" && (page.Context <= page.Candidate || !matchReceiptContext(readAt(page.Context), expected.ID, rendered)) {
		return out, nil, nil
	}
	proof.Available = true
	last, err = c.Read(ctx, owner, expected.ID, assert)
	if err != nil || last.Instance != expected.Instance {
		return Evidence{Outcome: "unknown"}, nil, ErrUnavailable
	}
	return proof, nil, nil
}

func matchReceiptRecord(raw []byte, expected Snapshot, advice Advice, body string) (Evidence, string, bool) {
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
		Origin     receiptOrigin `json:"origin"`
		Attachment struct {
			Type     string        `json:"type"`
			Prompt   string        `json:"prompt"`
			Source   string        `json:"source_uuid"`
			Delivery string        `json:"delivery_id"`
			Mode     string        `json:"commandMode"`
			Meta     *bool         `json:"isMeta"`
			Origin   receiptOrigin `json:"origin"`
		} `json:"attachment"`
		Rendered []struct {
			Content string `json:"content"`
		} `json:"rendered"`
		RenderedRole string `json:"renderedRole"`
	}
	if !bytes.Contains(raw, []byte(advice.ID)) || json.Unmarshal(raw, &row) != nil || row.Session != expected.ID || row.Version != expected.Version || !nativeID.MatchString(row.ID) || row.Sidechain == nil || *row.Sidechain {
		return Evidence{}, "", false
	}
	// Advice is conversation-scoped: a worker may enter a worktree after
	// launch. The pinned journal, session, native instance and authenticated
	// sender bind this receipt; cwd is not a task or execution authority.
	if row.Type == "user" && filepath.IsAbs(row.Cwd) && nativeID.MatchString(row.Prompt) && row.Meta != nil && *row.Meta && row.Source == "system" && row.Message.Role == "user" && row.Origin.matches(advice) && strings.Count(row.Message.Content, body) == 1 {
		return Evidence{Outcome: "delivered", NativeUserID: row.ID, PromptID: row.Prompt, RecordKind: "user"}, "", true
	}
	a := row.Attachment
	// Interactive 2.1.337 consumes peer advice as a system attachment after
	// dequeue, rather than fabricating a user prompt. Conversation scope allows
	// a changed cwd; exact session, native sender identity and context are bound.
	if expected.Version != "2.1.337" || row.Type != "attachment" || !filepath.IsAbs(row.Cwd) || a.Type != "queued_command" || a.Mode != "prompt" || a.Meta == nil || !*a.Meta || !a.Origin.matches(advice) || a.Prompt != body || !nativeID.MatchString(a.Source) || !nativeID.MatchString(a.Delivery) || row.RenderedRole != "system" || len(row.Rendered) != 1 || strings.Count(row.Rendered[0].Content, body) != 1 {
		return Evidence{}, "", false
	}
	sum := sha256.Sum256([]byte(row.Rendered[0].Content))
	return Evidence{Outcome: "delivered", NativeUserID: row.ID, RecordKind: "attachment"}, hex.EncodeToString(sum[:]), true
}

type receiptOrigin struct {
	Kind  string `json:"kind"`
	PID   int    `json:"verifiedPeerPid"`
	Start string `json:"verifiedPeerProcStart"`
	Local *bool  `json:"verifiedLocal"`
}

func (o receiptOrigin) matches(a Advice) bool {
	return o.Kind == "peer" && o.PID == a.SenderPID && o.Start == a.SenderStart && (o.Local == nil || *o.Local)
}

func matchReceiptContext(raw []byte, session, rendered string) bool {
	var row struct {
		Type    string `json:"type"`
		Session string `json:"sessionId"`
		Message struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &row) != nil || row.Type != "api-request-blob" || row.Session != session || row.Message.Role != "user" {
		return false
	}
	for _, block := range row.Message.Content {
		if block.Type == "text" {
			sum := sha256.Sum256([]byte(block.Text))
			if hex.EncodeToString(sum[:]) == rendered {
				return true
			}
		}
	}
	return false
}
