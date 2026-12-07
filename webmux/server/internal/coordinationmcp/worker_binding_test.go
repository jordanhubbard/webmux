package coordinationmcp

import (
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
	"testing"
)

func TestCodexBindingMetadataRejectsConflictingAndUnqualifiedIdentities(t *testing.T) {
	for _, reason := range []string{"valid", "version", "client", "session", "turn-thread", "subagent", "malformed-turn"} {
		t.Run(reason, func(t *testing.T) {
			thread := "01a24ecc-be05-74c1-b931-c1acf3f3de6e"
			client := map[string]any{"name": "codex-mcp-client", "version": workerbinding.CodexVersion}
			turn := map[string]any{"thread_id": thread, "session_id": thread, "codex_version": workerbinding.CodexVersion, "thread_source": "user"}
			meta := map[string]any{"threadId": thread, "sessionId": thread, "io.modelcontextprotocol/clientInfo": client, "x-codex-turn-metadata": turn}
			switch reason {
			case "version":
				client["version"] = "unknown"
			case "client":
				client["name"] = "unqualified"
			case "session":
				meta["sessionId"] = "other"
			case "turn-thread":
				turn["thread_id"] = "other"
			case "subagent":
				turn["thread_source"] = "subagent"
			case "malformed-turn":
				meta["x-codex-turn-metadata"] = "bad"
			}
			got, err := codexBindingThread(meta)
			if reason == "valid" {
				if err != nil || got != thread {
					t.Fatal(got, err)
				}
			} else if err == nil {
				t.Fatal("conflicting native metadata accepted")
			}
		})
	}
}
