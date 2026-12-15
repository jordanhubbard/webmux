package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Model a request whose bytes arrive normally but whose write EOF is delayed.
// The reply-side test must not depend on that separate transport event.
type heldEOFReader struct {
	input   io.Reader
	release <-chan struct{}
	eof     bool
}

func (r *heldEOFReader) Read(p []byte) (int, error) {
	if r.eof {
		<-r.release
		return 0, io.EOF
	}
	n, err := r.input.Read(p)
	if err == io.EOF {
		r.eof = true
		if n > 0 {
			return n, nil
		}
		<-r.release
	}
	return n, err
}

type closingWaitingConnection struct {
	io.Reader
	request bytes.Buffer
	closed  bool
}

func (c *closingWaitingConnection) Write(p []byte) (int, error) { return c.request.Write(p) }

func (c *closingWaitingConnection) CloseWrite() error {
	c.closed = true
	return &net.OpError{Op: "close", Net: "unix", Err: syscall.ENOTCONN}
}

func TestWaitingWorkerReadsReplyAfterFailedWriteShutdown(t *testing.T) {
	for _, tc := range []struct {
		name string
		wire string
		want string
	}{
		{"complete refusal", "{\"outcome\":\"rejected\",\"error\":\"refused\"}\n", "rejected"},
		{"missing reply", "", "uncertain"},
		{"truncated reply", "{\"outcome\":\"rejected\"", "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &closingWaitingConnection{Reader: strings.NewReader(tc.wire)}
			reply, err := exchangeWaitingWorker(conn, RPCRequest{Protocol: 1})
			if reply.Outcome != tc.want || (err != nil) != (tc.want == "uncertain") {
				t.Fatalf("reply outcome %q, error %v", reply.Outcome, err)
			}
			var sent RPCRequest
			if !conn.closed || readWorkerRPC(&conn.request, &sent) != nil || sent.Protocol != 1 {
				t.Fatal("request was not framed and followed by a write shutdown")
			}
		})
	}
}

func TestWaitingSocketFramesRejectIncompleteOversizedAndMultipleValues(t *testing.T) {
	for _, message := range []string{
		`{"protocol":1}`,
		"{invalid}\n",
		"{\"protocol\":1}{\"protocol\":1}\n",
		strings.Repeat(" ", maxRPCBytes) + "{}\n",
	} {
		var request RPCRequest
		if err := readWorkerRPC(strings.NewReader(message), &request); err == nil {
			t.Fatal("accepted an incomplete, oversized or ambiguous worker frame")
		}
	}
}

func TestWaitingWorkerReadsCompleteRequestWithoutWriteEOF(t *testing.T) {
	request := waitingFixture(t)
	listener, endpoint, cleanup, err := newWaitingSocket()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := serveWaiting(ctx, listener, testHostSession, testHostKey, "current-worker", preflightAction)
		finished <- err
	}()
	c, err := net.Dial("unix", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = c.Close()
		cancel()
		_ = listener.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("worker fixture did not stop")
		}
	}()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if err := json.NewEncoder(c).Encode(request); err != nil {
		t.Fatal(err)
	}
	// Keep the write side open: a complete newline-delimited request must not
	// depend on delivery of an AF_UNIX half-close before the worker acts.
	var response RPCResponse
	if err := json.NewDecoder(c).Decode(&response); err != nil {
		t.Fatalf("complete request waited for EOF: %v", err)
	}
	if response.Error != "" || response.Outcome != "consumed" {
		t.Fatal(response)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if len(hostSnapshot(t).Consumed) != 1 {
		t.Fatal("request not consumed exactly once")
	}
}

func TestWaitingClientReadsCompleteReplyWithoutReadEOF(t *testing.T) {
	listener, endpoint, cleanup, err := newWaitingSocket()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	release := make(chan struct{})
	finished := make(chan error, 1)
	var phase atomic.Value
	phase.Store("waiting for connection")
	defer func() {
		close(release)
		_ = listener.Close()
		select {
		case err := <-finished:
			if err != nil {
				t.Errorf("fixture peer failed in %s: %v", phase.Load(), err)
			}
		case <-time.After(2 * time.Second):
			t.Error("fixture peer did not stop")
		}
	}()
	go func() {
		var peerError error
		defer func() { finished <- peerError }()
		c, err := listener.Accept()
		if err != nil {
			peerError = err
			return
		}
		defer c.Close()
		var request RPCRequest
		phase.Store("reading request with write EOF withheld")
		input := &heldEOFReader{input: c, release: release}
		if peerError = readWorkerRPC(input, &request); peerError != nil {
			return
		}
		phase.Store("writing reply")
		if peerError = json.NewEncoder(c).Encode(RPCResponse{Protocol: 1, Outcome: "consumed"}); peerError != nil {
			return
		}
		phase.Store("complete reply sent; read EOF withheld")
		<-release // Keep the write side open after sending the complete reply.
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	response, err := callWaitingWorker(ctx, endpoint, RPCRequest{Protocol: 1})
	if err != nil || response.Outcome != "consumed" {
		t.Fatalf("complete reply waited for EOF, peer phase=%s: %+v %v", phase.Load(), response, err)
	}
}

func TestWaitingSocketRPCConsumesExactlyOneIntent(t *testing.T) {
	testWaitingSocketRPC(t, 0)
}

func TestWaitingSocketRPCAllowsSlowPreparationWithinProductionBudget(t *testing.T) {
	// Real native validation may take longer than the old fixture's five
	// seconds while remaining inside the production 25-second RPC budget.
	testWaitingSocketRPC(t, 6*time.Second)
}

func testWaitingSocketRPC(t *testing.T, delay time.Duration) {
	t.Helper()
	request := waitingFixture(t)
	listener, endpoint, cleanup, err := newWaitingSocket()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	state, err := updateHostState(testHostSession, testHostKey, false, func(state *HostState) error { state.Control.Endpoint = endpoint; return nil })
	if err != nil {
		t.Fatal(err)
	}
	request.Action.Revision = state.Revision
	ctx, cancel := context.WithTimeout(context.Background(), recoveryWorkerTimeout+5*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	var phase atomic.Value
	phase.Store("waiting for request")
	started := time.Now()
	go func() {
		_, err := serveWaiting(ctx, listener, testHostSession, testHostKey, "current-worker", func(state HostState, action RecoveryAction) (preparedAction, error) {
			phase.Store("preparing action")
			if delay > 0 {
				select {
				case <-time.After(delay):
				case <-ctx.Done():
					return preparedAction{}, ctx.Err()
				}
			}
			prepared, err := preflightAction(state, action)
			phase.Store("prepared; awaiting durable consumption and reply")
			return prepared, err
		})
		phase.Store("worker finished")
		_ = listener.Close()
		finished <- err
	}()
	response := HostRPC(ctx, request)
	if response.Error != "" || response.Outcome != "consumed" {
		t.Fatalf("socket response after %s, phase=%s: %+v", time.Since(started), phase.Load(), response)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	// The original worker no longer exists. A reconnect still sees consumption
	// and cannot submit the request to a replacement actor or a shell prompt.
	response = HostRPC(ctx, request)
	if response.Error != "" || response.Outcome != "consumed" || len(hostSnapshot(t).Consumed) != 1 {
		t.Fatal(response)
	}
}

func TestWaitingSocketCancellationKeepsConsumedReceiptAfterLostReply(t *testing.T) {
	request := waitingFixture(t)
	listener, endpoint, cleanup, err := newWaitingSocket()
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	state, err := updateHostState(testHostSession, testHostKey, false, func(s *HostState) error { s.Control.Endpoint = endpoint; return nil })
	if err != nil {
		t.Fatal(err)
	}
	request.Action.Revision = state.Revision
	workerContext, cancelWorker := context.WithTimeout(context.Background(), recoveryWorkerTimeout+5*time.Second)
	defer cancelWorker()
	entered, release := make(chan struct{}), make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		_, err := serveWaiting(workerContext, listener, testHostSession, testHostKey, "current-worker", func(state HostState, action RecoveryAction) (preparedAction, error) {
			close(entered)
			select {
			case <-release:
				return preflightAction(state, action)
			case <-workerContext.Done():
				return preparedAction{}, workerContext.Err()
			}
		})
		_ = listener.Close()
		finished <- err
	}()
	clientContext, cancelClient := context.WithCancel(workerContext)
	defer cancelClient()
	response := make(chan RPCResponse, 1)
	go func() { response <- HostRPC(clientContext, request) }()
	select {
	case <-entered:
	case <-workerContext.Done():
		t.Fatal("worker did not enter preparation")
	}
	cancelClient()
	select {
	case reply := <-response:
		if reply.Outcome != "uncertain" || !strings.Contains(reply.Error, "canceled") {
			t.Fatalf("cancelled request lost uncertainty: %+v", reply)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not wake the established socket read")
	}
	close(release)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-workerContext.Done():
		t.Fatal("worker did not finish its approved action")
	}
	// The approved intent may commit after its caller stops waiting. Its lost
	// reply must not let a reconnect execute it again.
	recording := false
	query := &ActionReceiptQuery{ID: request.Action.ID, Instance: request.Action.Instance}
	policy := RPCRequest{Protocol: 1, Operation: "policy", SessionID: testHostSession, Key: testHostKey, Recording: &recording, ReceiptFor: query}
	observation := HostRPC(context.Background(), policy)
	receipt := observation.ActionReceipt
	if observation.Error != "" || receipt == nil || receipt.Mode != ActionConsumedControl ||
		receipt.SessionID != query.ID || receipt.Instance != query.Instance || !Verify(*receipt, testHostKey) {
		t.Fatalf("policy poll did not return the original signed receipt: %+v", observation)
	}
	wrong := policy
	wrong.ReceiptFor = &ActionReceiptQuery{ID: query.ID, Instance: "different-worker"}
	if reply := HostRPC(context.Background(), wrong); reply.Error != "" || reply.ActionReceipt != nil {
		t.Fatalf("policy poll reported a receipt for another worker: %+v", reply)
	}
	legacy := policy
	legacy.ReceiptFor = nil
	if reply := HostRPC(context.Background(), legacy); reply.Error != "" || reply.ActionReceipt != nil {
		t.Fatalf("unsolicited receipt to legacy caller: %+v", reply)
	}
	reply := HostRPC(context.Background(), request)
	if reply.Error != "" || reply.Outcome != "consumed" || len(hostSnapshot(t).Consumed) != 1 {
		t.Fatalf("lost reply permitted another execution: %+v", reply)
	}
	if _, err := updateHostState(testHostSession, testHostKey, false, func(s *HostState) error {
		s.Control.Mode = "waiting"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if reply := HostRPC(context.Background(), policy); reply.Error != "" || reply.ActionReceipt != nil {
		t.Fatalf("waiting worker was allowed to clear an uncertain receipt: %+v", reply)
	}
}

func TestWaitingWorkerOnlyMarksPreConsumptionEvidenceRefresh(t *testing.T) {
	for _, kind := range []string{"revision", "task complete", "unknown task", "permanent preflight", "task changed during preflight"} {
		t.Run(kind, func(t *testing.T) {
			request, a, source := unfinishedTaskAction(t)
			listener, endpoint, cleanup, err := newWaitingSocket()
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			prepare := func(HostState, RecoveryAction) (preparedAction, error) { return preparedAction{Kind: "native"}, nil }
			wantStage := refusalCheckpointObservation
			switch kind {
			case "revision":
				wantStage = refusalWaitingState
				request.Action.Revision--
			case "task complete":
				if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_complete", "one")), 0600); err != nil {
					t.Fatal(err)
				}
			case "unknown task":
				if err := os.WriteFile(a.NativeStateFile, []byte(source+"{partial"), 0600); err != nil {
					t.Fatal(err)
				}
			case "permanent preflight":
				wantStage = refusalNativePreflight
				prepare = func(HostState, RecoveryAction) (preparedAction, error) {
					return preparedAction{}, errors.New("unsupported native configuration")
				}
			case "task changed during preflight":
				wantStage = refusalCheckpointPublication
				prepare = func(HostState, RecoveryAction) (preparedAction, error) {
					return preparedAction{Kind: "native"}, os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_complete", "one")), 0600)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				_, err := serveWaiting(ctx, listener, testHostSession, testHostKey, "current-worker", prepare)
				done <- err
			}()
			defer func() {
				cancel()
				listener.Close()
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					t.Error("owned refresh worker did not stop")
				}
			}()
			response, err := callWaitingWorker(context.Background(), endpoint, request)
			if err != nil || response.Outcome != "rejected" || response.Error == "" || len(hostSnapshot(t).Consumed) != 0 {
				t.Fatal("not an explicit pre-consumption refusal", response, err)
			}
			want := ""
			if response.AutomaticRefusalStage() != wantStage {
				t.Fatal("incorrect refusal stage", kind, response.RefusalStage, wantStage)
			}
			unknown := RPCResponse{RefusalStage: response.Error}
			if (RPCResponse{}).AutomaticRefusalStage() != "unspecified" || unknown.AutomaticRefusalStage() != "unspecified" {
				t.Fatal("missing or unrecognized refusal stage produced an unbounded value")
			}
			if kind == "revision" || kind == "task complete" || kind == "task changed during preflight" {
				want = RefreshSameTask
			}
			if response.Retry != want {
				t.Fatal("incorrect refresh authority", kind, response.Retry, want)
			}
		})
	}
}
