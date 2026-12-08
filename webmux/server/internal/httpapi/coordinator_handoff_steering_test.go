package httpapi

import (
	"crypto/tls"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandoffSteeringRequiresTLSScopedPeerAndRejectsProofUploads(t *testing.T) {
	p := peerPair(t)
	body := `{"operation":"observe","task_id":"` + strings.Repeat("a", 64) + `","handoff_id":"fixture-handoff","execution_fence":2,"checkpoint_sha256":"` + strings.Repeat("b", 64) + `"}`
	requireStatus(t, request(p.bh, "POST", coordinationHandoffSteeringPath, body, ""), 401)
	requireStatus(t, request(p.bh, "POST", coordinationHandoffSteeringPath, body, p.secret), 403)
	node, _ := p.a.coordinationNode()
	d, err := p.b.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	d.Grants[0].Coordination = true
	d.Grants[0].CoordinationHandoff = true
	d.Grants[0].SourceNode = node
	d.Grants[0].SourceOwner = "owner"
	federationConfig(t, p.b, d)
	requireStatus(t, request(p.bh, "POST", coordinationHandoffSteeringPath, body, p.secret), 403)
	for _, field := range []string{`"goal":{"status":"active"}`, `"pid":1`, `"receipt":{"outcome":"acknowledged"}`, `"argv":["/foreign/command"]`, `"evidence":"asserted"`} {
		q := strings.TrimSuffix(body, "}") + "," + field + "}"
		req := httptest.NewRequest("POST", "https://peer.test"+coordinationHandoffSteeringPath, strings.NewReader(q))
		req.TLS = &tls.ConnectionState{}
		req.Header.Set("Authorization", "Bearer "+p.secret)
		rec := httptest.NewRecorder()
		p.bh.ServeHTTP(rec, req)
		requireStatus(t, rec, 400)
	}
	claims, err := p.b.sessionCoord.service.ManagedExecutions("owner")
	if err != nil || len(claims) != 0 {
		t.Fatal("invalid steering created a worker", err)
	}
}
func TestHandoffSteeringCommandsArePurposeBound(t *testing.T) {
	q := handoffSteeringRequest{Operation: "observe", Task: strings.Repeat("a", 64), Handoff: "move-one", ExecutionFence: 2, Checkpoint: strings.Repeat("b", 64)}
	if !q.valid() {
		t.Fatal("observe identifiers refused")
	}
	q.Instruction = "injected"
	if q.valid() {
		t.Fatal("observation became input channel")
	}
	q.Instruction = ""
	q.Operation = "permit"
	q.Request = "one-request"
	q.Begin = "begin-one"
	q.ControlFence = 3
	if !q.valid() {
		t.Fatal("permit identifiers refused")
	}
	q.Instruction = "unbound input"
	if q.valid() {
		t.Fatal("permit accepted instructions")
	}
	q.Instruction = ""
	q.Operation = "admit"
	q.Action = "steer"
	if q.valid() {
		t.Fatal("admission accepted permit fields")
	}
}
