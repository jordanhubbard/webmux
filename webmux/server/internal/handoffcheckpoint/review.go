package handoffcheckpoint

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ReviewRollout reads a bounded excerpt from the original native conversation
// without loading it into a provider or exposing tool and configuration events.
func ReviewRollout(ctx context.Context, home, thread, cwd string, created int64) (string, error) {
	if err := privateStore(home); err != nil {
		return "", err
	}
	name, err := SelectedRollout(ctx, home, thread)
	if err != nil {
		return "", err
	}
	if !validRollout(name) {
		return "", ErrInvalid
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := openSource(root, filepath.FromSlash(name))
	if err != nil {
		return "", err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() || !supportedFile(before) ||
		before.Size() > 64<<20 {
		return "", ErrInvalid
	}
	lines := bufio.NewScanner(io.LimitReader(file, before.Size()+1))
	lines.Buffer(make([]byte, 4096), 1<<20)
	lines.Split(completeReviewLine)
	var anchor struct {
		Type    string `json:"type"`
		Payload struct {
			ID        string `json:"id"`
			Cwd       string `json:"cwd"`
			Timestamp string `json:"timestamp"`
		} `json:"payload"`
	}
	if !lines.Scan() || json.Unmarshal(lines.Bytes(), &anchor) != nil || anchor.Type != "session_meta" ||
		anchor.Payload.ID != thread || anchor.Payload.Cwd != cwd {
		return "", ErrInvalid
	}
	birth, err := time.Parse(time.RFC3339Nano, anchor.Payload.Timestamp)
	if err != nil || birth.Unix() != created {
		return "", ErrInvalid
	}
	const limit = 64 << 10
	text := ""
	for lines.Scan() {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		var row struct {
			Type    string `json:"type"`
			Payload struct {
				Type    string `json:"type"`
				Message string `json:"message"`
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"payload"`
		}
		if json.Unmarshal(lines.Bytes(), &row) != nil {
			return "", ErrInvalid
		}
		switch {
		case row.Type == "event_msg" && row.Payload.Type == "user_message" && row.Payload.Message != "":
			text += "You\n" + row.Payload.Message + "\n\n"
		case row.Type == "response_item" && row.Payload.Type == "message" && row.Payload.Role == "assistant":
			var parts []string
			for _, part := range row.Payload.Content {
				if part.Type == "output_text" && part.Text != "" {
					parts = append(parts, part.Text)
				}
			}
			if len(parts) != 0 {
				text += "Codex\n" + strings.Join(parts, "\n") + "\n\n"
			}
		}
		if len(text) > limit {
			text = strings.ToValidUTF8(text[len(text)-limit:], "")
		}
	}
	if err := lines.Err(); err != nil {
		return "", err
	}
	after, err := file.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", ErrChanged
	}
	return strings.TrimSpace(text), ctx.Err()
}

func completeReviewLine(data []byte, atEOF bool) (int, []byte, error) {
	advance, line, err := bufio.ScanLines(data, false)
	if advance == 0 && atEOF && len(data) != 0 {
		return 0, nil, fmt.Errorf("%w: incomplete native journal", ErrInvalid)
	}
	return advance, line, err
}
