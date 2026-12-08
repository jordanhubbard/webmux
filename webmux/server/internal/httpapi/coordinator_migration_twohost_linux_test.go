//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"errors"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// These opt-in fixtures exchange setup through private SSH-copied files. Only
// production routes are served. Each host selects its own executable and paths;
// no native readiness, stop or acceptance proof is supplied by the harness.
type twoHostDescriptor struct {
	URL, Node, Grant, Project, Config, Provider string
	Certificate                                 []byte
}
type twoHostSetup struct{ Peer twoHostDescriptor }

func twoHostDirectory(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("WEBMUX_TWOHOST_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("private two-host directory required")
	}
	st, e := os.Lstat(dir)
	if e != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		t.Fatal("unsafe two-host directory", e)
	}
	return dir
}
func twoHostWrite(t *testing.T, name string, v any) {
	t.Helper()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	dir := twoHostDirectory(t)
	tmp := filepath.Join(dir, name+".tmp")
	if e = os.WriteFile(tmp, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(tmp, filepath.Join(dir, name)); e != nil {
		t.Fatal(e)
	}
}
func twoHostRead(t *testing.T, ctx context.Context, name string, v any) {
	t.Helper()
	for {
		raw, e := os.ReadFile(filepath.Join(twoHostDirectory(t), name))
		if e == nil {
			if json.Unmarshal(raw, v) != nil {
				t.Fatal("invalid private setup")
			}
			return
		}
		if !os.IsNotExist(e) {
			t.Fatal(e)
		}
		select {
		case <-ctx.Done():
			t.Fatal("private setup timeout", name, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}
func twoHostListen(t *testing.T) net.Listener {
	t.Helper()
	address := net.ParseIP(os.Getenv("WEBMUX_TWOHOST_ADDRESS"))
	if address == nil {
		t.Fatal("explicit fixture host IP required")
	}
	l, e := net.Listen("tcp", net.JoinHostPort(address.String(), "0"))
	if e != nil {
		t.Fatal(e)
	}
	return l
}
func intakeProviderServer(t *testing.T, h http.Handler) *httptest.Server {
	if os.Getenv("WEBMUX_TWOHOST_DIR") == "" {
		return httptest.NewServer(h)
	}
	s := httptest.NewUnstartedServer(h)
	s.Listener.Close()
	s.Listener = twoHostListen(t)
	s.Start()
	return s
}
func twoHostTLS(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	ip := net.ParseIP(os.Getenv("WEBMUX_TWOHOST_ADDRESS"))
	serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if e != nil {
		t.Fatal(e)
	}
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "isolated WebMux two-host fixture"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{ip}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, e := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	s := httptest.NewUnstartedServer(h)
	s.Listener.Close()
	s.Listener = twoHostListen(t)
	s.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}
func twoHostDescribe(t *testing.T, s *Server, tlsServer *httptest.Server) twoHostDescriptor {
	node, e := s.coordinationNode()
	if e != nil {
		t.Fatal(e)
	}
	raw := make([]byte, 32)
	if _, e = rand.Read(raw); e != nil {
		t.Fatal(e)
	}
	descriptor := twoHostDescriptor{URL: tlsServer.URL, Node: node, Certificate: tlsServer.Certificate().Raw, Grant: hex.EncodeToString(raw)}
	federationConfig(t, s, serverDirectory{Version: 1, Grants: []serverGrant{{ID: "peer", Owner: "owner", Credential: descriptor.Grant}}})
	return descriptor
}
func twoHostConfigure(t *testing.T, s *Server, h http.Handler, self, peer twoHostDescriptor) {
	t.Helper()
	cert, e := x509.ParseCertificate(peer.Certificate)
	if e != nil {
		t.Fatal(e)
	}
	s.peerRoots = x509.NewCertPool()
	s.peerRoots.AddCert(cert)
	federationConfig(t, s, serverDirectory{Version: 1, Servers: []serverPeer{{ID: "peer", Name: "Isolated peer", URL: peer.URL, Credential: peer.Grant}}, Grants: []serverGrant{{ID: "peer", Owner: "owner", Credential: self.Grant, Coordination: true, CoordinationHandoff: true, SourceNode: peer.Node, SourceOwner: "owner"}}})
	requireStatus(t, request(h, "POST", "/api/servers/peer/verify-identity", "{}", token(t, s, "owner")), 204)
	requireStatus(t, request(h, "PUT", "/api/servers/peer", directoryJSON(map[string]any{"name": "Isolated peer", "url": peer.URL, "coordination_owner": "owner", "coordination_handoff": true}), token(t, s, "owner")), 204)
}
func twoHostProfile(t *testing.T, s *Server, socket, reservation string) {
	t.Helper()
	uid := uint32(os.Geteuid())
	if e := s.store.WriteConfig("codex-runtime.yaml", codexRuntimeProfile{Version: 3, AllowMessages: os.Getenv("WEBMUX_TWOHOST_STEERING") != "", ManagedExecutions: true, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: socket, Reservations: []codexReservationProfile{{Path: reservation, ApplicationID: "source-controller-fixture"}}}); e != nil {
		t.Fatal(e)
	}
}
func twoHostPolicy(t *testing.T, s *Server, p handoffpolicy.Policy) {
	t.Helper()
	settings, e := handoffpolicy.Load(s.store, "owner")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = handoffpolicy.Update(s.store, "owner", settings.Revision, p); e != nil {
		t.Fatal(e)
	}
}

func twoHostRestartFault() bool {
	fault := os.Getenv("WEBMUX_TWOHOST_FAULT")
	return fault == "restart-and-lost-prepared" || fault == "kill-receiver-and-lost-prepared"
}

func twoHostRestart(t *testing.T, old *Server) *Server {
	t.Helper()
	if e := old.Close(); e != nil {
		t.Fatal("fixture server close", e)
	}
	fresh, e := New(old.store, Options{Name: "fixture", PeerRoots: old.peerRoots})
	if e != nil {
		t.Fatal("fixture server restart", e)
	}
	return fresh
}

func runTwoHostMigrationSource(t *testing.T, ctx context.Context, root, home, work, config, provider string, worker *native.ManagedWorker, ticket workersupervisor.Ticket, thread native.Thread, active native.TaskSnapshot, allow func(func()), history *atomic.Bool, steering string, steeringDone chan struct{}) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	initial := s
	var current atomic.Pointer[Server]
	current.Store(s)
	var transferFailed atomic.Bool
	srv := twoHostTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("WEBMUX_TWOHOST_FAULT") != "fail-capsule-transfer" || r.URL.Path != coordinationHandoffPath {
			current.Load().Handler().ServeHTTP(w, r)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var q handoffSourceRequest
		if json.Unmarshal(raw, &q) != nil || q.Operation != "capsule" {
			current.Load().Handler().ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		current.Load().Handler().ServeHTTP(rec, r)
		for k, vs := range rec.Header() {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		if rec.Code == 200 && rec.Body.Len() > 1 {
			transferFailed.Store(true)
			w.Header().Set("Content-Length", strconv.Itoa(rec.Body.Len()))
			w.WriteHeader(200)
			w.Write(rec.Body.Bytes()[:rec.Body.Len()/2])
			return
		}
		w.WriteHeader(rec.Code)
		io.Copy(w, rec.Body)
	}))
	t.Cleanup(func() {
		if latest := current.Load(); latest != initial {
			latest.Close()
		}
	})
	self := twoHostDescribe(t, s, srv)
	project, e := plane.InspectRepository(ctx, work)
	if e != nil {
		t.Fatal(e)
	}
	self.Project = project.ID
	self.Config = config
	self.Provider = provider
	twoHostWrite(t, "source.json", self)
	var setup twoHostSetup
	twoHostRead(t, ctx, "source-setup.json", &setup)
	twoHostConfigure(t, s, h, self, setup.Peer)
	if os.Getenv("WEBMUX_TWOHOST_FAULT") == "kill-receiver-and-lost-prepared" {
		twoHostWrite(t, "source-configured.json", map[string]bool{"ready": true})
	}
	socket := strings.TrimPrefix(worker.RemoteArguments()[1], "unix://")
	twoHostProfile(t, s, socket, filepath.Join(root, "reservations.json"))
	if _, e = s.sessionCoord.service.PinTaskAuthority(self.Node, "owner", project.ID, self.Node); e != nil {
		t.Fatal(e)
	}
	peer := worker.Peer()
	claim := plane.ManagedExecution{Owner: "owner", Thread: thread.ID, ThreadCreated: thread.CreatedAt, NativeInstance: active.NativeInstance, Socket: socket, Directory: work, NativeHome: home, SupervisorID: ticket.ID, SupervisorDirectory: ticket.Directory, PID: peer.PID, StartTicks: peer.StartTicks, BinarySHA256: peer.BinarySHA256, Domain: peer.Domain}
	if e = s.sessionCoord.service.RegisterManagedExecution(claim); e != nil {
		t.Fatal(e)
	}
	py, e := os.ReadFile("/usr/bin/python3")
	if e != nil {
		t.Fatal(e)
	}
	hash := sha256.Sum256(py)
	validation := handoffresult.Policy{Contract: handoffresult.PolicyContract, Scope: active.Revision, Seconds: 10, Checks: []handoffresult.Check{{Command: []string{"/usr/bin/python3", "-c", "from pathlib import Path; assert Path('result.txt').read_text() == 'original scope W1049 satisfied\\n'; assert Path('unfinished.txt').read_text() == 'original progress and required validation remain unfinished\\n'"}, BinarySHA256: hex.EncodeToString(hash[:])}}}
	twoHostPolicy(t, s, handoffpolicy.Policy{Source: true, Peers: []string{"peer"}, Validation: []handoffresult.Policy{validation}})
	if steering == "resume" {
		fixtureEnableGoalResume(t, s)
	}
	var ready map[string]bool
	twoHostRead(t, ctx, "receiver-ready.json", &ready)
	if !ready["ready"] {
		t.Fatal("receiver not configured")
	}
	response := request(h, "POST", "/api/coordinator/migrations", directoryJSON(map[string]string{"request_id": "two-host-original", "session_id": "codex:" + thread.ID, "peer_id": "peer"}), token(t, s, "owner"))
	requireStatus(t, response, 202)
	var view migrationView
	if json.Unmarshal(response.Body.Bytes(), &view) != nil || !view.Plan.Proposal.Valid() {
		t.Fatal("invalid proposal")
	}
	id := view.Plan.Proposal.ID
	original, e := s.sessionCoord.service.MigrationTask(self.Node, "owner", id)
	if e != nil {
		t.Fatal(e)
	}
	if os.Getenv("WEBMUX_TWOHOST_FAULT") == "reject-receiver-preflight" {
		_, denied := s.advanceSourceMigration(ctx, "owner", id)
		retained, readErr := s.sessionCoord.service.MigrationTask(self.Node, "owner", id)
		if denied == nil || readErr != nil || !reflect.DeepEqual(retained, original) || retained.Handoff != nil {
			t.Fatal("receiver refusal changed original task/custody", denied, readErr)
		}
		fresh, readErr := s.nativeTaskSource(ctx, "owner", thread.ID, false)
		if readErr != nil || fresh.task.ID != active.TaskID || fresh.task.Instance != active.NativeInstance || fresh.task.Revision != active.Revision || fresh.task.CanResumeGoal {
			t.Fatal("receiver refusal paused or replaced original goal", readErr)
		}
		client, readErr := workersupervisor.Open(ticket)
		if readErr != nil {
			t.Fatal(readErr)
		}
		defer client.Close()
		state, readErr := client.State(ctx)
		if readErr != nil || state.Phase != "running" || state.InputFenced || state.Receipt != nil || worker.Check() != nil {
			t.Fatal("receiver refusal fenced/stopped original execution", readErr)
		}
		twoHostWrite(t, "source-refused.json", map[string]string{"task": original.ID, "state": "running-unfenced"})
		t.Log("TWO-HOST receiver preflight refused; original task, goal and live unfenced execution unchanged")
		return
	}
	if os.Getenv("WEBMUX_TWOHOST_FAULT") == "fail-capsule-transfer" {
		var retained plane.CoordinatorTask
		for i := 0; i < 80; i++ {
			_, stepErr := s.advanceSourceMigration(ctx, "owner", id)
			retained, e = s.sessionCoord.service.MigrationTask(self.Node, "owner", id)
			if e != nil {
				t.Fatal(e)
			}
			if transferFailed.Load() && stepErr != nil && !errors.Is(stepErr, plane.ErrTaskBusy) {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
		if !transferFailed.Load() || retained.Handoff == nil || retained.Handoff.State != "source-stopped" || !reflect.DeepEqual(retained.Spec, original.Spec) || retained.Handoff.Continuation != nil {
			t.Fatal("truncated capsule admitted destination or lost original custody")
		}
		client, err := workersupervisor.Open(ticket)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		state, err := client.State(ctx)
		if err != nil || state.Phase != "stopped" || state.Receipt == nil || !state.InputFenced || worker.Check() == nil {
			t.Fatal("truncated capsule resumed or lost positive original stop", err)
		}
		twoHostWrite(t, "source-refused.json", map[string]string{"task": original.ID, "state": "stopped-retained"})
		t.Log("TWO-HOST capsule transfer truncated after positive source stop; original custody retained with no continuation")
		return
	}
	check := func() {
		observer := current.Load()
		task, e := observer.sessionCoord.service.MigrationTask(self.Node, "owner", id)
		if e != nil || task.Handoff == nil || task.Handoff.Continuation == nil || task.Custodian != task.Handoff.Continuation.Ref || (task.Handoff.State != "destination-start-pending" && task.Handoff.State != "destination-running") {
			t.Error("two-host inference without original custody", e)
		}
		w, e := workersupervisor.Open(ticket)
		if e != nil {
			t.Error(e)
			return
		}
		defer w.Close()
		state, e := w.State(ctx)
		if e != nil || state.Phase != "stopped" || state.Receipt == nil {
			t.Error("two-host inference before source stop", e)
		}
	}
	allowed, restarted, lostPrepared := false, false, false
	steeringReleased := false
	var task plane.CoordinatorTask
	for i := 0; i < 80; i++ {
		task, e = s.advanceSourceMigration(ctx, "owner", id)
		latest, readErr := s.sessionCoord.service.MigrationTask(self.Node, "owner", id)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if errors.Is(e, plane.ErrTaskBusy) {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
			i--
			continue
		}
		if e != nil {
			permitted := latest.Handoff != nil && latest.Handoff.State == "destination-start-pending"
			if twoHostRestartFault() && (!lostPrepared || os.Getenv("WEBMUX_TWOHOST_FAULT") == "kill-receiver-and-lost-prepared") && latest.Handoff != nil && latest.Handoff.State == "source-stopped" {
				permitted = true
				lostPrepared = true
			}
			if !permitted {
				t.Fatalf("two-host step %d: %v", i, e)
			}
			t.Log("retained start pending; observe/finalize next step", e)
		}
		if !restarted && twoHostRestartFault() && latest.Handoff != nil && latest.Handoff.State == "source-stopped" {
			s = twoHostRestart(t, s)
			current.Store(s)
			h = s.Handler()
			restarted = true
			retained, err := s.sessionCoord.service.MigrationTask(self.Node, "owner", id)
			if err != nil || !reflect.DeepEqual(retained, latest) {
				t.Fatal("source restart changed custody/checkpoint", err)
			}
			t.Log("source server instance restarted after positive source stop; exact original checkpoint/custody retained")
		}
		if !allowed && latest.Handoff != nil && latest.Handoff.State == "source-stopped" {
			allow(check)
			allowed = true
		}
		if steering != "" && !steeringReleased && latest.Handoff != nil && latest.Handoff.State == "destination-running" {
			twoHostWrite(t, "steering-ready.json", map[string]string{"task": latest.ID, "thread": thread.ID})
			var result map[string]string
			twoHostRead(t, ctx, "steering-result.json", &result)
			retained, err := s.sessionCoord.service.MigrationTask(self.Node, "owner", id)
			if err != nil || result["task"] != original.ID || result["authority"] != self.Node || retained.Pending != nil || retained.Fence <= retained.Handoff.Fence || !reflect.DeepEqual(retained.Spec, original.Spec) {
				t.Fatal("two-host steering lost original authority/receipt", err)
			}
			close(steeringDone)
			steeringReleased = true
		}
		if e == nil && task.Handoff != nil && task.Handoff.State == "complete" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("two-host migration timeout", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	if steering != "" && !steeringReleased {
		t.Fatal("physical two-host steering was not exercised")
	}
	if task.Handoff == nil || task.Handoff.State != "complete" || task.ID != original.ID || !reflect.DeepEqual(task.Spec, original.Spec) || task.Handoff.Acceptance == nil || !history.Load() || task.Handoff.Result.TotalTokens <= active.Goal.TokensUsed {
		t.Fatal("two-host original acceptance failed")
	}
	if twoHostRestartFault() && (!restarted || !lostPrepared) {
		t.Fatal("requested failure/restart not exercised")
	}
	if task.Handoff.Result.Stop.Source.Boot == peer.Domain.Boot {
		t.Fatal("test did not cross physical boot identities")
	}
	// Acknowledgement is a separate idempotent operation after original acceptance.
	if _, e = s.advanceSourceMigration(ctx, "owner", id); e != nil {
		t.Fatal("receiver close acknowledgement", e)
	}
	twoHostWrite(t, "source-result.json", task)
	t.Logf("TWO-HOST original task accepted id=%s source-boot=%s receiver-boot=%s", task.ID, peer.Domain.Boot, task.Handoff.Result.Stop.Source.Boot)
}

func TestOfficialMigrationTwoHostReceiver(t *testing.T) {
	if os.Getenv("WEBMUX_TWOHOST_ROLE") != "receiver" || os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("explicit two-host receiver fixture")
	}
	dir := twoHostDirectory(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	initial := s
	var current atomic.Pointer[Server]
	current.Store(s)
	var injected atomic.Bool
	srv := twoHostTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server := current.Load()
		if r.URL.Path != coordinationMigrationPath || os.Getenv("WEBMUX_TWOHOST_FAULT") != "restart-and-lost-prepared" || injected.Load() {
			server.Handler().ServeHTTP(w, r)
			return
		}
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			t.Error(e)
			w.WriteHeader(500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		server.Handler().ServeHTTP(rec, r)
		var view migrationPeerView
		if rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &view) == nil && view.State == "prepared" && injected.CompareAndSwap(false, true) {
			fresh := twoHostRestart(t, server)
			current.Store(fresh)
			t.Log("receiver server instance restarted after durable preparation; successful reply discarded")
			http.Error(w, "fixture lost successful prepared reply", 503)
			return
		}
		for k, vs := range rec.Header() {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(func() {
		latest := current.Load()
		if latest != initial {
			latest.Close()
		}
	})
	self := twoHostDescribe(t, s, srv)
	twoHostWrite(t, "receiver.json", self)
	var setup twoHostSetup
	twoHostRead(t, ctx, "receiver-setup.json", &setup)
	twoHostConfigure(t, s, h, self, setup.Peer)
	root := filepath.Join(dir, "worker")
	home := filepath.Join(dir, "account")
	runtime := filepath.Join(dir, "runtime")
	template := filepath.Join(dir, "template")
	for _, path := range []string{root, home, runtime, template} {
		if e := os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(template, "config.toml"), []byte(setup.Peer.Config), 0600); e != nil {
		t.Fatal(e)
	}
	reservations := filepath.Join(dir, "reservations.json")
	if e := os.WriteFile(reservations, []byte(`{"contract":"cooperating-session-reservations/v1","application_id":"source-controller-fixture","catalog":"codex","complete":true,"excluded_session_ids":[],"private_roots":[]}`), 0600); e != nil {
		t.Fatal(e)
	}
	twoHostProfile(t, s, filepath.Join(dir, "unshared-global.sock"), reservations)
	if _, e := s.sessionCoord.service.PinTaskAuthority(self.Node, "owner", setup.Peer.Project, setup.Peer.Node); e != nil {
		t.Fatal(e)
	}
	twoHostPolicy(t, s, handoffpolicy.Policy{Receive: os.Getenv("WEBMUX_TWOHOST_FAULT") != "reject-receiver-preflight", Peers: []string{"peer"}, Worker: &handoffpolicy.Worker{Binary: os.Getenv("WEBMUX_CODEX_BINARY"), BinarySHA256: os.Getenv("WEBMUX_MANAGED_BINARY_SHA256"), AccountHome: home, TemplateHome: template, WorkRoot: root, RuntimeRoot: runtime}})
	t.Cleanup(func() {
		records, _ := current.Load().sessionCoord.service.DestinationHandoffs("owner")
		for _, r := range records {
			if r.Claim != nil {
				exec.Command("systemctl", "--user", "stop", r.Claim.Domain.Unit).Run()
				exec.Command("systemctl", "--user", "stop", "webmux-supervisor-"+r.Claim.SupervisorID+".service").Run()
			}
		}
	})
	var crashWait func()
	if os.Getenv("WEBMUX_TWOHOST_FAULT") == "kill-receiver-and-lost-prepared" {
		var configured map[string]bool
		twoHostRead(t, ctx, "source-configured.json", &configured)
		crashWait = twoHostCrashReceiver(t, ctx, s, srv, setup.Peer, func(fresh *Server) { current.Store(fresh) })
	}
	twoHostWrite(t, "receiver-ready.json", map[string]bool{"ready": true})
	if crashWait != nil {
		crashWait()
		injected.Store(true)
	}

	if os.Getenv("WEBMUX_TWOHOST_FAULT") == "reject-receiver-preflight" || os.Getenv("WEBMUX_TWOHOST_FAULT") == "fail-capsule-transfer" {
		var refused map[string]string
		twoHostRead(t, ctx, "source-refused.json", &refused)
		rows, err := current.Load().sessionCoord.service.DestinationHandoffs("owner")
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("WEBMUX_TWOHOST_FAULT") == "fail-capsule-transfer" {
			if len(rows) != 1 || rows[0].Claim != nil || rows[0].Continuation != nil || rows[0].Final != nil || refused["state"] != "stopped-retained" {
				t.Fatal("truncated capsule admitted execution or completion")
			}
		} else if len(rows) != 0 || refused["state"] != "running-unfenced" {
			t.Fatal("refused receiver admitted a continuation")
		}
		twoHostWrite(t, "receiver-refused.json", refused)
		t.Log("TWO-HOST rejected preflight left no destination continuation or execution")
		return
	}
	if os.Getenv("WEBMUX_TWOHOST_STEERING") != "" {
		var ready map[string]string
		twoHostRead(t, ctx, "steering-ready.json", &ready)
		server := current.Load()
		fixtureExerciseContinuationInput(t, ctx, server, ready["thread"], setup.Peer.Node, os.Getenv("WEBMUX_TWOHOST_STEERING"))
		twoHostWrite(t, "steering-result.json", map[string]string{"task": ready["task"], "authority": setup.Peer.Node})
		t.Log("TWO-HOST native continuation steered under original authority; repeat retained without resend")
	}
	var accepted plane.CoordinatorTask
	twoHostRead(t, ctx, "source-result.json", &accepted)
	records, e := current.Load().sessionCoord.service.DestinationHandoffs("owner")
	if e != nil || len(records) != 1 || records[0].State != "closed" || records[0].Source.ID != accepted.ID || records[0].Final == nil {
		t.Fatal("receiver closure mirror", e)
	}
	if twoHostRestartFault() && !injected.Load() {
		t.Fatal("prepared reply was not discarded")
	}
	twoHostWrite(t, "receiver-result.json", records[0])
	t.Log("two-host closed original authority mirror and retained independently sealed native result")
}
