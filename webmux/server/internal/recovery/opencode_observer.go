package recovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// OpenCodeStatus is an observation of one conversation in a private official
// server. It grants conversation advice only, never exact-turn, completion,
// goal, stop, or handoff authority. Generation belongs to the managed server.
type OpenCodeStatus struct {
	Session    string `json:"session"`
	Generation string `json:"generation"`
	Directory  string `json:"directory"`
	Phase      string `json:"phase"`
}

type OpenCodeAdviceReceipt struct {
	ID           string               `json:"id"`
	Generation   string               `json:"generation"`
	Entry        string               `json:"entry"`
	Outcome      string               `json:"outcome"`
	Digest       string               `json:"digest"`
	Step         *OpenCodeStepReceipt `json:"step,omitempty"`
	WatchingStep bool                 `json:"watching_step,omitempty"`
}

var ErrOpenCodeNotDispatched = errors.New("native OpenCode input was not dispatched")
var ErrOpenCodeDeliveryUnknown = errors.New("native OpenCode delivery is uncertain; read back without replay")
var errOpenCodeConversationOwner = errors.New("the OpenCode conversation already has a private owner or its ownership could not be verified")
var openCodeListening = regexp.MustCompile(`(?m)^server listening on (http://127\.0\.0\.1:([0-9]+))\r?\n`)

type openCodeStartup struct {
	mu    sync.Mutex
	text  string
	url   chan string
	found bool
}

func (w *openCodeStartup) Write(raw []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.found {
		return len(raw), nil
	}
	if len(w.text)+len(raw) > 64<<10 {
		return 0, errors.New("OpenCode startup metadata exceeded its bound")
	}
	w.text += string(raw)
	if match := openCodeListening.FindStringSubmatch(w.text); len(match) != 0 {
		port, err := strconv.Atoi(match[2])
		if err == nil && port > 0 && port <= 65535 {
			w.found = true
			w.text = ""
			w.url <- match[1]
		}
	}
	return len(raw), nil
}

type openCodeObserver struct {
	generation   string
	password     string
	base         string
	session      string
	directory    string
	env          []string
	owner        *os.File
	startupGrant *os.File
	done         <-chan struct{}
	once         sync.Once
	client       *http.Client
	advice       *openCodeAdviceWatches
}

func (s OpenCodeStatus) valid() bool {
	return ValidNativeID("opencode", s.Session) && sourceOpaque(s.Generation) &&
		(s.Phase == "active" || s.Phase == "idle") && validWorkSourceDirectory(s.Directory)
}

func validWorkSourceDirectory(path string) bool {
	return filepath.IsAbs(path) && len(path) <= 4096 && utf8.ValidString(path) && !strings.ContainsFunc(path, unicode.IsControl)
}

func OpenCodeAdviceDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
func openCodeMessageID(id string) string { return "msg_webmux_" + OpenCodeAdviceDigest(id) }
func VerifyOpenCodeAdviceReceipt(r OpenCodeAdviceReceipt, expected OpenCodeStatus, id, text string) bool {
	return expected.valid() && validPiAdvice(id, text) && r.ID == id && r.Generation == expected.Generation && r.Entry == openCodeMessageID(id) &&
		r.Digest == OpenCodeAdviceDigest(text) && (r.Outcome == "queued" || r.Outcome == "journaled") &&
		(r.Step == nil || r.Outcome == "journaled" && !r.WatchingStep && r.Step.valid()) && (!r.WatchingStep || r.Outcome == "journaled")
}

// openCodeSteeringVersion identifies versions qualified for the native inbox
// and its receipts. Store-based recovery has its own version check.
func openCodeSteeringVersion(version string) bool {
	return version == openCodeV2Version || version == "opencode v2.5.1"
}

// Only the qualified root TUI path is adapted. External servers, last-session
// selection, subcommands, positional projects and unknown settings pass through
// untouched. A private server preserves the original on-disk configuration and
// provider keys, loading user plugins once in the actual execution server.
// Startup --prompt is not adapted: native TUI model selection can race it.
func openCodeObserverEligible(version string, args []string) bool {
	if !openCodeSteeringVersion(version) {
		return false
	}
	for i := 0; i < len(args); i++ {
		key, value, assigned := strings.Cut(args[i], "=")
		switch key {
		case "--auto", "--standalone", "--print-logs":
			if assigned {
				return false
			}
		case "--session", "-s", "--log-level":
			if !assigned {
				i++
				if i >= len(args) {
					return false
				}
				value = args[i]
			}
			if value == "" || strings.HasPrefix(value, "-") || (key == "--session" || key == "-s") && !ValidNativeID("opencode", value) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func openCodePrivateEnvironment(environment []string, password string) []string {
	out := []string{}
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if key != "OPENCODE_PASSWORD" && key != "OPENCODE_SERVER_PASSWORD" && key != "OPENCODE_SERVER_USERNAME" {
			out = append(out, entry)
		}
	}
	return append(out, "OPENCODE_PASSWORD="+password, "OPENCODE_SERVER_PASSWORD="+password)
}

type openCodeSnapshotAdmission struct {
	gate                *os.File
	receiveReady        func() error
	connectExited       <-chan struct{}
	prepare             func() error
	beforeGrant         func() error
	grantStartupEffects func() error
	close               func()
	exited              <-chan struct{}
}

type openCodeBackendLaunch struct {
	snapshots  *openCodeSnapshotLaunch
	executable *os.File
}

func newOpenCodeObserver(binary, version, cwd string, args, environment []string, waitForOwner bool, backendLaunch *openCodeBackendLaunch) (*openCodeObserver, []string, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" || !openCodeObserverEligible(version, args) {
		return nil, args, nil
	}
	generation, err := NewInstance()
	if err != nil {
		return nil, args, err
	}
	left, err := NewInstance()
	if err != nil {
		return nil, args, err
	}
	right, err := NewInstance()
	if err != nil {
		return nil, args, err
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	o := &openCodeObserver{generation: generation, password: left + right, directory: cwd, advice: &openCodeAdviceWatches{}, client: &http.Client{Transport: transport, Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	o.env = openCodePrivateEnvironment(environment, o.password)
	output := &openCodeStartup{url: make(chan string, 1)}
	id := SelectedNativeID("opencode", args)
	claimBeforeStart := id != ""
	var ready *os.File
	o.owner, ready, o.done, err = launchOpenCodeBackend(binary, cwd, o.env, output, backendLaunch, claimBeforeStart)
	if err != nil {
		return nil, args, err
	}
	defer func() {
		if o.startupGrant == nil {
			ready.Close()
		}
	}()
	if claimBeforeStart {
		if err := assignOpenCodeConversation(o.owner, ready, id, waitForOwner); err != nil {
			o.close()
			return nil, args, err
		}
	}
	fail := func() (*openCodeObserver, []string, error) {
		o.close()
		return nil, args, errors.New("private native OpenCode server could not prepare the selected conversation")
	}
	select {
	case o.base = <-output.url:
	case <-o.done:
		return fail()
	case <-time.After(10 * time.Second):
		return fail()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var native openCodeSessionState
	if id == "" {
		if _, err = o.request(ctx, "POST", "/api/session", map[string]any{}, &native); err != nil {
			return fail()
		}
		id = native.ID
	} else if _, err = o.request(ctx, "GET", "/api/session/"+url.PathEscape(id), nil, &native); err != nil {
		return fail()
	}
	if !ValidNativeID("opencode", id) || native.ID != id || !sameDirectory(native.Location.Directory, cwd) {
		return fail()
	}
	if !claimBeforeStart {
		if err := assignOpenCodeConversation(o.owner, ready, id, waitForOwner); err != nil {
			o.close()
			return nil, args, err
		}
	}
	o.session = id
	if backendLaunch != nil && backendLaunch.snapshots != nil &&
		(backendLaunch.snapshots.Git.ConfigWriteKey != "" || backendLaunch.snapshots.GateStartupConnect) {
		o.startupGrant = ready
	}
	launch := []string{"--server", o.base}
	if !claimBeforeStart {
		launch = append(launch, "--session", id)
	}
	for _, arg := range args {
		if arg != "--standalone" {
			launch = append(launch, arg)
		}
	}
	return o, launch, nil
}

const openCodeWaitForOwnerPrefix = "wait "
const openCodeConfigWriteGrant byte = 2

func (o *openCodeObserver) grantStartupEffects(ctx context.Context) error {
	if o.startupGrant == nil {
		return nil
	}
	deadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil {
		return errOpenCodeConversationOwner
	}
	if err := o.startupGrant.SetReadDeadline(deadline); err != nil {
		return err
	}
	if err := o.owner.SetWriteDeadline(deadline); err != nil {
		return err
	}
	if _, err := o.owner.Write([]byte{openCodeConfigWriteGrant}); err != nil {
		return err
	}
	var response [1]byte
	if _, err := io.ReadFull(o.startupGrant, response[:]); err != nil || response[0] != openCodeConfigWriteGrant {
		return errOpenCodeConversationOwner
	}
	return nil
}

func assignOpenCodeConversation(owner, ready *os.File, id string, waitForOwner bool) error {
	if err := ready.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return errOpenCodeConversationOwner
	}
	if waitForOwner {
		id = openCodeWaitForOwnerPrefix + id
	}
	if _, err := io.WriteString(owner, id+"\n"); err != nil {
		return errOpenCodeConversationOwner
	}
	var owned [1]byte
	if _, err := io.ReadFull(ready, owned[:]); err != nil || owned[0] != 1 {
		return errOpenCodeConversationOwner
	}
	return nil
}

func (o *openCodeObserver) close() {
	if o == nil {
		return
	}
	o.once.Do(func() {
		if o.advice != nil {
			o.advice.close()
		}
		_ = o.owner.Close()
		if o.startupGrant != nil {
			o.startupGrant.Close()
		}
		select {
		case <-o.done:
		case <-time.After(4 * time.Second):
		}
		o.client.CloseIdleConnections()
	})
}

type openCodeSessionState struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectID"`
	Location  struct {
		Directory string `json:"directory"`
	} `json:"location"`
}

func (o *openCodeObserver) openRequest(parent context.Context, method, path string, input any) (*http.Response, error) {
	select {
	case <-o.done:
		return nil, ErrOpenCodeNotDispatched
	default:
	}
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(parent, method, o.base+path, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("opencode", o.password)
	req.Header.Set("Content-Type", "application/json")
	if o.directory != "" {
		// Location-scoped routes otherwise infer the project from the server's
		// working directory, which can differ from the selected conversation.
		req.Header.Set("X-OpenCode-Directory", url.PathEscape(o.directory))
	}
	response, err := o.client.Do(req)
	if err != nil {
		return nil, ErrOpenCodeDeliveryUnknown
	}
	return response, nil
}

func (o *openCodeObserver) request(parent context.Context, method, path string, input, output any) (int, error) {
	return o.requestJSON(parent, method, path, input, output, true)
}

func (o *openCodeObserver) requestJSON(parent context.Context, method, path string, input, output any, enveloped bool) (int, error) {
	response, err := o.openRequest(parent, method, path, input)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if output == nil && response.StatusCode == http.StatusNoContent {
		return response.StatusCode, nil
	}
	if response.StatusCode != 200 {
		return response.StatusCode, ErrOpenCodeNotDispatched
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, (128<<10)+1))
	if err != nil || len(raw) > 128<<10 {
		return 200, ErrOpenCodeDeliveryUnknown
	}
	if enveloped {
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&envelope) != nil || len(envelope.Data) == 0 || bytes.Equal(envelope.Data, []byte("null")) {
			return 200, ErrOpenCodeDeliveryUnknown
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			return 200, ErrOpenCodeDeliveryUnknown
		}
		raw = envelope.Data
	}
	if json.Unmarshal(raw, output) != nil {
		return 200, ErrOpenCodeDeliveryUnknown
	}
	select {
	case <-o.done:
		return 0, ErrOpenCodeDeliveryUnknown
	default:
	}
	return 200, nil
}

func (o *openCodeObserver) read(ctx context.Context) (OpenCodeStatus, error) {
	return o.readStatus(ctx, false)
}

func (o *openCodeObserver) readStatus(ctx context.Context, verifyProject bool) (OpenCodeStatus, error) {
	var native openCodeSessionState
	if _, err := o.request(ctx, "GET", "/api/session/"+url.PathEscape(o.session), nil, &native); err != nil {
		return OpenCodeStatus{}, err
	}
	if native.ID != o.session || !sameDirectory(native.Location.Directory, o.directory) {
		return OpenCodeStatus{}, ErrOpenCodeNotDispatched
	}
	if verifyProject {
		// The session lookup can return the original ID and directory even
		// when Git discovery supplies a different project for scoped routes.
		var live struct {
			Directory string `json:"directory"`
			Project   struct {
				ID string `json:"id"`
			} `json:"project"`
		}
		if _, err := o.requestJSON(ctx, http.MethodGet, "/api/location", nil, &live, false); err != nil {
			return OpenCodeStatus{}, err
		}
		if native.ProjectID == "" || native.ProjectID != live.Project.ID || !sameDirectory(live.Directory, o.directory) {
			return OpenCodeStatus{}, errOpenCodeRecoveryProjectChanged
		}
	}
	var active map[string]struct {
		Type string `json:"type"`
	}
	if _, err := o.request(ctx, "GET", "/api/session/active", nil, &active); err != nil {
		return OpenCodeStatus{}, err
	}
	phase := "idle"
	if v, ok := active[o.session]; ok {
		if v.Type != "running" {
			return OpenCodeStatus{}, ErrOpenCodeNotDispatched
		}
		phase = "active"
	}
	return OpenCodeStatus{Session: o.session, Generation: o.generation, Directory: o.directory, Phase: phase}, nil
}

type openCodeInboxItem struct {
	ID       string `json:"id"`
	Session  string `json:"sessionID"`
	Type     string `json:"type"`
	Delivery string `json:"delivery"`
	Payload  struct {
		Text string `json:"text"`
	} `json:"payload"`
}

func (o *openCodeObserver) adviceReceipt(ctx context.Context, expected OpenCodeStatus, id, text string, permit func() error) (OpenCodeAdviceReceipt, error) {
	if permit == nil || permit() != nil || !expected.valid() || !validPiAdvice(id, text) || expected.Generation != o.generation || expected.Session != o.session || !sameDirectory(expected.Directory, o.directory) {
		return OpenCodeAdviceReceipt{}, ErrOpenCodeDeliveryUnknown
	}
	entry := openCodeMessageID(id)
	var message struct{ ID, Type, Text string }
	status, err := o.request(ctx, "GET", "/api/session/"+url.PathEscape(o.session)+"/message/"+entry, nil, &message)
	receipt := OpenCodeAdviceReceipt{ID: id, Generation: o.generation, Entry: entry, Digest: OpenCodeAdviceDigest(text)}
	if err == nil && message.ID == entry && message.Type == "synthetic" && message.Text == text {
		receipt.Outcome = "journaled"
		if o.advice != nil {
			step, watching := o.advice.receipt(entry)
			if step != nil && o.confirmAdviceStep(ctx, *step) {
				receipt.Step = step
			} else {
				receipt.WatchingStep = watching
			}
		}
		return receipt, nil
	}
	if status != 404 {
		return OpenCodeAdviceReceipt{}, ErrOpenCodeDeliveryUnknown
	}
	var items []openCodeInboxItem
	if _, err := o.request(ctx, "GET", "/api/session/"+url.PathEscape(o.session)+"/inbox", nil, &items); err != nil {
		return OpenCodeAdviceReceipt{}, ErrOpenCodeDeliveryUnknown
	}
	for _, item := range items {
		if item.ID == entry && item.Session == o.session && item.Type == "synthetic" && item.Delivery == "steer" && item.Payload.Text == text {
			receipt.Outcome = "queued"
			return receipt, nil
		}
	}
	return OpenCodeAdviceReceipt{}, ErrOpenCodeDeliveryUnknown
}

func (o *openCodeObserver) sendAdvice(ctx context.Context, expected OpenCodeStatus, id, text string, permit func() error) (OpenCodeAdviceReceipt, error) {
	if permit == nil || permit() != nil || !expected.valid() || expected.Phase != "active" || !validPiAdvice(id, text) {
		return OpenCodeAdviceReceipt{}, ErrOpenCodeNotDispatched
	}
	entry := openCodeMessageID(id)
	stop := func() {}
	if o.advice != nil {
		stop = o.advice.begin(ctx, o, entry)
	}
	current, err := o.read(ctx)
	if err != nil || current != expected || permit() != nil {
		stop()
		return OpenCodeAdviceReceipt{}, ErrOpenCodeNotDispatched
	}
	var item openCodeInboxItem
	// Never start an idle conversation in the observation/write race. This is
	// conversation-scoped advice; no exact-turn execution claim is made.
	_, err = o.request(ctx, "POST", "/api/session/"+url.PathEscape(o.session)+"/synthetic", map[string]any{"id": entry, "text": text, "description": "WebMux independent evaluator", "delivery": "steer", "resume": false}, &item)
	if err != nil {
		return OpenCodeAdviceReceipt{}, ErrOpenCodeDeliveryUnknown
	}
	if item.ID != entry || item.Session != expected.Session || item.Type != "synthetic" || item.Delivery != "steer" || item.Payload.Text != text {
		return OpenCodeAdviceReceipt{}, ErrOpenCodeDeliveryUnknown
	}
	return OpenCodeAdviceReceipt{ID: id, Generation: expected.Generation, Entry: item.ID, Outcome: "queued", Digest: OpenCodeAdviceDigest(text)}, nil
}
