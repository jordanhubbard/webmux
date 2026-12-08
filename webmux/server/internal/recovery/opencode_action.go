package recovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

// OpenCodeAdviceAction is an internal provider RPC, not terminal input or a public
// model-selected native path. The live coordinator revalidates its exact claim.
type OpenCodeAdviceAction struct {
	Nonce    string                              `json:"nonce"`
	Expected OpenCodeStatus                      `json:"expected"`
	Permit   coordination.OpenCodeDispatchPermit `json:"permit"`
	Text     string                              `json:"text"`
}
type OpenCodeActionResult struct {
	Session       string                 `json:"session"`
	Instance      string                 `json:"instance"`
	Nonce         string                 `json:"nonce"`
	Receipt       *OpenCodeAdviceReceipt `json:"receipt,omitempty"`
	NotDispatched bool                   `json:"not_dispatched,omitempty"`
	MAC           string                 `json:"mac"`
}

func VerifyOpenCodeActionResult(r OpenCodeActionResult, key, session, instance, nonce string) bool {
	mac := r.MAC
	r.MAC = ""
	return sourceOpaque(key) && r.Session == session && r.Instance == instance && r.Nonce == nonce && sourceOpaque(nonce) && hmac.Equal([]byte(mac), []byte(workSourceMAC(key, r)))
}
func (s *cliWorkSource) openCodeAction(ctx context.Context, action *OpenCodeAdviceAction) OpenCodeActionResult {
	out := OpenCodeActionResult{Session: s.session, Instance: s.info.Instance}
	if action == nil {
		out.NotDispatched = true
		return out
	}
	out.Nonce = action.Nonce
	b := action.Permit.Binding
	if s.openCodeNative == nil || !sourceOpaque(action.Nonce) || !b.Valid() || b.Provider.Session != s.session || b.Invocation != s.info.Instance || action.Expected.Session != b.Session || action.Expected.Generation != b.Generation || action.Permit.InputDigest != OpenCodeAdviceDigest(action.Text) || !validPiAdvice(action.Permit.Command.Record, action.Text) {
		out.NotDispatched = true
		return out
	}
	permit := func() error {
		access, err := coordinationclient.Load()
		if err != nil || access.Subject != b.Provider {
			return ErrOpenCodeNotDispatched
		}
		raw, _ := json.Marshal(action.Permit)
		return coordinationclient.Request(ctx, access, "POST", "/opencode/permit", bytes.NewReader(raw), io.Discard)
	}
	var receipt OpenCodeAdviceReceipt
	var err error
	switch action.Permit.Operation {
	case "steer":
		receipt, err = s.openCodeNative.sendAdvice(ctx, action.Expected, action.Permit.Command.Record, action.Text, permit)
	case "receipt":
		receipt, err = s.openCodeNative.adviceReceipt(ctx, action.Expected, action.Permit.Command.Record, action.Text, permit)
	default:
		err = ErrOpenCodeNotDispatched
	}
	if err == nil {
		out.Receipt = &receipt
	} else if err == ErrOpenCodeNotDispatched {
		out.NotDispatched = true
	}
	return out
}

func readOpenCodeSourceAction(parent context.Context, session, key string, info WorkSourceInfo, action OpenCodeAdviceAction) (OpenCodeActionResult, error) {
	var out OpenCodeActionResult
	target, err := url.Parse(info.Endpoint)
	if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || target.Port() == "" || target.Path != "/work-source" || target.RawPath != "" || target.RawQuery != "" || target.User != nil || target.Fragment != "" || !sourceOpaque(key) || !sourceOpaque(action.Nonce) || !sourceOpaque(info.Instance) || !nativeUUID.MatchString(session) {
		return out, ErrOpenCodeDeliveryUnknown
	}
	target.Path = "/opencode-action-v1"
	q := workSourceChallenge{Session: session, Instance: info.Instance, Nonce: action.Nonce, OpenCode: &action}
	q.MAC = workSourceMAC(key, q)
	raw, _ := json.Marshal(q)
	ctx, stop := context.WithTimeout(parent, 12*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "POST", target.String(), bytes.NewReader(raw))
	if err != nil {
		return out, ErrOpenCodeDeliveryUnknown
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return out, ErrOpenCodeDeliveryUnknown
	}
	defer response.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(response.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if response.StatusCode != 200 || decoder.Decode(&out) != nil || !VerifyOpenCodeActionResult(out, key, session, info.Instance, action.Nonce) {
		return OpenCodeActionResult{}, ErrOpenCodeDeliveryUnknown
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return OpenCodeActionResult{}, ErrOpenCodeDeliveryUnknown
	}
	return out, nil
}

// Stale on-disk grants must not provision an advisory server in Terminal mode.
// This read-only callback authenticates against the live service before launch,
// without re-entering provider RPC or granting any execution authority.
func openCodeCoordinatorReady() bool {
	access, err := coordinationclient.Load()
	if err != nil {
		return false
	}
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	for ctx.Err() == nil {
		var body bytes.Buffer
		if coordinationclient.Request(ctx, access, "GET", "/runtime/ready", nil, &body) != nil {
			return false
		}
		var reply struct {
			Ready bool `json:"ready"`
		}
		if json.Unmarshal(body.Bytes(), &reply) != nil {
			return false
		}
		if reply.Ready {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	return false
}
