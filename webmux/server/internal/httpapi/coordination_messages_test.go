package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/coordinationmcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/gitobserve"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func (p *coordinationPair) messaging(t *testing.T, enabled bool) {
	t.Helper()
	node, err := p.a.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_owner": "owner", "coordination_messages": enabled}), token(t, p.a, "owner")), 204)
	requireStatus(t, request(p.bh, "PUT", "/api/server-grants/controller", directoryJSON(map[string]any{"owner": "owner", "coordination": true, "coordination_messages": enabled, "source_node_id": node, "source_owner": "owner"}), token(t, p.b, "owner")), 204)
	p.refresh(t)
}
func coordinationMessageWait(t *testing.T, p *coordinationPair, id, state, transport string) {
	t.Helper()
	coordinationMessageWaitWithin(t, p, id, state, transport, 15*time.Second)
}
func coordinationMessageWaitWithin(t *testing.T, p *coordinationPair, id, state, transport string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		view := p.view(t, 0)
		for _, message := range view.Outbox {
			if message.ID == id && message.State == state && (transport == "" || message.Transport == transport) {
				return
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("message did not reach %s/%s: %+v", state, transport, p.view(t, 0).Outbox)
}
func TestCoordinationRemoteMessageLostHTTPSReplyUsesStatusAndExplicitReceipts(t *testing.T) {
	testCoordinationRemoteMessageLostReply(t, false, 0)
}

func TestCoordinationRemoteMessageAbsentWhileOriginalAdmissionIsPending(t *testing.T) {
	testCoordinationRemoteMessageLostReply(t, true, 0)
}

func TestCoordinationRemoteMessageAbsentWhileOriginalAdmissionHasOneRefusal(t *testing.T) {
	testCoordinationRemoteMessageLostReply(t, true, 1)
}

func TestCoordinationRemoteMessageAbsentWhileOriginalAdmissionHasTwoRefusals(t *testing.T) {
	testCoordinationRemoteMessageLostReply(t, true, 2)
}

func testCoordinationRemoteMessageLostReply(t *testing.T, beforeCommit bool, refusedReplays int64) {
	t.Helper()
	// Release the original request after the first replay, or after the
	// second when exercising a retry following an explicit refusal.
	releaseAfter := int64(2)
	if refusedReplays > 0 {
		releaseAfter = 3
	}
	var admits, admittedRequests, statuses, absent atomic.Int64
	var original atomic.Pointer[plane.WireMessage]
	var concurrentProof atomic.Bool
	firstAdmissionDone := make(chan struct{})
	replayDone := make(chan struct{})
	dropReply := func(w http.ResponseWriter) {
		connection, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = connection.Close()
	}
	var p *coordinationPair
	p = peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationMessagesPath {
			next.ServeHTTP(w, r)
			return
		}
		var body coordinationMessageExchange
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		data, _ := json.Marshal(body)
		r.Body = io.NopCloser(bytes.NewReader(data))
		if body.Operation == "admit" {
			attempt := admits.Add(1)
			if attempt == 1 {
				original.Store(&body.Envelope)
				defer close(firstAdmissionDone)
				if beforeCommit {
					// Let a status request see absence while the first handler still
					// owns the request. The recipient can finish after the wire closes.
					dropReply(w)
					t.Log("disconnected before first admission committed")
					select {
					case <-replayDone:
					case <-t.Context().Done():
						return
					}
					ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
					defer cancel()
					r = r.WithContext(ctx)
				}
				recorded := httptest.NewRecorder()
				next.ServeHTTP(recorded, r)
				var receipt plane.RemoteReceipt
				if err := json.Unmarshal(recorded.Body.Bytes(), &receipt); recorded.Code != http.StatusOK || err != nil || !receipt.Valid(body.Envelope) {
					t.Errorf("first admission returned an invalid receipt with HTTP %d, state %q, decode error %v", recorded.Code, receipt.State, err)
				} else if receipt.State == "admitted" {
					admittedRequests.Add(1)
				} else if !beforeCommit || receipt.State != "recipient-project-unavailable" {
					t.Errorf("first admission returned unexpected receipt state %q", receipt.State)
				}
				t.Logf("first admission returned its receipt in state %q", receipt.State)
				if !beforeCommit {
					dropReply(w)
					t.Log("disconnected after first admission committed")
				}
				return
			}
			if first := original.Load(); first == nil || first.ID != body.Envelope.ID || first.Hash() != body.Envelope.Hash() {
				t.Error("replayed admission changed the durable envelope")
			}
			if !beforeCommit || absent.Load() < attempt-1 {
				t.Errorf("admission %d was sent without a new authenticated absence receipt", attempt)
			}
			started := time.Now()
			recorded := httptest.NewRecorder()
			refuse := attempt <= refusedReplays+1
			if refuse {
				ctx, cancel := context.WithCancel(r.Context())
				defer cancel()
				r = r.WithContext(gitobserve.WithTrace(ctx, func(event gitobserve.Event) {
					if event.Phase == "repository.roots" && ctx.Err() == nil {
						cancel()
						// A separate refresh can publish a valid observation while
						// the canceled verification is still returning.
						if refusedReplays == 1 {
							snapshots := p.b.sessions.List(body.Envelope.To.Owner)
							for _, snapshot := range snapshots {
								if snapshot.ID == body.Envelope.To.Session {
									_, proof := p.b.inspectCoordinationBindings(t.Context(), []session.Session{snapshot})
									concurrentProof.Store(proof != nil && proof.ID == body.Envelope.Project)
									break
								}
							}
						}
					}
				}))
			}
			next.ServeHTTP(recorded, r)
			var receipt plane.RemoteReceipt
			if err := json.Unmarshal(recorded.Body.Bytes(), &receipt); recorded.Code != 200 || err != nil || !receipt.Valid(body.Envelope) {
				t.Errorf("admission %d returned an invalid receipt with status %d: %v", attempt, recorded.Code, err)
			} else if receipt.State == "admitted" {
				admittedRequests.Add(1)
			}
			if refuse && receipt.State != "recipient-project-unavailable" {
				t.Errorf("controlled replay %d = %s, expected recipient-project-unavailable", attempt, receipt.State)
			}
			t.Logf("admission %d returned HTTP %d / %s in %s", attempt, recorded.Code, receipt.State, time.Since(started))
			for key, values := range recorded.Header() {
				w.Header()[key] = values
			}
			w.WriteHeader(recorded.Code)
			_, _ = w.Write(recorded.Body.Bytes())
			if beforeCommit && attempt == releaseAfter {
				close(replayDone)
			}
			return
		}
		if !beforeCommit {
			// This case drops a committed reply. A slow admission can outlive
			// the sender's wire deadline, so hold status at the commit boundary.
			select {
			case <-firstAdmissionDone:
			case <-r.Context().Done():
				return
			}
		}
		recorded := httptest.NewRecorder()
		next.ServeHTTP(recorded, r)
		var receipt plane.RemoteReceipt
		if recorded.Code == http.StatusOK && json.Unmarshal(recorded.Body.Bytes(), &receipt) == nil && receipt.Valid(body.Envelope) {
			statuses.Add(1)
			if receipt.State == "absent" {
				if first := original.Load(); first == nil || first.ID != body.Envelope.ID || first.Hash() != body.Envelope.Hash() {
					t.Error("absence receipt refers to a different admission envelope")
				} else {
					absent.Add(1)
				}
			}
			t.Logf("recipient HTTPS status exchange returned HTTP %d, receipt state %q", recorded.Code, receipt.State)
		} else {
			t.Logf("recipient HTTPS status exchange returned HTTP %d without a decoded receipt", recorded.Code)
		}
		for key, values := range recorded.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(recorded.Code)
		_, _ = w.Write(recorded.Body.Bytes())
	})
	p.messaging(t, true)
	target := p.remote[1].Subject
	// A successful poll can briefly publish a partial snapshot while the
	// recipient's project is being verified. Wait for the recipient before
	// sending the single request whose reply this test will interrupt.
	deadline := time.Now().Add(20 * time.Second)
	for {
		view := p.view(t, 0)
		if slices.ContainsFunc(view.Peers, func(peer plane.PeerView) bool {
			return peer.State == "current" && peer.Snapshot != nil && peer.Snapshot.Messaging &&
				slices.ContainsFunc(peer.Snapshot.Members, func(member plane.Member) bool {
					return member.Ref == target && member.Active && member.Present && member.Revoked == nil
				})
		}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("recipient did not appear in a current messaging snapshot")
		}
		time.Sleep(100 * time.Millisecond)
	}
	arrivals, _, _, _, err := p.b.sessions.SubscribeEvents("owner", 0, "", session.EventFilter{Types: []string{"coordination."}})
	if err != nil {
		t.Fatal(err)
	}
	defer arrivals.Close()
	operation := plane.Request{ID: "https-remote-handoff", Action: "message", Target: &target, Kind: "handoff", Text: "Remote inbox task: review ownership."}
	sender := p.agent
	if beforeCommit && refusedReplays == 1 && os.Getenv("WEBMUX_SOURCE_TIMINGS") == "1" {
		// Capture the original sender's Git witnesses for the native process trace.
		// Serialize and log them after the request to keep logger I/O out of the deadline.
		sender = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var mu sync.Mutex
			events := make([]gitobserve.Event, 0, 64)
			ctx := gitobserve.WithAdditionalTrace(r.Context(), func(event gitobserve.Event) {
				mu.Lock()
				defer mu.Unlock()
				if len(events) < cap(events) {
					events = append(events, event)
				}
			})
			p.agent.ServeHTTP(w, r.WithContext(ctx))
			mu.Lock()
			defer mu.Unlock()
			for _, event := range events {
				encoded, err := json.Marshal(event)
				if err != nil {
					t.Error(err)
					continue
				}
				t.Logf("REPOSITORY_GIT_TIMING %s", encoded)
			}
		})
	}
	response := request(sender, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
	requireStatus(t, response, 200)
	var result plane.Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Transport != "pending" {
		t.Fatal(result, err)
	}
	// Allow one full 30-second project revalidation window plus time for HTTPS retry.
	coordinationMessageWaitWithin(t, p, result.Record, "admitted", "remote-admitted", 45*time.Second)
	select {
	case <-firstAdmissionDone:
	case <-time.After(5 * time.Second):
		t.Fatal("first admission did not settle")
	}
	if refusedReplays == 1 && !concurrentProof.Load() {
		t.Fatal("concurrent refresh did not verify the recipient repository")
	}
	transmissions, statusChecks, absences := admits.Load(), statuses.Load(), absent.Load()
	t.Logf("admission/status/absent exchanges = %d/%d/%d", transmissions, statusChecks, absences)
	if statusChecks < 1 {
		t.Fatal("the lost reply was not reconciled through an authenticated status check")
	}
	if beforeCommit {
		// The recipient can independently refuse further attempts while its
		// project proof is unavailable. Each replay still requires a fresh
		// authenticated absence for this exact envelope.
		if transmissions < releaseAfter || absences < transmissions-1 {
			t.Fatalf("expected at least %d admissions, each replay backed by a fresh authenticated absence", releaseAfter)
		}
	} else if transmissions != 1 || absences != 0 {
		t.Fatal("the committed admission was resent after its reply was lost")
	}
	// A delayed original request can lose its repository proof too. Every
	// admission that returns an admitted receipt must announce an arrival.
	wantNotices := admittedRequests.Load()
	if wantNotices == 0 {
		t.Fatal("no admission returned an admitted receipt")
	}
	for received := range wantNotices {
		select {
		case ev := <-arrivals.C:
			if ev.Type != "coordination.message" || ev.SessionID != target.Session || ev.Data["record_id"] != result.Record {
				t.Fatalf("arrival event = %+v", ev)
			}
			if _, leaked := ev.Data["text"]; leaked {
				t.Fatal("arrival event carries message text")
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("received %d of %d coordination.message events", received, wantNotices)
		}
	}
	recipient := p.b.CoordinationAgentHandler()
	viewResponse := request(recipient, "GET", "/view", "", p.remote[1].Capability)
	requireStatus(t, viewResponse, 200)
	var view plane.View
	if err := json.Unmarshal(viewResponse.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, message := range view.Inbox {
		if message.ID == result.Record {
			count++
			if message.State != "admitted" || message.From != p.access[0].Subject {
				t.Fatal(message)
			}
		}
	}
	if count != 1 {
		t.Fatal("duplicate or missing remote inbox", count)
	}
	foreign := request(recipient, "POST", "/act", directoryJSON(plane.Request{ID: "foreign-remote-receipt", Action: "delivered", Record: result.Record}), p.remote[2].Capability)
	requireStatus(t, foreign, 200)
	if !strings.Contains(foreign.Body.String(), "not-owned") {
		t.Fatal(foreign.Body.String())
	}
	for _, receipt := range []struct{ action, state string }{
		{"delivered", "delivered"},
		{"acknowledge", "acknowledged"},
		{"complete", "completed"},
	} {
		action := plane.Request{ID: "remote-receipt-" + receipt.action, Action: receipt.action, Record: result.Record}
		var recorded plane.Result
		deadline := time.Now().Add(15 * time.Second)
		for {
			response := request(recipient, "POST", "/act", directoryJSON(action), p.remote[1].Capability)
			requireStatus(t, response, http.StatusOK)
			recorded = plane.Result{}
			if err := json.Unmarshal(response.Body.Bytes(), &recorded); err != nil {
				t.Fatalf("recipient %s action returned an invalid receipt", receipt.action)
			}
			t.Logf("recipient %s action returned disposition %q, state %q", receipt.action, recorded.Status, recorded.State)
			if recorded.Status != "project-unavailable" || time.Now().After(deadline) {
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		if recorded.Status != "recorded" || recorded.State != receipt.state || recorded.Record != result.Record {
			t.Errorf("recipient %s action did not record the expected %s receipt for the message", receipt.action, receipt.state)
		}
	}
	coordinationMessageWait(t, p, result.Record, "completed", "remote-admitted")
	repeated := request(p.agent, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
	requireStatus(t, repeated, 200)
	if repeated.Body.String() != response.Body.String() {
		t.Fatal("original admission changed")
	}
	text, err := p.b.sessions.Scrollback("owner", target.Session)
	if err != nil || strings.Contains(text, operation.Text) {
		t.Fatal("remote message entered the terminal", err)
	}
}

func TestCoordinationRemoteHandoffSurvivesCanceledRepositoryProof(t *testing.T) {
	var exchanges atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == coordinationMessagesPath {
			exchanges.Add(1)
		}
		next.ServeHTTP(w, r)
	})
	// Drive the isolated sender deliberately while the real HTTPS receiver stays live.
	p.a.sessionCoord.cancel()
	<-p.a.sessionCoord.done
	p.a.sessionCoord.cancel = nil
	p.messaging(t, true)

	target := p.remote[1].Subject
	operation := plane.Request{ID: "handoff-after-repository-proof", Action: "message", Target: &target, Kind: "handoff", Text: "Review after repository verification."}
	response := request(p.agent, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
	requireStatus(t, response, 200)
	var result plane.Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Transport != "pending" {
		t.Fatal("handoff was not queued", err)
	}
	node, err := p.a.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	records, err := p.a.sessionCoord.service.RemoteRecords(node)
	if err != nil || len(records) != 1 || records[0].Envelope.ID != result.Record {
		t.Fatal("original handoff is missing from the outbox", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reachedRoots := false
	observed := gitobserve.WithTrace(ctx, func(event gitobserve.Event) {
		if event.Phase == "repository.roots" {
			reachedRoots = true
			cancel()
		}
	})
	if err := p.a.deliverCoordinationMessage(observed, node, records[0]); err != nil || !reachedRoots {
		t.Fatalf("sender did not reach the canceled Git roots witness: reached=%t err=%v", reachedRoots, err)
	}
	retained, err := p.a.sessionCoord.service.RemoteRecords(node)
	if err != nil || len(retained) != 1 || retained[0].Envelope.Hash() != records[0].Envelope.Hash() ||
		retained[0].Transport != "sender-project-unavailable" || retained[0].Attempted || exchanges.Load() != 0 {
		t.Fatalf("canceled proof lost the original unsent handoff: records=%d exchanges=%d err=%v", len(retained), exchanges.Load(), err)
	}
	if err := p.a.maintainCoordinationMessages(t.Context()); err != nil {
		t.Fatal(err)
	}
	coordinationMessageWait(t, p, result.Record, "admitted", "remote-admitted")
	if exchanges.Load() != 1 {
		t.Fatalf("fresh proof did not transmit exactly one HTTPS admission: %d exchanges", exchanges.Load())
	}
}

func TestCoordinationRemoteHandoffSurvivesCanceledRecipientProof(t *testing.T) {
	t.Run("one refusal", func(t *testing.T) { testCoordinationHandoffRecipientProofRetry(t, 1) })
	t.Run("repeated refusal", func(t *testing.T) { testCoordinationHandoffRecipientProofRetry(t, 2) })
}

func testCoordinationHandoffRecipientProofRetry(t *testing.T, cancellations int64) {
	t.Helper()
	var exchanges, admissions, reachedRoots atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationMessagesPath {
			next.ServeHTTP(w, r)
			return
		}
		number := exchanges.Add(1)
		data, err := io.ReadAll(io.LimitReader(r.Body, coordinationMessageExchangeLimit+1))
		if err != nil {
			t.Error("could not read handoff exchange", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var input coordinationMessageExchange
		if err := json.Unmarshal(data, &input); err != nil {
			t.Error("could not decode handoff exchange", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		expected := "status"
		if number%2 == 1 {
			expected = "admit"
		}
		if input.Operation != expected {
			t.Errorf("exchange %d used %s, expected %s", number, input.Operation, expected)
		}
		if input.Operation != "admit" || admissions.Add(1) > cancellations {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		observed := gitobserve.WithTrace(ctx, func(event gitobserve.Event) {
			if event.Phase == "repository.roots" && ctx.Err() == nil {
				reachedRoots.Add(1)
				cancel()
			}
		})
		next.ServeHTTP(w, r.WithContext(observed))
	})
	for _, server := range []*Server{p.a, p.b} {
		server.sessionCoord.cancel()
		<-server.sessionCoord.done
		server.sessionCoord.cancel = nil
	}
	p.messaging(t, true)

	target := p.remote[1].Subject
	operation := plane.Request{ID: "handoff-after-recipient-proof", Action: "message", Target: &target, Kind: "handoff", Text: "Review after recipient repository verification."}
	response := request(p.agent, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
	requireStatus(t, response, http.StatusOK)
	var result plane.Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Transport != "pending" {
		t.Fatal("handoff was not queued", err)
	}
	node, err := p.a.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	records, err := p.a.sessionCoord.service.RemoteRecords(node)
	if err != nil || len(records) != 1 {
		t.Fatal("original handoff is missing from the outbox", err)
	}
	original := records[0].Envelope.Hash()
	if err := p.a.maintainCoordinationMessages(t.Context()); err != nil {
		t.Fatal(err)
	}
	records, err = p.a.sessionCoord.service.RemoteRecords(node)
	if err != nil || len(records) != 1 || records[0].Envelope.Hash() != original || !records[0].Attempted ||
		records[0].Admitted || records[0].Transport != "recipient-project-unavailable" || reachedRoots.Load() != 1 || exchanges.Load() != 1 {
		t.Fatalf("canceled recipient proof did not retain the original handoff: records=%d roots=%d exchanges=%d err=%v", len(records), reachedRoots.Load(), exchanges.Load(), err)
	}
	// The background workers are stopped for this test. Drive each maintenance
	// pass here so a second temporary refusal does not strand the test outbox.
	deadline := time.Now().Add(15 * time.Second)
	for {
		if err := p.a.maintainCoordinationMessages(t.Context()); err != nil {
			t.Fatal(err)
		}
		records, err = p.a.sessionCoord.service.RemoteRecords(node)
		if err != nil || len(records) != 1 || records[0].Envelope.Hash() != original {
			t.Fatalf("retry changed the original handoff: records=%d err=%v", len(records), err)
		}
		if records[0].Admitted && records[0].Transport == "remote-admitted" {
			break
		}
		if records[0].Transport != "recipient-project-unavailable" || time.Now().After(deadline) {
			t.Fatalf("handoff remained %s after %d exchanges", records[0].Transport, exchanges.Load())
		}
		time.Sleep(30 * time.Millisecond)
	}
	if reachedRoots.Load() != cancellations || exchanges.Load() < 2*cancellations+1 ||
		exchanges.Load() != 2*admissions.Load()-1 {
		t.Fatalf("unexpected retry exchange counts: admissions=%d exchanges=%d cancellations=%d", admissions.Load(), exchanges.Load(), reachedRoots.Load())
	}
}

func TestCoordinationRemoteMessagePermissionsAndRevocation(t *testing.T) {
	p := peerPair(t)
	// Quiesce the isolated source before establishing fresh snapshots. Canceling
	// an in-flight background fetch later can correctly mark its cache stale,
	// which is unrelated to the outgoing-revocation assertion below.
	p.a.sessionCoord.cancel()
	<-p.a.sessionCoord.done
	p.a.sessionCoord.cancel = nil
	p.mapOwner(t, "owner")
	p.share(t, true)
	p.refresh(t)
	target := p.remote[0].Subject
	operation := plane.Request{ID: "summary-only-denial", Action: "message", Target: &target, Kind: "message", Text: "Review"}
	denied := request(p.agent, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
	requireStatus(t, denied, 200)
	if !strings.Contains(denied.Body.String(), "peer-unavailable") {
		t.Fatal("summary grant gained mutation authority", denied.Body.String())
	}
	p.messaging(t, true)
	// A denied intent stays denied after permission is subsequently enabled.
	repeat := request(p.agent, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
	if repeat.Body.String() != denied.Body.String() {
		t.Fatal("permission upgraded a frozen denial")
	}
	operation.ID = "revoked-before-dispatch"
	response := request(p.agent, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
	requireStatus(t, response, 200)
	var result plane.Result
	_ = json.Unmarshal(response.Body.Bytes(), &result)
	if result.Transport != "pending" {
		t.Fatal(result)
	}
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_messages": false}), token(t, p.a, "owner")), 204)
	if err := p.a.maintainCoordinationMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	coordinationMessageWait(t, p, result.Record, "admitted", "authorization-unavailable")
	node, _ := p.b.coordinationNode()
	recipient, err := p.b.sessionCoord.service.AgentView(node, p.remote[0].Capability, mustCoordinationInputs(t, p.b, node), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range recipient.Inbox {
		if message.ID == result.Record {
			t.Fatal("revoked outgoing authority delivered")
		}
	}
	// Message endpoint rejects a summary-only credential, before any inbox transition.
	p.share(t, false)
	wire := plane.WireMessage{}
	requireStatus(t, request(p.bh, "POST", coordinationMessagesPath, directoryJSON(coordinationMessageExchange{"admit", wire}), p.secret), 403)
}

func TestCoordinationRemoteMessageRouteDoesNotReadLedger(t *testing.T) {
	p := peerPair(t)
	p.a.sessionCoord.cancel()
	<-p.a.sessionCoord.done
	p.a.sessionCoord.cancel = nil
	p.messaging(t, true)
	sender, recipient := p.access[0].Subject, p.remote[0].Subject
	snapshots, err := p.a.coordinationSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	inputs := p.a.coordinationInputs(sender.Node, snapshots)
	service := p.a.sessionCoord.service
	policy := service.Policy
	defer func() { service.Policy = policy }()
	service.Policy = func() bool {
		t.Error("remote message routing consulted the local task or work ledger")
		return false
	}
	if route := p.a.coordinationMessageRoute(t.Context(), 0, sender, recipient, inputs); route == nil {
		t.Fatal("expected the verified recipient route from the cached snapshot")
	}
	for i := range inputs {
		if inputs[i].Ref == sender {
			inputs[i].Project = nil
		}
	}
	if route := p.a.coordinationMessageRoute(t.Context(), 0, sender, recipient, inputs); route != nil {
		t.Fatal("sender without a verified project acquired a route")
	}
}

func TestCoordinationRemoteMessageRequiresTargetInCurrentPeerSnapshot(t *testing.T) {
	p := peerPair(t)
	// Drive both sides explicitly so the cached snapshot matches each control.
	for _, server := range []*Server{p.a, p.b} {
		server.sessionCoord.cancel()
		<-server.sessionCoord.done
		server.sessionCoord.cancel = nil
	}
	target := p.remote[1].Subject
	snapshots, err := p.b.coordinationSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	var gitLink string
	for _, snapshot := range snapshots {
		if snapshot.ID == target.Session {
			gitLink = filepath.Join(snapshot.ExecCwd, ".git")
			break
		}
	}
	if gitLink == "" {
		t.Fatal("missing recipient worktree")
	}
	link, err := os.ReadFile(gitLink)
	if err != nil {
		t.Fatal(err)
	}
	restoreLink := func() {
		if err := os.WriteFile(gitLink, link, 0600); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(restoreLink)
	// A broken gitdir stops Git from falling back to the enclosing repository.
	if err := os.WriteFile(gitLink, []byte("gitdir: ./unavailable-worktree-gitdir\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p.messaging(t, true)
	view := p.view(t, 0)
	if len(view.Peers) != 1 || view.Peers[0].State != "current" || view.Peers[0].Snapshot == nil ||
		len(view.Peers[0].Snapshot.Members) != 1 || view.Peers[0].Snapshot.Members[0].Ref != p.remote[0].Subject {
		t.Fatal("expected an authorized current snapshot containing only the other recipient")
	}
	send := func(id string) plane.Result {
		t.Helper()
		operation := plane.Request{ID: id, Action: "message", Target: &target, Kind: "handoff", Text: "Review after peer verification."}
		response := request(p.agent, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
		requireStatus(t, response, 200)
		var result plane.Result
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if denied := send("missing-recipient"); denied.Status != "peer-unavailable" || denied.Record != "" {
		t.Fatal("a missing recipient acquired a route")
	}
	restoreLink()
	p.refresh(t)
	if queued := send("verified-recipient"); queued.Transport != "pending" || queued.Record == "" {
		t.Fatal("a fresh verified recipient did not acquire a route")
	}
}

func TestCoordinationRemoteMessageIgnoresOlderUnavailableSnapshot(t *testing.T) {
	var delay, unavailable atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == coordinationSnapshotPath {
			if delay.CompareAndSwap(true, false) {
				close(started)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if unavailable.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
	// Drive both refreshes explicitly so their completion order is controlled.
	p.a.sessionCoord.cancel()
	<-p.a.sessionCoord.done
	p.a.sessionCoord.cancel = nil
	p.messaging(t, true)
	node, err := p.a.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	snapshots, err := p.a.coordinationSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	inputs := p.a.coordinationInputs(node, snapshots)
	refresh := func() error { return p.a.refreshCoordinationPeers(t.Context(), inputs) }
	done := make(chan error, 1)
	delay.Store(true)
	go func() { done <- refresh() }()
	select {
	case <-started:
	case <-time.After(coordinationPeerRequestTimeout):
		t.Fatal("older refresh did not reach the peer")
	}
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	once.Do(func() { close(release) })
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(coordinationPeerRequestTimeout):
		t.Fatal("older refresh did not finish")
	}
	target := p.remote[1].Subject
	send := func(id string) plane.Result {
		t.Helper()
		operation := plane.Request{ID: id, Action: "message", Target: &target, Kind: "handoff", Text: "Review the current peer snapshot."}
		response := request(p.agent, "POST", "/act", directoryJSON(operation), p.access[0].Capability)
		requireStatus(t, response, http.StatusOK)
		var result plane.Result
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := send("handoff-after-older-fetch"); result.Transport != "pending" || result.Record == "" {
		t.Fatalf("older transient failure blocked the newer route: %s", result.Status)
	}
	unavailable.Store(true)
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	if result := send("handoff-after-newer-fetch"); result.Status != "peer-unavailable" || result.Record != "" {
		t.Fatalf("newer transient failure left a usable route: %s", result.Status)
	}
}

func TestCoordinationMessageRevocationDuringStatusPreventsAdmission(t *testing.T) {
	var delayed atomic.Bool
	var admits atomic.Int64
	statusReady, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == coordinationMessagesPath {
			var body coordinationMessageExchange
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			data, _ := json.Marshal(body)
			r.Body = io.NopCloser(bytes.NewReader(data))
			if body.Operation == "admit" {
				admits.Add(1)
			}
			if body.Operation == "status" && delayed.CompareAndSwap(false, true) {
				captured := httptest.NewRecorder()
				next.ServeHTTP(captured, r)
				var receipt plane.RemoteReceipt
				if captured.Code != 200 || json.Unmarshal(captured.Body.Bytes(), &receipt) != nil || receipt.State != "absent" {
					t.Error("status did not prove authenticated absence")
				}
				close(statusReady)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				for name, values := range captured.Header() {
					w.Header()[name] = values
				}
				w.WriteHeader(captured.Code)
				_, _ = w.Write(captured.Body.Bytes())
				return
			}
		}
		next.ServeHTTP(w, r)
	})
	// Own dispatch deterministically; the receiver and its real TLS API stay live.
	p.a.sessionCoord.cancel()
	<-p.a.sessionCoord.done
	p.a.sessionCoord.cancel = nil
	p.messaging(t, true)
	target := p.remote[0].Subject
	response := request(p.agent, "POST", "/act", directoryJSON(plane.Request{ID: "revoke-during-status", Action: "message", Target: &target, Kind: "handoff", Text: "Review after permission check"}), p.access[0].Capability)
	requireStatus(t, response, 200)
	var result plane.Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Transport != "pending" {
		t.Fatal("message was not queued", err)
	}
	node, _ := p.a.coordinationNode()
	// Simulate interruption after the durable attempted marker, before sending.
	if allowed, err := p.a.sessionCoord.service.BeginRemoteAttempt(node, result.Record, mustCoordinationInputs(t, p.a, node)); err != nil || !allowed {
		t.Fatal("could not retain the uncertainty boundary", err)
	}
	records, err := p.a.sessionCoord.service.RemoteRecords(node)
	if err != nil || len(records) != 1 || !records[0].Attempted {
		t.Fatal("attempt marker was not durable", err)
	}
	done := make(chan error, 1)
	go func() { done <- p.a.deliverCoordinationMessage(context.Background(), node, records[0]) }()
	select {
	case <-statusReady:
	case <-time.After(3 * time.Second):
		t.Fatal("status query did not arrive")
	}
	setOutgoing := func(enabled bool) {
		t.Helper()
		requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_messages": enabled}), token(t, p.a, "owner")), 204)
	}
	setOutgoing(false)
	once.Do(func() { close(release) })
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("status recovery did not finish")
	}
	if admits.Load() != 0 {
		t.Fatal("a new admission was transmitted after outgoing permission was removed")
	}
	coordinationMessageWait(t, p, result.Record, "admitted", "authorization-unavailable")
	setOutgoing(true)
	if err := p.a.maintainCoordinationMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	coordinationMessageWait(t, p, result.Record, "admitted", "remote-admitted")
	if admits.Load() != 1 {
		t.Fatal("restored permission did not deliver exactly one admission")
	}
}

func TestCoordinationRemoteMessagePreservesValidEscapedText(t *testing.T) {
	p := peerPair(t)
	p.a.sessionCoord.cancel()
	<-p.a.sessionCoord.done
	p.a.sessionCoord.cancel = nil
	p.messaging(t, true)
	target, _ := json.Marshal(p.remote[0].Subject)
	text := strings.Repeat("<", 8192)
	// Raw JSON is a supported ordinary CLI input. It fits the agent API limit,
	// but JSON's HTML escaping expands the later wire envelope substantially.
	body := `{"request_id":"escaped-remote-message","action":"message","kind":"message","target":` + string(target) + `,"text":"` + text + `"}`
	response := request(p.agent, "POST", "/act", body, p.access[0].Capability)
	requireStatus(t, response, 200)
	var result plane.Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Transport != "pending" {
		t.Fatal("valid raw message was not queued", err)
	}
	if err := p.a.maintainCoordinationMessages(context.Background()); err != nil {
		t.Fatal(err)
	}
	node, _ := p.a.coordinationNode()
	records, err := p.a.sessionCoord.service.RemoteRecords(node)
	if err != nil || len(records) != 1 || !records[0].Admitted {
		t.Fatal("valid escaped message was not admitted remotely", err)
	}
	viewResponse := request(p.b.CoordinationAgentHandler(), "GET", "/view", "", p.remote[0].Capability)
	requireStatus(t, viewResponse, 200)
	var view plane.View
	if err := json.Unmarshal(viewResponse.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, message := range view.Inbox {
		if message.ID == result.Record {
			count++
			if message.Text != text {
				t.Fatal("wire encoding changed the message text")
			}
		}
	}
	if count != 1 {
		t.Fatal("expected exactly one complete escaped message in the recipient inbox")
	}
	oversized := strings.Replace(body, "escaped-remote-message", "oversized-remote-message", 1)
	oversized = strings.Replace(oversized, text, text+"<", 1)
	requireStatus(t, request(p.agent, "POST", "/act", oversized, p.access[0].Capability), 400)
}
func mustCoordinationInputs(t *testing.T, s *Server, node string) []plane.MemberInput {
	t.Helper()
	snapshots, err := s.coordinationSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	return s.coordinationInputs(node, snapshots)
}

func TestCoordinationRemoteMessageThroughScopedMCP(t *testing.T) {
	p := peerPair(t)
	p.messaging(t, true)
	file := filepath.Join(t.TempDir(), "access.json")
	if err := coordinationclient.WriteAccess(file, p.access[0]); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_COORDINATION_FILE", file)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", p.access[0].Subject.Session)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	one, two := mcp.NewInMemoryTransports()
	server, err := coordinationmcp.NewServer().Connect(ctx, one, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "remote-message-qualification", Version: "1"}, nil).Connect(ctx, two, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "webmux_coordination_act", Arguments: map[string]any{"request_id": "scoped-mcp-remote-message", "action": "message", "kind": "message", "target": p.remote[0].Subject, "text": "MCP remote inbox task"}})
	if err != nil || result.IsError {
		t.Fatal(result, err)
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var admitted plane.Result
	if json.Unmarshal(data, &admitted) != nil || admitted.Status != "admitted" || admitted.Transport != "pending" {
		t.Fatal(string(data))
	}
	coordinationMessageWait(t, p, admitted.Record, "admitted", "remote-admitted")
}
