package clauderuntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInteractivePeerReceiptRequiresConsumedAttachmentAndNativeContext(t *testing.T) {
	for _, kind := range []string{"delivered", "attachment-only", "wrong-origin", "wrong-session", "wrong-input", "wrong-context", "echo-context", "duplicate-after-pages", "replaced-file", "changed-input-cursor"} {
		t.Run(kind, func(t *testing.T) {
			f := peerTestFixture(t)
			f.row.Version = "2.1.337"
			f.write(t)
			snapshot := f.snapshot(t)
			text := "Retain validation and preserve the original task."
			body := adviceBody("interactive-receipt", text)
			sum := sha256.Sum256([]byte(body))
			advice := Advice{ID: "interactive-receipt", InputDigest: hex.EncodeToString(sum[:]), SenderPID: os.Getpid(), SenderStart: processStart(os.Getpid())}
			origin := map[string]any{"kind": "peer", "from": "unknown", "verifiedPeerPid": advice.SenderPID, "verifiedPeerProcStart": advice.SenderStart}
			rendered := "<system-reminder>" + body + "</system-reminder>"
			attachment := map[string]any{"type": "queued_command", "prompt": body, "source_uuid": fixtureUser, "delivery_id": fixtureUser, "commandMode": "prompt", "isMeta": true, "origin": origin}
			row := map[string]any{"type": "attachment", "uuid": fixtureUser, "sessionId": fixtureSession, "session_id": fixtureSession, "cwd": filepath.Join(f.root, ".worktrees", "current"), "version": f.row.Version, "isSidechain": false, "attachment": attachment, "renderedRole": "system", "rendered": []any{map[string]any{"content": rendered}}}
			api := map[string]any{"type": "api-request-blob", "sessionId": fixtureSession, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": rendered}}}}
			switch kind {
			case "wrong-origin":
				origin["verifiedPeerProcStart"] = "wrong"
			case "wrong-session":
				row["sessionId"] = fixtureUser
			case "wrong-input":
				attachment["prompt"] = body + "changed"
			case "wrong-context":
				api["message"] = map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "unrelated"}}}
			case "echo-context":
				api["type"] = "assistant"
			}
			encode := func(v any) []byte { raw, _ := json.Marshal(v); return append(raw, '\n') }
			padding := bytes.Repeat([]byte("{\"type\":\"progress\"}\n"), 20000)
			raw := append(append([]byte{}, padding...), encode(row)...)
			raw = append(raw, padding...)
			if kind != "attachment-only" {
				raw = append(raw, encode(api)...)
			}
			raw = append(raw, padding...)
			if kind == "duplicate-after-pages" {
				raw = append(raw, encode(row)...)
			}
			file := filepath.Join(f.root, "projects", "fixture", fixtureSession+".jsonl")
			if err := os.WriteFile(file, raw, 0600); err != nil {
				t.Fatal(err)
			}
			allow := func() error { return nil }
			cursor := ""
			pages := 0
			var result Evidence
			var err error
			for pages < 20 {
				var next *string
				result, next, err = f.catalog.ReceiptPage(context.Background(), "owner", snapshot, advice, text, cursor, allow)
				pages++
				if err != nil || next == nil {
					break
				}
				if result.Outcome == "delivered" {
					t.Fatal("acknowledged before duplicate scan completed")
				}
				cursor = *next
				if pages == 1 && kind == "replaced-file" {
					if e := os.Rename(file, file+".saved"); e != nil {
						t.Fatal(e)
					}
					if e := os.WriteFile(file, raw, 0600); e != nil {
						t.Fatal(e)
					}
				}
				if pages == 1 && kind == "changed-input-cursor" {
					text += " changed"
					body = adviceBody(advice.ID, text)
					sum = sha256.Sum256([]byte(body))
					advice.InputDigest = hex.EncodeToString(sum[:])
				}
			}
			if kind == "delivered" {
				if err != nil || result.Outcome != "delivered" || result.RecordKind != "attachment" || result.NativeUserID != fixtureUser || pages < 3 {
					t.Fatalf("missing paged native proof: %+v %v pages=%d", result, err, pages)
				}
			} else if result.Outcome == "delivered" {
				t.Fatalf("accepted %s as delivery", kind)
			}
		})
	}
}

func TestReceiptCursorRejectsPartialOrOversizedNativeRecords(t *testing.T) {
	f := peerTestFixture(t)
	snapshot := f.snapshot(t)
	advice, err := PrepareAdvice("bounded-receipt", "preserve original scope")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.root, "projects", "fixture", fixtureSession+".jsonl")
	for _, raw := range []string{`{"type":"user"`, strings.Repeat("x", receiptMaxLine+1) + "\n"} {
		if e := os.WriteFile(file, []byte(raw), 0600); e != nil {
			t.Fatal(e)
		}
		result, _, err := f.catalog.ReceiptPage(t.Context(), "owner", snapshot, advice, "preserve original scope", "", func() error { return nil })
		if err == nil || result.Outcome == "delivered" {
			t.Fatal("unbounded or partial native evidence accepted", result, err)
		}
	}
}
