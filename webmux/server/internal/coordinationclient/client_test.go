package coordinationclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestLocalStatusAndReportCommandsKeepRoutingAndIntent(t *testing.T) {
	intent := `{"request_id":"stable-progress-intent","action":"work","text":"Validated"}`
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer wmc1.local.test" {
			t.Error("lost scoped authorization")
		}
		switch r.URL.Path {
		case "/work":
			if r.Method != "GET" || r.URL.Query().Get("after") != "9" {
				t.Error("wrong local read")
			}
			_, _ = io.WriteString(w, `{"contract":"webmux-local-work/v1","next_cursor":9}`)
		case "/report":
			body, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || string(body) != intent {
				t.Error("report intent changed", string(body))
			}
			_, _ = io.WriteString(w, `{"status":"updated"}`)
		default:
			t.Error("global route used", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer endpoint.Close()
	file := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	access := Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.local.test"}
	if err := WriteAccess(file, access); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run([]string{"status", "--after", "9"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), coordination.WorkerContract) {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := Run([]string{"report"}, strings.NewReader(intent), &out); err != nil || !strings.Contains(out.String(), "updated") {
		t.Fatal(out.String(), err)
	}
	// A replacement controller is reloaded instead of reusing the old endpoint.
	access.Endpoint = "http://example.test:8080"
	if err := WriteAccess(file, access); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"status"}, strings.NewReader(""), &out); err == nil {
		t.Fatal("stale controller access cached")
	}
	access.Endpoint = endpoint.URL
	for _, route := range []struct{ method, path string }{{"POST", "/work"}, {"GET", "/report"}, {"POST", "/report?after=1"}, {"GET", "/work?after=1&after=2"}} {
		if err := Request(context.Background(), access, route.method, route.path, strings.NewReader(intent), &out); err == nil {
			t.Fatal("invalid local route accepted", route)
		}
	}
}

func TestLocalClientScopesCapabilityAndRefusesRedirects(t *testing.T) {
	token := "wmc1.fixture.capability"
	arrived := false
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { arrived = true }))
	defer foreign.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("missing scoped authorization")
		}
		if r.URL.Path == "/act" {
			http.Redirect(w, r, foreign.URL, 302)
			return
		}
		_, _ = io.WriteString(w, "{\"contract\":\""+coordination.Contract+"\"}\n")
	}))
	defer local.Close()
	fixtureSession := "10000000-0000-4000-8000-000000000001"
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", fixtureSession)
	access := Access{Contract: coordination.Contract, Endpoint: local.URL, Capability: token, Subject: coordination.Ref{Session: fixtureSession}}
	file := filepath.Join(t.TempDir(), "access.json")
	if err := WriteAccess(file, access); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	var out bytes.Buffer
	if err := Run([]string{"view"}, strings.NewReader(""), &out); err != nil || !strings.Contains(out.String(), coordination.Contract) || strings.Contains(out.String(), token) {
		t.Fatal(out.String(), err)
	}
	if err := Run([]string{"act"}, strings.NewReader(`{"request_id":"one-original"}`), &out); err == nil || arrived {
		t.Fatal("capability followed a redirect", err, arrived)
	}
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "10000000-0000-4000-8000-000000000002")
	out.Reset()
	if err := Run([]string{"view"}, strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "another session") || out.Len() != 0 {
		t.Fatal("foreign session borrowed a fixture capability", err, out.String())
	}
	access.Endpoint = "http://example.test:8080"
	if err := Request(context.Background(), access, "GET", "/view", nil, &out); err == nil {
		t.Fatal("capability sent to a nonlocal endpoint")
	}
}

func TestOnlyExplicitExternalAuthorityRefusalUsesMACGuidance(t *testing.T) {
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		if r.URL.Path == "/view" {
			_, _ = io.WriteString(w, `{"code":"external_authority"}`)
			return
		}
		_, _ = io.WriteString(w, `{"error":"assignment conflict"}`)
	}))
	defer endpoint.Close()
	access := Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.fixture.capability"}
	if err := Request(context.Background(), access, http.MethodGet, "/view", nil, io.Discard); err == nil || !strings.Contains(err.Error(), "webmux_mac_project_view") {
		t.Fatal("external authority refusal lost MAC guidance", err)
	}
	if err := Request(context.Background(), access, http.MethodPost, "/work/request", strings.NewReader("{}"), io.Discard); err == nil || strings.Contains(err.Error(), "MAC") {
		t.Fatal("ordinary conflict misidentified as MAC authority", err)
	}
}

func TestLegacySessionLocatorAndPrivateGuide(t *testing.T) {
	t.Setenv("WEBMUX_COORDINATION_CACHE_HOME", t.TempDir())
	t.Setenv("WEBMUX_COORDINATION_FILE", "")
	id := "10000000-0000-4000-8000-000000000001"
	key := strings.Repeat("a", 32)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", id)
	t.Setenv("WEBMUX_RECOVERY_SESSION", id)
	t.Setenv("WEBMUX_RECOVERY_KEY", key)
	locator, err := Locator(id, key)
	if err != nil {
		t.Fatal(err)
	}
	access := Access{Contract: coordination.Contract, Endpoint: "http://127.0.0.1:12345", Capability: "wmc1.fixture.private", Subject: coordination.Ref{Session: id}, Instructions: []string{"Read the scoped inbox."}}
	if err = WriteAccess(locator, access); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = Run([]string{"guide"}, strings.NewReader(""), &out); err != nil || strings.Contains(out.String(), access.Capability) {
		t.Fatal("guide exposed its credential", out.String(), err)
	}
	var guide map[string]any
	if json.Unmarshal(out.Bytes(), &guide) != nil || guide["contract"] != coordination.Contract {
		t.Fatal(out.String())
	}
	other, _ := Locator(id, strings.Repeat("b", 32))
	if other == locator {
		t.Fatal("foreign recovery identity shared a locator")
	}
	if _, err = Locator("../other", key); err == nil {
		t.Fatal("locator path traversal accepted")
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(locator, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err = Load(); err == nil {
			t.Fatal("public capability file accepted")
		}
	}
}

func TestActRejectsBusyExpiredAndOverlappingAdmissions(t *testing.T) {
	result := `{"status":"busy"}`
	var mu sync.Mutex
	setResult := func(value string) { mu.Lock(); result = value; mu.Unlock() }
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		data := result
		mu.Unlock()
		_, _ = io.WriteString(w, data)
	}))
	defer local.Close()
	file := filepath.Join(t.TempDir(), "access.json")
	fixtureSession := "10000000-0000-4000-8000-000000000003"
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", fixtureSession)
	if err := WriteAccess(file, Access{Contract: coordination.Contract, Endpoint: local.URL, Capability: "wmc1.fixture.capability", Subject: coordination.Ref{Session: fixtureSession}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	var out bytes.Buffer
	if err := Run([]string{"act"}, strings.NewReader(`{}`), &out); err == nil || !strings.Contains(out.String(), "busy") {
		t.Fatal("busy reservation returned CLI success", err)
	}
	setResult(`{"status":"reserved","expires":"2000-01-01T00:00:00Z"}`)
	out.Reset()
	if err := Run([]string{"act"}, strings.NewReader(`{}`), &out); err == nil {
		t.Fatal("old receipt was treated as a new reservation")
	}
	setResult(`{"status":"claimed","conflicts":[{"id":"existing"}]}`)
	out.Reset()
	if err := Run([]string{"act"}, strings.NewReader(`{}`), &out); err == nil {
		t.Fatal("overlap was silently accepted by the CLI")
	}
	setResult(`{"status":"admitted","state":"admitted"}`)
	out.Reset()
	if err := Run([]string{"act"}, strings.NewReader(`{}`), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"state":"admitted"`) {
		t.Fatal("message admission was relabeled as delivery")
	}
}

func TestAdmissionErrorRequiresCompletePeerClaimContext(t *testing.T) {
	for _, state := range []string{"pending", "unavailable", "stale", "unauthorized", "disabled", "invalid"} {
		result := coordination.Result{Status: "claimed", PeerClaims: []coordination.PeerClaimCheck{{State: state}}}
		if err := AdmissionError(result); err == nil {
			t.Fatal("incomplete claim context reported success", state)
		}
	}
	if err := AdmissionError(coordination.Result{Status: "claimed", PeerClaims: []coordination.PeerClaimCheck{{State: "current"}}}); err != nil {
		t.Fatal(err)
	}
}

func TestAdmissionErrorRefusesHistoricalAndUncertainLease(t *testing.T) {
	for _, status := range []string{"reserved", "renewed"} {
		if err := AdmissionError(coordination.Result{Status: status, Lease: &coordination.LeaseCheck{Current: false}}); err == nil {
			t.Fatal("historical outcome granted work", status)
		}
	}
	if err := AdmissionError(coordination.Result{Status: "reservation-pending"}); err == nil {
		t.Fatal("pending intent granted a lease")
	}
}

func TestAdmissionErrorRefusesUnverifiedLegacyLease(t *testing.T) {
	if err := AdmissionError(coordination.Result{Status: "reserved"}); err == nil {
		t.Fatal("legacy result granted work without current lease evidence")
	}
}

func TestLoadRefusesForeignSessionBeforeHTTP(t *testing.T) {
	file := filepath.Join(t.TempDir(), "access.json")
	access := Access{Contract: coordination.Contract, Endpoint: "http://127.0.0.1:1", Capability: "wmc1.fixture.private", Subject: coordination.Ref{Session: "10000000-0000-4000-8000-000000000004"}}
	if err := WriteAccess(file, access); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "10000000-0000-4000-8000-000000000005")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "another session") {
		t.Fatalf("foreign session accepted: %v", err)
	}
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", access.Subject.Session)
	if _, err := Load(); err != nil {
		t.Fatalf("matching fixture session refused: %v", err)
	}
}

func TestAssignmentStartReceiptNeverTurnsReplayIntoExecution(t *testing.T) {
	subject := coordination.Ref{Node: strings.Repeat("a", 32), Owner: "owner", Session: "worker", Incarnation: strings.Repeat("b", 32)}
	request := coordination.WorkReport{Request: "start-one-time", Assignment: strings.Repeat("c", 64), Fence: 1, Action: "running"}
	result := coordination.WorkReportResult{Assignment: coordination.WorkAssignment{Contract: coordination.AssignmentContract, ID: request.Assignment, Worker: &subject, Fence: 1, State: "start-claimed"}, Disposition: "start-once"}
	if err := AssignmentReceiptError(subject, request, result); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*coordination.WorkReportResult){func(r *coordination.WorkReportResult) { r.Replayed = true }, func(r *coordination.WorkReportResult) { r.Disposition = "historical" }, func(r *coordination.WorkReportResult) { r.Assignment.Fence++ }, func(r *coordination.WorkReportResult) { r.Assignment.State = "completed" }, func(r *coordination.WorkReportResult) { r.Assignment.ID = strings.Repeat("d", 64) }} {
		changed := result
		change(&changed)
		if err := AssignmentReceiptError(subject, request, changed); err == nil {
			t.Fatal("replayed or changed receipt granted execution", changed)
		}
	}
}

func TestLocalAvailabilityAndAssignmentReportsForwardInvocationSelector(t *testing.T) {
	instance := strings.Repeat("a", 32)
	t.Setenv(WorkerInstanceEnv, instance)
	subject := coordination.Ref{Node: strings.Repeat("a", 32), Owner: "owner", Session: "worker", Incarnation: strings.Repeat("b", 32)}
	report := coordination.WorkReport{Request: "begin-assignment-once", Assignment: strings.Repeat("c", 64), Fence: 1, Action: "running"}
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(WorkerInstanceHeader) != instance || r.Header.Get("Authorization") != "Bearer wmc1.local.fixture" {
			t.Error("lost invocation or capability scope")
		}
		if r.URL.Path == "/availability" {
			_ = json.NewEncoder(w).Encode(coordination.WorkOffer{Worker: subject, Revision: 1, Available: true})
			return
		}
		if r.URL.Path != "/assignments/report" || r.Method != "POST" {
			t.Error("wrong assignment route")
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(coordination.WorkReportResult{Assignment: coordination.WorkAssignment{Contract: coordination.AssignmentContract, ID: report.Assignment, Worker: &subject, Fence: 1, State: "start-claimed"}, Disposition: "start-once"})
	}))
	defer endpoint.Close()
	name := filepath.Join(t.TempDir(), "access.json")
	t.Setenv("WEBMUX_COORDINATION_FILE", name)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv("WEBMUX_RECOVERY_NATIVE_PARENT", "")
	access := Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.local.fixture", Subject: subject}
	if err := WriteAccess(name, access); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run([]string{"availability"}, strings.NewReader(`{"available":true}`), &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	body, _ := json.Marshal(report)
	if err := Run([]string{"assignment-report"}, bytes.NewReader(body), &out); err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct{ method, path string }{{"GET", "/availability"}, {"POST", "/availability?after=1"}, {"GET", "/assignments/report"}, {"POST", "/assignments/report?other=1"}} {
		if err := Request(context.Background(), access, route.method, route.path, strings.NewReader(`{}`), &out); err == nil {
			t.Fatal("invalid assignment route accepted", route)
		}
	}
}
