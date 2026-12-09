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

// PiAdviceAction is an internal provider RPC, not terminal input or a public
// model-selected native path. The live coordinator revalidates its exact claim.
type PiAdviceAction struct {
	Nonce    string                        `json:"nonce"`
	Expected PiStatus                      `json:"expected"`
	Permit   coordination.PiDispatchPermit `json:"permit"`
	Text     string                        `json:"text"`
}
type PiActionResult struct {
	Session       string           `json:"session"`
	Instance      string           `json:"instance"`
	Nonce         string           `json:"nonce"`
	Receipt       *PiAdviceReceipt `json:"receipt,omitempty"`
	NotDispatched bool             `json:"not_dispatched,omitempty"`
	MAC           string           `json:"mac"`
}

func VerifyPiActionResult(r PiActionResult, key, session, instance, nonce string) bool {
	mac := r.MAC
	r.MAC = ""
	return sourceOpaque(key) && r.Session == session && r.Instance == instance && r.Nonce == nonce && sourceOpaque(nonce) && hmac.Equal([]byte(mac), []byte(workSourceMAC(key, r)))
}
func (s *cliWorkSource) piAction(ctx context.Context, action *PiAdviceAction) PiActionResult {
	out := PiActionResult{Session: s.session, Instance: s.info.Instance}
	if action == nil {
		out.NotDispatched = true
		return out
	}
	out.Nonce = action.Nonce
	b := action.Permit.Binding
	if s.piNative == nil || !sourceOpaque(action.Nonce) || !b.Valid() || b.Provider.Session != s.session || b.Invocation != s.info.Instance || action.Expected.Session != b.Session || action.Expected.Generation != b.Generation || action.Expected.Run != b.Run || action.Permit.InputDigest != PiAdviceDigest(action.Text) || !validPiAdvice(action.Permit.Command.Record, action.Text) {
		out.NotDispatched = true
		return out
	}
	permit := func() error {
		access, err := coordinationclient.Load()
		if err != nil || access.Subject != b.Provider {
			return ErrPiNotDispatched
		}
		raw, _ := json.Marshal(action.Permit)
		return coordinationclient.Request(ctx, access, "POST", "/pi/permit", bytes.NewReader(raw), io.Discard)
	}
	var receipt PiAdviceReceipt
	var err error
	switch action.Permit.Operation {
	case "steer":
		receipt, err = s.piNative.sendAdvice(s.piPID, action.Expected, action.Permit.Command.Record, action.Text, permit)
	case "receipt":
		receipt, err = s.piNative.adviceReceipt(s.piPID, action.Expected, action.Permit.Command.Record, action.Text, permit)
	default:
		err = ErrPiNotDispatched
	}
	if err == nil {
		out.Receipt = &receipt
	} else if err == ErrPiNotDispatched {
		out.NotDispatched = true
	}
	return out
}

func readPiSourceAction(parent context.Context, session, key string, info WorkSourceInfo, action PiAdviceAction) (PiActionResult, error) {
	var out PiActionResult
	target, err := url.Parse(info.Endpoint)
	if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || target.Port() == "" || target.Path != "/work-source" || target.RawPath != "" || target.RawQuery != "" || target.User != nil || target.Fragment != "" || !sourceOpaque(key) || !sourceOpaque(action.Nonce) || !sourceOpaque(info.Instance) || !nativeUUID.MatchString(session) {
		return out, ErrPiDeliveryUnknown
	}
	target.Path = "/pi-action-v1"
	q := workSourceChallenge{Session: session, Instance: info.Instance, Nonce: action.Nonce, Pi: &action}
	q.MAC = workSourceMAC(key, q)
	raw, _ := json.Marshal(q)
	ctx, stop := context.WithTimeout(parent, 12*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "POST", target.String(), bytes.NewReader(raw))
	if err != nil {
		return out, ErrPiDeliveryUnknown
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return out, ErrPiDeliveryUnknown
	}
	defer response.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(response.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if response.StatusCode != 200 || decoder.Decode(&out) != nil || !VerifyPiActionResult(out, key, session, info.Instance, action.Nonce) {
		return PiActionResult{}, ErrPiDeliveryUnknown
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return PiActionResult{}, ErrPiDeliveryUnknown
	}
	return out, nil
}
