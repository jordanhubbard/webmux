package coordinationmcp

import (
	"context"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"testing"
)

func TestCodexBindingMetadataRejectsConflictingAndUnqualifiedIdentities(t *testing.T) {
	for _, reason := range []string{"valid", "version", "client", "session", "turn-thread", "subagent", "malformed-turn", "managed-goal", "ordinary-goal", "managed-subagent", "managed-invalid-turn"} {
		t.Run(reason, func(t *testing.T) {
			thread := "01a24ecc-be05-74c1-b931-c1acf3f3de6e"
			client := map[string]any{"name": "codex-mcp-client", "version": workerbinding.CodexVersion}
			turn := map[string]any{"thread_id": thread, "session_id": thread, "codex_version": workerbinding.CodexVersion, "thread_source": "user"}
			meta := map[string]any{"threadId": thread, "sessionId": thread, "io.modelcontextprotocol/clientInfo": client, "x-codex-turn-metadata": turn}
			managed := reason == "managed-goal" || reason == "managed-subagent" || reason == "managed-invalid-turn"
			if managed || reason == "ordinary-goal" {
				delete(turn, "thread_source")
				turn["turn_trigger"] = "goal"
				turn["turn_id"] = "01a24ecc-bf07-74c1-b931-c1acf3f3de6e"
			}
			switch reason {
			case "version":
				client["version"] = "unknown"
			case "client":
				client["name"] = "unqualified"
			case "session":
				meta["sessionId"] = "other"
			case "turn-thread":
				turn["thread_id"] = "other"
			case "subagent", "managed-subagent":
				turn["thread_source"] = "subagent"
			case "managed-invalid-turn":
				delete(turn, "turn_id")
			case "malformed-turn":
				meta["x-codex-turn-metadata"] = "bad"
			}
			got, err := codexBindingThread(meta, managed)
			if reason == "valid" || reason == "managed-goal" {
				if err != nil || got != thread {
					t.Fatal(got, err)
				}
			} else if err == nil {
				t.Fatal("conflicting native metadata accepted")
			}
		})
	}
}

func TestNewWorkerAdapterCannotSilentlyUseLegacyIdentityOnMissingMetadata(t *testing.T) {
	t.Setenv(workerbinding.FileEnv, "/private/fixture/credential.json")
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	if _, err := workerCallContext(context.Background(), req); err == nil {
		t.Fatal("new adapter fell back to unrelated selected conversation")
	}
	req.Params.Meta = mcp.Meta{"threadId": "01a24ecc-be05-74c1-b931-c1acf3f3de6e", "io.modelcontextprotocol/clientInfo": map[string]any{"name": "codex-mcp-client", "version": workerbinding.CodexVersion}}
	if _, err := workerCallContext(context.Background(), req); err != nil {
		t.Fatal("qualified native hint refused", err)
	}
	t.Setenv(workerbinding.FileEnv, "")
	req.Params.Meta = nil
	if _, err := workerCallContext(context.Background(), req); err != nil {
		t.Fatal("legacy adapter compatibility lost", err)
	}
}
