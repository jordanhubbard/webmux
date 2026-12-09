package httpapi

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateNativeTerminalChurnTrace(t *testing.T) {
	root := os.Getenv("WEBMUX_REVIEWER_TRACE_ROOT")
	if root == "" {
		t.Skip("explicit owner-private trace replay only")
	}
	read := func(name string) map[string]struct {
		Tail struct {
			Data string `json:"data"`
			Size int64  `json:"size"`
		} `json:"tail"`
	} {
		t.Helper()
		raw, e := os.ReadFile(filepath.Join(root, name))
		if e != nil {
			t.Fatal(e)
		}
		var packet struct {
			Logs map[string]struct {
				Tail struct {
					Data string `json:"data"`
					Size int64  `json:"size"`
				} `json:"tail"`
			} `json:"logs"`
		}
		if json.Unmarshal(raw, &packet) != nil {
			t.Fatal("invalid private capture")
		}
		return packet.Logs
	}
	first, last := read("sample-231327.json"), read("sample-231503.json")
	for id, row := range first {
		raw, e := os.ReadFile(filepath.Join(root, id+"-full-prefix.bin"))
		if e != nil {
			t.Fatal(e)
		}
		_ = row
		left, e := evaluatorRecordedTail(bytes.NewReader(raw), first[id].Tail.Size, 8000)
		if e != nil {
			t.Fatal(e)
		}
		right, e := evaluatorRecordedTail(bytes.NewReader(raw), last[id].Tail.Size, 8000)
		if e != nil {
			t.Fatal(e)
		}
		if left != right {
			if os.WriteFile(filepath.Join(root, id+"-before.txt"), []byte(left), 0600) != nil || os.WriteFile(filepath.Join(root, id+"-after.txt"), []byte(right), 0600) != nil {
				t.Fatal("private evidence write")
			}
			t.Errorf("terminal %s: unchanged task log plus clock repaint changed review evidence (%d -> %d bytes); private normalized evidence retained", id, len(left), len(right))
		}
	}
}
