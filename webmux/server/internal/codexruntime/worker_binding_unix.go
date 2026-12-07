//go:build unix

package codexruntime

import (
	"context"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// The owner transport admits only this exact read-only signing tool, never an
// arbitrary MCP tool or caller-authored metadata. It does not resume a thread,
// start a turn, change a goal, alter a policy or execute user work.
func validWorkerBindingParams(params any) bool {
	p, ok := params.(map[string]any)
	if !ok || len(p) != 4 || p["tool"] != workerbinding.Tool {
		return false
	}
	thread, t := p["threadId"].(string)
	server, s := p["server"].(string)
	args, a := p["arguments"].(map[string]any)
	if !t || !s || !a || !workerbinding.ValidThread(thread) || !workerbinding.ValidServerName(server) || len(args) != 1 {
		return false
	}
	nonce, n := args["nonce"].(string)
	return n && workerbinding.ValidNonce(nonce)
}

// WorkerBinding is transport only. The caller must first authorize the exact
// enrolled thread/project and authenticate this public key from the live wrapper.
// A signature is not task authority, selected-pane evidence or an execution permit.
func (c *Client) WorkerBinding(ctx context.Context, thread, server, public, invocation, nonce string, assert func() error) (workerbinding.Proof, error) {
	params := map[string]any{"threadId": thread, "server": server, "tool": workerbinding.Tool, "arguments": map[string]any{"nonce": nonce}}
	if !c.ownerTransport || assert == nil || !validWorkerBindingParams(params) || !workerbinding.ValidPublicKey(public) || !workerbinding.ValidNonce(invocation) {
		return workerbinding.Proof{}, ErrProtocol
	}
	var result struct {
		Proof   workerbinding.Proof `json:"structuredContent"`
		IsError bool                `json:"isError"`
	}
	if err := c.call(ctx, 18, "mcpServer/tool/call", params, &result, assert); err != nil {
		return workerbinding.Proof{}, err
	}
	if assert() != nil || c.current() != nil || result.IsError || !workerbinding.Verify(public, invocation, nonce, thread, result.Proof) {
		return workerbinding.Proof{}, ErrUnavailable
	}
	return result.Proof, nil
}
