//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"math"
	"time"
)

// TaskBackground describes only commands retained by Codex's managed terminal
// registry. It cannot attest that detached children or remote work have stopped.
// Command lines, working directories and OS process identifiers stay private.
type TaskBackground struct {
	Status     string    `json:"status"`
	Count      int       `json:"count"`
	CPUPercent *float64  `json:"cpu_percent"`
	RSSBytes   *uint64   `json:"rss_bytes"`
	ObservedAt time.Time `json:"observed_at"`
}

func (b TaskBackground) Empty() bool { return b.Status == "available" && b.Count == 0 }

func (c *Client) taskBackground(ctx context.Context, thread string, assert func() error) TaskBackground {
	out := TaskBackground{Status: "unavailable", ObservedAt: time.Now().UTC()}
	cursor := ""
	seenCursor := map[string]bool{}
	seenProcess := map[string]bool{}
	cpu, rss := float64(0), uint64(0)
	allCPU, allRSS := true, true
	for page := 0; page < 4; page++ {
		params := map[string]any{"threadId": thread, "limit": 32}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var raw json.RawMessage
		if err := c.call(ctx, 18, "thread/backgroundTerminals/list", params, &raw, assert); err != nil {
			return out
		}
		if !uniqueJSON(raw) || !canonicalTranscriptFields(raw, "data", "nextCursor") {
			return out
		}
		var response struct {
			Data       *[]json.RawMessage `json:"data"`
			NextCursor *string            `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &response) != nil || response.Data == nil || len(*response.Data) > 32 {
			return out
		}
		for _, rawRow := range *response.Data {
			if !canonicalTranscriptFields(rawRow, "processId", "cpuPercent", "rssKb") {
				return out
			}
			var row struct {
				ProcessID  string   `json:"processId"`
				CPUPercent *float64 `json:"cpuPercent"`
				RSSKB      *uint64  `json:"rssKb"`
			}
			if json.Unmarshal(rawRow, &row) != nil {
				return out
			}
			if !safeText(row.ProcessID, 192) || seenProcess[row.ProcessID] {
				return out
			}
			seenProcess[row.ProcessID] = true
			if row.CPUPercent == nil {
				allCPU = false
			} else {
				if math.IsNaN(*row.CPUPercent) || math.IsInf(*row.CPUPercent, 0) || *row.CPUPercent < 0 {
					return out
				}
				cpu += *row.CPUPercent
				if math.IsInf(cpu, 0) {
					return out
				}
			}
			if row.RSSKB == nil {
				allRSS = false
			} else {
				if *row.RSSKB > math.MaxUint64/1024 || math.MaxUint64-rss < *row.RSSKB*1024 {
					return out
				}
				rss += *row.RSSKB * 1024
			}
		}
		out.Count = len(seenProcess)
		out.Status = "partial"
		if response.NextCursor == nil {
			if assert == nil || assert() != nil {
				return TaskBackground{Status: "unavailable", ObservedAt: out.ObservedAt}
			}
			out.Status = "available"
			if allCPU {
				out.CPUPercent = &cpu
			}
			if allRSS {
				out.RSSBytes = &rss
			}
			return out
		}
		cursor = *response.NextCursor
		if !safeText(cursor, 4096) || seenCursor[cursor] {
			return out
		}
		seenCursor[cursor] = true
	}
	return out
}
