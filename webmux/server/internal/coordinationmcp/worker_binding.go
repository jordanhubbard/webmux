package coordinationmcp

import (
	"context"
	"os"
	"path/filepath"

	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bindingChallenge struct {
	Nonce string `json:"nonce"`
}

// This metadata is supplied by Codex's MCP transport, never tool arguments. Its
// contents become evidence only after independent native routing and signature
// verification; merely reading or signing it grants no coordinator authority.
func codexBindingThread(meta map[string]any, managed bool) (string, error) {
	thread, _ := meta["threadId"].(string)
	client, _ := meta["io.modelcontextprotocol/clientInfo"].(map[string]any)
	if client["name"] != "codex-mcp-client" || client["version"] != workerbinding.CodexVersion || !workerbinding.ValidThread(thread) {
		return "", workerbinding.ErrUnavailable
	}
	if value, ok := meta["sessionId"]; ok && value != thread {
		return "", workerbinding.ErrUnavailable
	}
	if raw, present := meta["x-codex-turn-metadata"]; present {
		turn, ok := raw.(map[string]any)
		if !ok || turn["thread_id"] != thread || turn["session_id"] != thread || turn["codex_version"] != workerbinding.CodexVersion {
			return "", workerbinding.ErrUnavailable
		}
		// Stock Codex omits thread_source on autonomous goal turns. The
		// managed request still has to match the verified worker and thread.
		source, hasSource := turn["thread_source"]
		turnID, _ := turn["turn_id"].(string)
		if source != "user" && !(managed && !hasSource && turn["turn_trigger"] == "goal" && workerbinding.ValidThread(turnID)) {
			return "", workerbinding.ErrUnavailable
		}
	}
	return thread, nil
}
func registerWorkerBinding(server *mcp.Server) {
	// Old adapters and terminal-only sessions have no credential and expose no
	// binding tool. A surviving adapter reloads the credential on every challenge.
	if !filepath.IsAbs(os.Getenv(workerbinding.FileEnv)) || !workerbinding.ValidNonce(os.Getenv(coordinationclient.WorkerInstanceEnv)) {
		return
	}
	closed := false
	mcp.AddTool(server, &mcp.Tool{Name: workerbinding.Tool, Description: "Read-only native registration challenge for the WebMux server. Sign a fresh opaque nonce using this invocation's transport-supplied conversation identity. This never identifies pane focus, changes a goal, offers work, grants execution, transfers ownership or confirms completion.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &closed}}, func(_ context.Context, req *mcp.CallToolRequest, input bindingChallenge) (*mcp.CallToolResult, workerbinding.Proof, error) {
		thread, err := codexBindingThread(req.Params.GetMeta(), false)
		if err != nil {
			return nil, workerbinding.Proof{}, err
		}
		proof, err := workerbinding.Sign(os.Getenv(workerbinding.FileEnv), os.Getenv(coordinationclient.WorkerInstanceEnv), input.Nonce, thread, workerbinding.CodexVersion)
		return nil, proof, err
	})
}

func workerCallContext(ctx context.Context, req *mcp.CallToolRequest) (context.Context, error) {
	thread, err := codexBindingThread(req.Params.GetMeta(), false)
	if err == nil {
		return coordinationclient.WithNativeCandidate(ctx, thread), nil
	}
	if os.Getenv(workerbinding.FileEnv) != "" {
		return ctx, workerbinding.ErrUnavailable
	}
	return ctx, nil
}

func managedCallContext(ctx context.Context, req *mcp.CallToolRequest) (context.Context, error) {
	if os.Getenv(workerbinding.ManagedCoordinationEnv) != "1" {
		return ctx, nil
	}
	thread, err := codexBindingThread(req.Params.GetMeta(), true)
	if err != nil {
		return ctx, err
	}
	return coordinationclient.WithNativeCandidate(ctx, thread), nil
}
