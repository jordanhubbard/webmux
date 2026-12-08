//go:build linux

package handoffsource

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func fixtureToolName(body []byte, wanted string) string {
	var request struct {
		Tools []map[string]any `json:"tools"`
	}
	if json.Unmarshal(body, &request) != nil {
		return ""
	}
	var walk func([]map[string]any, string) string
	walk = func(tools []map[string]any, prefix string) string {
		for _, tool := range tools {
			name, _ := tool["name"].(string)
			if name == wanted {
				return prefix + name
			}
			if nested, ok := tool["tools"].([]any); ok {
				children := []map[string]any{}
				for _, child := range nested {
					if row, ok := child.(map[string]any); ok {
						children = append(children, row)
					}
				}
				if got := walk(children, prefix+name+"."); got != "" {
					return got
				}
			}
		}
		return ""
	}
	return walk(request.Tools, "")
}
func serveCompletionResponse(t *testing.T, w http.ResponseWriter, body []byte, step int64) {
	t.Helper()
	var item map[string]any
	if step == 1 || step == 2 {
		wanted := "exec_command"
		script := `from pathlib import Path; assert Path("unfinished.txt").read_text() == "original progress and required validation remain unfinished\n"; Path("result.txt").write_text("original scope W1049 satisfied\n"); print("required original validation passed")`
		argsRaw, _ := json.Marshal(map[string]any{"cmd": "python3 -c '" + script + "'", "yield_time_ms": 1000, "max_output_tokens": 1000})
		args := string(argsRaw)
		if step == 2 {
			if !strings.Contains(string(body), "required original validation passed") {
				t.Error("native validation tool did not succeed before goal completion")
			}
			wanted = "update_goal"
			args = `{"status":"complete"}`
		}
		name := fixtureToolName(body, wanted)
		if name == "" {
			t.Errorf("official native fixture lacks required tool %s", wanted)
			http.Error(w, "missing fixture tool", 500)
			return
		}
		item = map[string]any{"type": "function_call", "id": fmt.Sprintf("fixture-item-%d", step), "call_id": fmt.Sprintf("fixture-call-%d", step), "name": name, "arguments": args}
	} else {
		item = map[string]any{"type": "message", "id": "fixture-final-message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "Original work and required validation complete."}}}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	events := []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": fmt.Sprintf("fixture-response-%d", step)}},
		{"type": "response.output_item.done", "item": item},
		{"type": "response.completed", "response": map[string]any{"id": fmt.Sprintf("fixture-response-%d", step), "usage": map[string]int{"input_tokens": 17, "output_tokens": 5, "total_tokens": 22}}},
	}
	for _, event := range events {
		raw, _ := json.Marshal(event)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
	}
}
