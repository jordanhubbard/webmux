// Package coordinationclient exposes the scoped coordination interface to
// ordinary sessions. It never reads administrator or federation credentials.
package coordinationclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

const WorkerInstanceEnv = workerbinding.InvocationEnv
const WorkerInstanceHeader = "X-Webmux-Worker-Instance"

const LeaseProtocolHeader = "X-Webmux-Coordination-Lease"

type Access struct {
	Socket       string           `json:"socket,omitempty"`
	Contract     string           `json:"contract"`
	Endpoint     string           `json:"endpoint"`
	Capability   string           `json:"capability"`
	Subject      coordination.Ref `json:"subject"`
	Instructions []string         `json:"instructions"`
}

func Locator(session, key string) (string, error) {
	if len(session) > 128 || session == "" || strings.ContainsAny(session, "/\\.:\x00\r\n") || len(key) < 32 {
		return "", errors.New("session coordination locator is unavailable")
	}
	root, err := CacheRoot()
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte("webmux-coordination-locator/v1"))
	return filepath.Join(root, "webmux", "coordination", session, hex.EncodeToString(mac.Sum(nil))+".json"), nil
}

// CacheRoot is shared with the trusted local launcher so a durable provider
// resolves its locator in the same configured directory as its server.
func CacheRoot() (string, error) {
	root := os.Getenv("WEBMUX_COORDINATION_CACHE_HOME")
	if root == "" {
		var err error
		root, err = os.UserCacheDir()
		if err != nil {
			return "", err
		}
	}
	if !filepath.IsAbs(root) {
		return "", errors.New("invalid coordination cache root")
	}
	return root, nil
}
func WriteAccess(name string, access Access) error {
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(access, "", "  ")
	if err != nil {
		return err
	}
	// Avoid replacing an unchanged file on every membership maintenance tick.
	if old, err := os.ReadFile(name); err == nil && string(old) == string(data) {
		return nil
	}
	file, err := os.CreateTemp(filepath.Dir(name), ".coordination-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), name)
}
func AccessPath() (string, error) {
	name := os.Getenv("WEBMUX_COORDINATION_FILE")
	if name != "" {
		if !filepath.IsAbs(name) {
			return "", errors.New("coordination access file must use an absolute location")
		}
		return name, nil
	}
	return Locator(os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY"))
}
func Load() (Access, error) {
	name, err := AccessPath()
	if err != nil {
		return Access{}, err
	}
	info, err := os.Stat(name)
	if err != nil {
		return Access{}, errors.New("coordination interface has not been provisioned for this execution host/session")
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<10 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return Access{}, errors.New("coordination access file is not private")
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return Access{}, err
	}
	var access Access
	if json.Unmarshal(data, &access) != nil || access.Contract != coordination.Contract || access.Capability == "" {
		return Access{}, errors.New("invalid coordination access file")
	}
	expected := os.Getenv("WEBMUX_COORDINATION_EXPECTED_SESSION")
	if expected == "" {
		expected = os.Getenv("WEBMUX_RECOVERY_SESSION")
	}
	if expected != "" && access.Subject.Session != expected {
		return Access{}, errors.New("coordination interface belongs to another session")
	}
	if err := validateAccess(access); err != nil {
		return Access{}, err
	}
	return access, nil
}
func Request(ctx context.Context, access Access, method, path string, body io.Reader, out io.Writer) error {
	if err := validateAccess(access); err != nil {
		return err
	}
	route, err := url.Parse(path)
	if err != nil || route.IsAbs() || route.Host != "" || route.Fragment != "" || route.RawPath != "" || (route.Path != "/project" && route.Path != "/view" && route.Path != "/act" && route.Path != "/work" && route.Path != "/report" && route.Path != "/availability" && route.Path != "/assignments/report" && route.Path != "/work/request" && route.Path != "/work/result" && route.Path != "/work/decision" && route.Path != "/pi/permit" && route.Path != "/opencode/permit" && route.Path != "/runtime/ready") {
		return errors.New("unknown coordination operation")
	}
	query, err := url.ParseQuery(route.RawQuery)
	if err != nil {
		return errors.New("invalid coordination cursor")
	}
	for key, values := range query {
		if len(values) != 1 || !(((route.Path == "/view" || route.Path == "/work") && key == "after") || (route.Path == "/project" && key == "offset")) {
			return errors.New("unknown coordination query")
		}
		value, err := strconv.ParseUint(values[0], 10, 64)
		if err != nil || (route.Path == "/project" && value > 200) {
			return errors.New("invalid coordination cursor")
		}
	}
	if ((route.Path == "/project" || route.Path == "/view" || route.Path == "/work" || route.Path == "/runtime/ready") && method != "GET") || ((route.Path == "/act" || route.Path == "/report" || route.Path == "/availability" || route.Path == "/assignments/report" || route.Path == "/work/request" || route.Path == "/work/result" || route.Path == "/work/decision" || route.Path == "/pi/permit" || route.Path == "/opencode/permit") && method != "POST") {
		return errors.New("invalid coordination method")
	}
	timeout := 5 * time.Second
	if route.Path == "/project" {
		timeout = 30 * time.Second // Bounded project collection plus local Git metadata.
	}
	if route.Path == "/availability" || route.Path == "/assignments/report" || route.Path == "/work/request" || route.Path == "/work/result" || route.Path == "/work/decision" {
		timeout = 8 * time.Second
	}
	if route.Path == "/act" || route.Path == "/report" {
		if body == nil {
			return errors.New("coordination operation requires a JSON body")
		}
		data, err := io.ReadAll(io.LimitReader(body, (16<<10)+1))
		if err != nil || len(data) > 16<<10 {
			return errors.New("coordination operation exceeds 16 KiB")
		}
		var operation struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal(data, &operation)
		if coordination.IsReservationAction(operation.Action) {
			timeout = 12 * time.Second
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(access.Endpoint, "/")+path, body)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+access.Capability)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(LeaseProtocolHeader, "1")
	hint := nativeCandidate(ctx)
	// Native command environments may supply the same untrusted lookup hint as
	// MCP metadata. Only the server's signed challenge can establish identity.
	if hint == "" && os.Getenv(workerbinding.FileEnv) != "" && workerbinding.ValidThread(os.Getenv("CODEX_THREAD_ID")) {
		hint = os.Getenv("CODEX_THREAD_ID")
	}
	if hint != "" {
		request.Header.Set(NativeCandidateHeader, hint)
	}
	progress := newRequestProgress()
	if instance := os.Getenv(WorkerInstanceEnv); len(instance) == 32 {
		if _, err := hex.DecodeString(instance); err == nil {
			request.Header.Set(WorkerInstanceHeader, instance)
		}
	}
	request.Header.Set(RequestTraceHeader, progress.traceID)
	request = request.WithContext(httptrace.WithClientTrace(request.Context(), progress.trace()))
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if access.Socket != "" {
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", access.Socket)
		}
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return progress.failure(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
	if err != nil || len(data) > 8<<20 {
		return errors.New("invalid coordination response")
	}
	if response.StatusCode == http.StatusConflict {
		var refusal struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(data, &refusal) == nil && refusal.Code == "external_authority" {
			return errors.New("this project uses MAC execution authority; read webmux_mac_project_view instead of requesting standalone admission")
		}
	}
	if response.StatusCode != 200 {
		return errors.New("coordination request was refused; check session activity, global policy and project availability")
	}
	_, err = out.Write(data)
	return err
}
func Run(args []string, in io.Reader, out io.Writer) error {
	access, err := Load()
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "view" || args[0] == "status" {
		path := "/view"
		if len(args) > 0 && args[0] == "status" {
			path = "/work"
		}
		if len(args) > 1 {
			if len(args) != 3 || args[1] != "--after" {
				return errors.New("usage: coordinate [status|view] [--after cursor]")
			}
			cursor, err := strconv.ParseUint(args[2], 10, 64)
			if err != nil {
				return err
			}
			path += "?after=" + strconv.FormatUint(cursor, 10)
		}
		return Request(context.Background(), access, "GET", path, nil, out)
	}
	if args[0] == "guide" {
		data, _ := json.MarshalIndent(struct {
			Contract     string           `json:"contract"`
			Subject      coordination.Ref `json:"subject"`
			Instructions []string         `json:"instructions"`
		}{access.Contract, access.Subject, access.Instructions}, "", "  ")
		_, err = out.Write(append(data, '\n'))
		return err
	}
	if args[0] == "wait" {
		return waitReservation(args[1:], access, out)
	}
	if args[0] == "availability" || args[0] == "assignment-report" || args[0] == "work-request" || args[0] == "work-result" || args[0] == "work-decision" {
		if len(args) != 1 {
			return errors.New("usage: coordinate [availability|assignment-report|work-request|work-result|work-decision]; read JSON from stdin")
		}
		body, e := io.ReadAll(io.LimitReader(in, (16<<10)+1))
		if e != nil || len(body) > 16<<10 {
			return errors.New("work assignment request exceeds 16 KiB")
		}
		path := "/availability"
		if args[0] == "assignment-report" {
			path = "/assignments/report"
		}
		if args[0] == "work-request" {
			path = "/work/request"
		}
		if args[0] == "work-result" {
			path = "/work/result"
		}
		if args[0] == "work-decision" {
			path = "/work/decision"
		}
		var response bytes.Buffer
		if e = Request(context.Background(), access, "POST", path, bytes.NewReader(body), &response); e != nil {
			return e
		}
		if args[0] == "assignment-report" {
			var original coordination.WorkReport
			var result coordination.WorkReportResult
			if json.Unmarshal(body, &original) != nil || json.Unmarshal(response.Bytes(), &result) != nil {
				return errors.New("invalid work assignment receipt")
			}
			if e = AssignmentReceiptError(access.Subject, original, result); e != nil {
				return e
			}
		} else if args[0] == "work-request" {
			var original coordination.WorkRequest
			var receipt coordination.WorkRequestReceipt
			if json.Unmarshal(body, &original) != nil || json.Unmarshal(response.Bytes(), &receipt) != nil || WorkRequestReceiptError(original, receipt) != nil {
				return errors.New("invalid work request receipt")
			}
		} else if args[0] == "work-result" || args[0] == "work-decision" {
			var query coordination.WorkResultQuery
			var decision coordination.WorkResultDecision
			var result coordination.WorkSourceResult
			if json.Unmarshal(response.Bytes(), &result) != nil {
				return errors.New("invalid source result receipt")
			}
			if args[0] == "work-result" {
				if json.Unmarshal(body, &query) != nil || SourceResultError(query.Key, result) != nil {
					return errors.New("invalid source result response")
				}
			} else if json.Unmarshal(body, &decision) != nil || SourceDecisionError(decision, result) != nil {
				return errors.New("invalid source decision receipt")
			}
		} else {
			var offer coordination.WorkOffer
			if json.Unmarshal(response.Bytes(), &offer) != nil || offer.Worker != access.Subject || offer.Revision == 0 {
				return errors.New("invalid worker availability receipt")
			}
		}
		_, e = out.Write(response.Bytes())
		return e
	}
	if args[0] == "act" || args[0] == "report" {
		body, err := io.ReadAll(io.LimitReader(in, (16<<10)+1))
		if err != nil || len(body) > 16<<10 {
			return errors.New("coordination operation exceeds 16 KiB")
		}
		var response bytes.Buffer
		path := "/act"
		if args[0] == "report" {
			path = "/report"
		}
		if err := Request(context.Background(), access, "POST", path, strings.NewReader(string(body)), &response); err != nil {
			return err
		}
		if _, err := out.Write(response.Bytes()); err != nil {
			return err
		}
		var result coordination.Result
		if json.Unmarshal(response.Bytes(), &result) != nil {
			return errors.New("invalid coordination operation result")
		}
		return AdmissionError(result)
	}
	return errors.New("usage: webmux coordinate [status|report|availability|assignment-report|work-request|work-result|work-decision|guide|view|act|wait|mcp]; report and act read a JSON request with a stable request_id from stdin")
}

// AdmissionError preserves denial, expiry and advisory-conflict semantics for all clients.
func AdmissionError(result coordination.Result) error {
	switch result.Status {
	case "updated", "claimed", "released", "admitted", "recorded", "reserved", "renewed":
	default:
		return errors.New("coordination operation was not admitted: " + result.Status)
	}
	if (result.Status == "reserved" || result.Status == "renewed") && (result.Lease == nil || !result.Lease.Current || result.Expires == nil || result.Expires.IsZero()) {
		return errors.New("a verified current lease and expiry are required before work; historical or older-controller success is insufficient")
	}
	if result.Lease != nil && !result.Lease.Current {
		return errors.New("reservation is not a current verified lease; do not run work under its original receipt")
	}
	if result.Expires != nil && !time.Now().Before(*result.Expires) {
		return errors.New("original coordination admission has expired; it did not acquire a new lease")
	}
	if len(result.Conflicts) != 0 {
		return errors.New("claim recorded with overlapping ownership; negotiate before editing")
	}
	for _, peer := range result.PeerClaims {
		if peer.State != "current" {
			return errors.New("claim recorded with incomplete remote ownership context; recheck peers before editing")
		}
	}
	return nil
}

func validateAccess(access Access) error {
	if access.Socket != "" {
		return validateSocketAccess(access)
	}
	endpoint, err := url.Parse(access.Endpoint)
	if err != nil || endpoint.Scheme != "http" || (endpoint.Hostname() != "127.0.0.1" && endpoint.Hostname() != "::1") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") {
		return errors.New("coordination capability requires the local agent endpoint")
	}
	if port, err := strconv.Atoi(endpoint.Port()); err != nil || port < 1 || port > 65535 {
		return errors.New("invalid coordination endpoint port")
	}
	return nil
}

// A one-time start is an explicit transition receipt, never a status/read or an
// old successful response. Lost starts remain uncertain instead of replaying.
func AssignmentReceiptError(subject coordination.Ref, request coordination.WorkReport, result coordination.WorkReportResult) error {
	a := result.Assignment
	if a.Contract != coordination.AssignmentContract || a.ID != request.Assignment || a.Worker == nil || *a.Worker != subject || a.Fence != request.Fence {
		return errors.New("work assignment receipt does not match this worker and intent")
	}
	if request.Action == "running" {
		if result.Disposition != "start-once" || result.Replayed || a.State != "start-claimed" {
			return errors.New("historical or uncertain start receipt grants no new execution; inspect local status and do not start another copy")
		}
		return nil
	}
	if result.Disposition != "recorded" && result.Disposition != "historical" {
		return errors.New("invalid work assignment report disposition")
	}
	return nil
}
