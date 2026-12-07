package terminalbridge

import (
	"context"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type openInput struct {
	ID  string `json:"request_id" jsonschema:"Stable identifier (8-128 ASCII letters/digits/_.:-) for this one browser intent; reuse it exactly after an uncertain response."`
	URL string `json:"url" jsonschema:"The HTTP or HTTPS sign-in page to open in this coding conversation's own WebMux pane. Never supply credentials outside the intended sign-in URL."`
}

// NewServer exposes only a terminal browser request. No coordinator, model,
// task control, shell execution or native recovery key is available to it.
func NewServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "webmux-terminal", Version: contract}, &mcp.ServerOptions{Instructions: "Use webmux_open_browser for a sign-in page in this conversation's own WebMux pane. Preserve request_id and URL for exact retries. queued means the pane request was queued, not that authentication completed. uncertain must not cause another intent or browser attempt. An unavailable source or switched conversation requires the printed sign-in link; never infer another pane from CWD or focus."})
	world := true
	destructive := false
	mcp.AddTool(s, &mcp.Tool{Name: "webmux_open_browser", Description: "Queue a sign-in browser request for this verified native conversation's terminal pane. Works without an agent coordinator or reviewer provider. Does not change tasks, permissions or credentials. Requires a stable request_id and the intended HTTP(S) URL; a changed retry is refused.", Annotations: &mcp.ToolAnnotations{OpenWorldHint: &world, DestructiveHint: &destructive}}, func(ctx context.Context, req *mcp.CallToolRequest, input openInput) (*mcp.CallToolResult, Receipt, error) {
		thread, err := nativeThread(req.Params.GetMeta())
		if err != nil {
			return nil, Receipt{}, ErrUnavailable
		}
		receipt, err := Open(ctx, os.Getenv(FileEnv), Request{ID: input.ID, Thread: thread, URL: input.URL})
		return nil, receipt, err
	})
	return s
}
func Run(ctx context.Context) error {
	return NewServer().Run(ctx, &mcp.StdioTransport{MaxLineLength: 128 << 10})
}
