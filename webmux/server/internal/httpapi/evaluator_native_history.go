package httpapi

import (
	"encoding/json"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// This is a sample of one authorized API page, not a complete conversation or
// tool-time accounting. Preserve record identity/status even when output is big.
type evaluatorNativeWindow struct {
	Items           []protocol.TranscriptItem `json:"items"`
	InputItems      int                       `json:"input_items"`
	OmittedItems    int                       `json:"omitted_items"`
	TruncatedItems  int                       `json:"truncated_items"`
	HistoryComplete bool                      `json:"history_complete"`
}

func evaluatorNativeHistory(items []protocol.TranscriptItem, limit int) []byte {
	w := evaluatorNativeWindow{Items: []protocol.TranscriptItem{}, InputItems: len(items), OmittedItems: len(items)}
	base, _ := json.Marshal(w)
	if len(base) > limit {
		if limit >= 2 {
			return []byte("[]")
		}
		return nil
	}
	count := min(8, len(items), max(1, (limit-len(base))/256))
	if count == 0 {
		return base
	}
	// Omitted-count digits can only shrink. Truncation count remains one digit.
	// Reserve array commas, then divide space fairly across the newest records.
	budget := (limit - len(base) - (count - 1)) / count
	available := items[:min(32, len(items))]
	next := 0
	for index, item := range available {
		next = index
		if len(w.Items) == count {
			break
		}
		next = index + 1
		selected, ok := fitEvaluatorNativeItem(item, budget)
		if !ok {
			continue
		} // An oversized identity must not hide every later record.
		w.Items = append(w.Items, selected)
		w.OmittedItems--
		if selected.Truncated {
			w.TruncatedItems++
		}
	}
	raw, _ := json.Marshal(w)
	// Small records leave room after the fair sample. Use it for older context
	// instead of discarding records that the original prefix window could show.
	for _, item := range available[next:] {
		selected, ok := fitEvaluatorNativeItem(item, limit-len(raw)-8)
		if !ok {
			continue
		}
		candidate := w
		candidate.Items = append(w.Items, selected)
		candidate.OmittedItems--
		if selected.Truncated {
			candidate.TruncatedItems++
		}
		encoded, _ := json.Marshal(candidate)
		if len(encoded) <= limit {
			w = candidate
			raw = encoded
		}
	}
	return raw
}

func fitEvaluatorNativeItem(item protocol.TranscriptItem, budget int) (protocol.TranscriptItem, bool) {
	raw, err := json.Marshal(item)
	if err != nil {
		return item, false
	}
	if len(raw) <= budget {
		return item, true
	}
	runes := []rune(item.Text)
	item.Truncated = true
	// Prefix keeps introductory context; suffix keeps the latest output. The
	// marker and structured flag explicitly identify missing middle text.
	const marker = "\n[WebMux excerpt: middle omitted]\n"
	best := item
	best.Text = marker
	raw, _ = json.Marshal(best)
	if len(raw) > budget {
		return item, false
	}
	low, high := 0, len(runes)-1
	for low <= high {
		keep := (low + high) / 2
		head := keep * 3 / 4
		tail := keep - head
		candidate := item
		candidate.Text = string(runes[:head]) + marker + string(runes[len(runes)-tail:])
		raw, _ = json.Marshal(candidate)
		if len(raw) <= budget {
			best = candidate
			low = keep + 1
		} else {
			high = keep - 1
		}
	}
	return best, true
}
