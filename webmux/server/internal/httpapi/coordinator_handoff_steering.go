package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

const coordinationHandoffSteeringPath = "/api/federation/coordination/handoff-steering"

type handoffSteeringRequest struct {
	Operation      string `json:"operation"`
	Task           string `json:"task_id"`
	Handoff        string `json:"handoff_id"`
	ExecutionFence uint64 `json:"execution_fence"`
	Checkpoint     string `json:"checkpoint_sha256"`
	Request        string `json:"request_id,omitempty"`
	Action         string `json:"action,omitempty"`
	Instruction    string `json:"instruction,omitempty"`
	ResumeBinding  string `json:"resume_binding,omitempty"`
	ControlFence   uint64 `json:"control_fence,omitempty"`
	Begin          string `json:"begin_request,omitempty"`
	Cursor         string `json:"cursor,omitempty"`
}
type handoffSteeringReply struct {
	Status      string                          `json:"status"`
	Task        *plane.CoordinatorTask          `json:"task,omitempty"`
	Observation *plane.HandoffNativeObservation `json:"observation,omitempty"`
	Readback    *nativeSteeringReadback         `json:"readback,omitempty"`
}

func steeringRequest(task plane.CoordinatorTask, operation string) handoffSteeringRequest {
	return handoffSteeringRequest{Operation: operation, Task: task.ID, Handoff: task.Handoff.ID, ExecutionFence: task.Handoff.Fence, Checkpoint: task.Handoff.Checkpoint}
}
func (q handoffSteeringRequest) valid() bool {
	if !validNodeHex(q.Task, 32) || q.Handoff == "" || len(q.Handoff) > 128 || q.ExecutionFence == 0 || !validNodeHex(q.Checkpoint, 32) || len(q.Cursor) > 4096 {
		return false
	}
	if q.Operation == "observe" {
		return q.Request == "" && q.Action == "" && q.Instruction == "" && q.ResumeBinding == "" && q.ControlFence == 0 && q.Begin == "" && q.Cursor == ""
	}
	if len(q.Request) < 8 || len(q.Request) > 96 || strings.ContainsAny(q.Request, "\x00\r\n") {
		return false
	}
	switch q.Operation {
	case "admit":
		return (q.Action == "steer" || q.Action == "resume_goal") && utf8.ValidString(q.Instruction) && strings.TrimSpace(q.Instruction) != "" && len(q.Instruction) <= 4096 && !strings.ContainsAny(q.Instruction, "\x00\x1b") && q.ControlFence == 0 && q.Begin == "" && q.Cursor == "" && ((q.Action == "steer" && q.ResumeBinding == "") || (q.Action == "resume_goal" && validNodeHex(q.ResumeBinding, 32)))
	case "permit":
		return q.Action == "" && q.Instruction == "" && q.ResumeBinding == "" && q.ControlFence > 0 && q.Begin != "" && len(q.Begin) <= 128 && q.Cursor == ""
	case "reconcile", "receipt":
		return q.Action == "" && q.Instruction == "" && q.ResumeBinding == "" && q.ControlFence == 0 && q.Begin == "" && (q.Operation == "receipt" || q.Cursor == "")
	}
	return false
}
func (q handoffSteeringRequest) matches(task plane.CoordinatorTask) bool {
	return task.ValidHandoffFence() && task.ID == q.Task && task.Handoff.ID == q.Handoff && task.Handoff.Fence == q.ExecutionFence && task.Handoff.Checkpoint == q.Checkpoint
}

func (s *Server) handoffSteeringPeer(ctx context.Context, owner string, route plane.HandoffSourceRoute, q handoffSteeringRequest) (handoffSteeringReply, error) {
	var out handoffSteeringReply
	if !q.valid() {
		return out, plane.ErrInvalid
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return out, err
	}
	response, close, err := s.requestMigrationPeerBody(ctx, owner, route, coordinationHandoffSteeringPath, raw, 8*time.Second)
	if err != nil {
		return out, err
	}
	defer close()
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 128<<10+1))
	if err != nil || len(data) > 128<<10 {
		return out, errPeerHandoffScope
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF {
		return handoffSteeringReply{}, errPeerHandoffScope
	}
	return out, nil
}

// Commands contain identifiers/instructions only. Native identity, receipts and
// turn evidence are independently pulled from the authenticated execution host.
func (s *Server) exchangeHandoffSteering(w http.ResponseWriter, r *http.Request, owner string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.requireCoordinator(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	grant, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || serverGrantKind(grant) != "server" || r.TLS == nil || !grant.Coordination || !grant.CoordinationHandoff || !plane.ValidSenderScope(grant.SourceNode, grant.SourceOwner) || !s.migrationOwnerAuthorized(owner) {
		writeError(w, 403, "This HTTPS grant does not permit migration steering")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var q handoffSteeringRequest
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if r.URL.RawQuery != "" || d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || !q.valid() {
		writeError(w, 400, "Expected a bounded migration steering command")
		return
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	current := func() error {
		g, valid := s.federationGrant(r)
		if !valid || g != grant || ctx.Err() != nil || !s.migrationOwnerAuthorized(owner) {
			return plane.ErrUnauthorized
		}
		return nil
	}
	var reply handoffSteeringReply
	if q.Operation == "observe" || q.Operation == "receipt" {
		rows, e := s.sessionCoord.service.DestinationHandoffs(owner)
		err = e
		found := false
		for _, row := range rows {
			if !q.matches(row.Source) {
				continue
			}
			found = true
			if row.Source.Authority != grant.SourceNode || row.Source.Owner != grant.SourceOwner {
				err = plane.ErrUnauthorized
				break
			}
			policy, e := handoffpolicy.Load(s.store, owner)
			if e != nil || !policy.Allows(row.Launch.SourceRoute.Peer, true) {
				err = handoffpolicy.ErrDenied
				break
			}
			fresh := func() error {
				if current() != nil {
					return plane.ErrUnauthorized
				}
				p, e := handoffpolicy.Load(s.store, owner)
				if e != nil || p.Revision != policy.Revision || !p.Allows(row.Launch.SourceRoute.Peer, true) {
					return handoffpolicy.ErrDenied
				}
				return nil
			}
			if q.Operation == "observe" {
				var o plane.HandoffNativeObservation
				o, err = s.observeHandoffSteeringNative(ctx, owner, row, fresh)
				reply.Observation = &o
			} else {
				var receipt nativeSteeringReadback
				receipt, err = s.readHandoffSteeringReceipt(ctx, owner, row, q, fresh)
				reply.Readback = &receipt
			}
			break
		}
		if !found && err == nil {
			err = plane.ErrTaskConflict
		}
	} else {
		var task plane.CoordinatorTask
		node, e := s.coordinationNode()
		err = e
		if err == nil {
			task, err = s.sessionCoord.service.NativeHandoffTask(node, owner, q.Task)
		}
		if err == nil && (!q.matches(task) || task.Handoff.DestinationRoute.Node != grant.SourceNode || task.Handoff.DestinationRoute.Owner != grant.SourceOwner) {
			err = plane.ErrUnauthorized
		}
		var policy handoffpolicy.View
		if err == nil {
			policy, err = handoffpolicy.Load(s.store, owner)
			if err == nil && !policy.Allows(task.Handoff.DestinationRoute.Peer, false) {
				err = handoffpolicy.ErrDenied
			}
		}
		if err == nil {
			fresh := func() error {
				if current() != nil {
					return plane.ErrUnauthorized
				}
				p, e := handoffpolicy.Load(s.store, owner)
				if e != nil || p.Revision != policy.Revision || !p.Allows(task.Handoff.DestinationRoute.Peer, false) {
					return handoffpolicy.ErrDenied
				}
				return nil
			}
			switch q.Operation {
			case "admit":
				reply, err = s.admitHandoffSteering(ctx, owner, task, q, grant, fresh)
			case "permit":
				reply, err = s.checkHandoffSteeringPermit(owner, task, q, fresh)
			case "reconcile":
				reply, err = s.reconcileHandoffSteering(ctx, owner, task, q.Request, fresh)
			}
		}
	}
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	if current() != nil {
		writeError(w, 401, "Migration steering grant changed")
		return
	}
	writeJSON(w, 200, reply)
}

func (s *Server) admitHandoffSteering(ctx context.Context, owner string, task plane.CoordinatorTask, q handoffSteeringRequest, grant serverGrant, current func() error) (handoffSteeringReply, error) {
	var empty handoffSteeringReply
	if task.Handoff.State != "destination-running" || current() != nil || ctx.Err() != nil {
		return empty, plane.ErrTaskConflict
	}
	text := "WebMux independent evaluator: " + q.Instruction
	digest := evaluatorDigest(text)
	if q.Action == "resume_goal" {
		digest = q.ResumeBinding
		p, e := s.loadEvaluatorConfiguration()
		if e != nil || !p.ResumePausedGoals {
			return empty, plane.ErrUnauthorized
		}
	}
	_, prior, err := s.sessionCoord.service.NativeTaskRecord(task.Authority, owner, task.Project, task.Spec, q.Request)
	if err != nil {
		return empty, err
	}
	if prior != nil {
		if prior.Action != q.Action || prior.InputDigest != digest || prior.Target != task.Custodian {
			return empty, plane.ErrTaskConflict
		}
		if prior.State != "admitted" {
			return handoffSteeringReply{Status: "dispatch-" + prior.State, Task: &task}, nil
		}
	}
	if prior == nil && task.Pending != nil {
		return handoffSteeringReply{Status: "dispatch-busy", Task: &task}, nil
	}
	observed, err := s.handoffSteeringPeer(ctx, owner, task.Handoff.DestinationRoute, steeringRequest(task, "observe"))
	if err != nil || observed.Observation == nil {
		return empty, errPeerHandoffScope
	}
	o := *observed.Observation
	if !o.ValidFor(task) || q.Action == "steer" && !o.CanSteer() || q.Action == "resume_goal" && (!o.CanResumeGoal() || o.Goal.Digest() != q.ResumeBinding) {
		return empty, plane.ErrTaskConflict
	}
	holder := plane.SteeringHolder{Node: grant.SourceNode, Instance: evaluatorDigest("handoff-reviewer\n" + grant.ID + "\n" + grant.SourceNode + "\n" + grant.SourceOwner)}
	command := func(id, action string) plane.TaskCommand {
		c := plane.TaskCommand{ID: id, Action: action, Task: task.ID, Project: task.Project, Revision: task.Revision, Holder: holder}
		if task.Lease != nil {
			c.Lease = task.Lease.ID
			c.Fence = task.Lease.Fence
		}
		return c
	}
	execute := func(c plane.TaskCommand) (plane.TaskResult, error) {
		if current() != nil {
			return plane.TaskResult{}, plane.ErrUnauthorized
		}
		result, e := s.sessionCoord.service.ExecuteHandoffSteering(task.Authority, owner, o, c)
		if e == nil {
			task = result.Task
		}
		return result, e
	}
	if task.Lease == nil || task.Lease.Holder != holder || !time.Now().Before(task.Lease.Expires) {
		c := command(fmt.Sprintf("%s-lease-%d", q.Request, task.Fence), "acquire")
		c.Lease = ""
		c.Fence = 0
		c.Seconds = 120
		if _, err = execute(c); err != nil {
			return empty, err
		}
	}
	if prior == nil {
		c := command(q.Request+"-prepare", "prepare")
		c.Dispatch = &plane.TaskDispatch{ID: q.Request, Action: q.Action, Target: task.Custodian, InputDigest: digest, NativeTurn: o.Goal.PausedTurnID}
		if q.Action == "resume_goal" {
			c.Dispatch.NativeTurn = ""
			c.Dispatch.GoalResume = &o.Goal
		}
		if _, err = execute(c); err != nil {
			return empty, err
		}
	}
	c := command(q.Request+"-begin", "begin-dispatch")
	c.Record = q.Request
	result, err := execute(c)
	if err != nil {
		return empty, err
	}
	return handoffSteeringReply{Status: result.Status, Task: &task}, nil
}
func (s *Server) checkHandoffSteeringPermit(owner string, task plane.CoordinatorTask, q handoffSteeringRequest, current func() error) (handoffSteeringReply, error) {
	var empty handoffSteeringReply
	if current() != nil || task.Pending == nil || task.Lease == nil || task.Pending.ID != q.Request || task.Pending.BeginRequest != q.Begin || task.Pending.Fence != q.ControlFence {
		return empty, plane.ErrTaskConflict
	}
	c := plane.TaskCommand{ID: q.Begin, Action: "begin-dispatch", Task: task.ID, Project: task.Project, Revision: task.Revision, Holder: task.Lease.Holder, Lease: task.Lease.ID, Fence: q.ControlFence, Record: q.Request}
	if _, err := s.sessionCoord.service.CheckTaskDispatch(task.Authority, owner, task.ID, c); err != nil {
		return empty, err
	}
	return handoffSteeringReply{Status: "permit-current", Task: &task}, nil
}
func (s *Server) reconcileHandoffSteering(ctx context.Context, owner string, task plane.CoordinatorTask, request string, current func() error) (handoffSteeringReply, error) {
	var empty handoffSteeringReply
	_, d, err := s.sessionCoord.service.NativeTaskRecord(task.Authority, owner, task.Project, task.Spec, request)
	if err != nil || d == nil {
		return empty, plane.ErrTaskConflict
	}
	if d.State != "uncertain" {
		return handoffSteeringReply{Status: "dispatch-" + d.State, Task: &task}, nil
	}
	cursor, err := s.sessionCoord.service.TaskReadbackCursor(task.Authority, owner, task.ID, d.ID)
	if err != nil {
		return empty, err
	}
	for page := 0; page < 4; page++ {
		q := steeringRequest(task, "receipt")
		q.Request = request
		q.Cursor = cursor
		reply, e := s.handoffSteeringPeer(ctx, owner, task.Handoff.DestinationRoute, q)
		if e != nil {
			return empty, e
		}
		if reply.Readback == nil {
			return empty, errPeerHandoffScope
		}
		rb := *reply.Readback
		r := rb.Receipt
		matched := r.ClientID == d.ID && r.Digest == d.InputDigest
		state := ""
		if matched && (r.Outcome == "native_rejected" || r.Outcome == "not_attempted") {
			state = "failed"
		}
		if matched && d.Action == "steer" && r.Outcome == "acknowledged" && r.Turn == d.NativeTurn && rb.MessageID != "" {
			state = "acknowledged"
		}
		if matched && d.Action == "resume_goal" && (r.Outcome == "acknowledged" || r.Outcome == "postcondition_observed") && matchingGoalResumeReceipt(r, *d) {
			state = "acknowledged"
		}
		if state != "" {
			if current() != nil {
				return empty, plane.ErrUnauthorized
			}
			operation := rb.MessageID
			if operation == "" {
				operation = d.ID
			}
			c := task.Handoff.Continuation.Goal
			task, err = s.sessionCoord.service.RecordTaskNativeReceipt(task.Authority, owner, task.ID, plane.TaskNativeReceipt{Dispatch: d.ID, Target: d.Target, InputDigest: d.InputDigest, NativeTurn: d.NativeTurn, Operation: operation, NativeSession: c.ThreadID, NativeTask: c.GoalID, NativeRevision: c.Revision, State: state, EvidenceDigest: evaluatorDigest(nativeTaskJSON(rb))})
			if err != nil {
				return empty, err
			}
			if state == "acknowledged" {
				if engine, e := s.evaluatorForUnderEffectGate(owner); e == nil {
					if d.Action == "resume_goal" {
						_ = engine.RecordGoalResumePostcondition("codex:"+c.ThreadID, task.ID, d.ID, c.GoalID, d.Fence)
					} else {
						_ = engine.RecordNativeReceipt("codex:"+c.ThreadID, task.ID, d.ID, d.NativeTurn, d.Fence)
					}
				}
			}
			return handoffSteeringReply{Status: "dispatch-" + state, Task: &task}, nil
		}
		next := ""
		if rb.Next != nil {
			next = *rb.Next
		}
		if err = s.sessionCoord.service.AdvanceTaskReadback(task.Authority, owner, task.ID, d.ID, cursor, next); err != nil {
			return empty, err
		}
		cursor = next
		if next == "" {
			break
		}
	}
	return handoffSteeringReply{Status: "dispatch-uncertain", Task: &task}, nil
}
