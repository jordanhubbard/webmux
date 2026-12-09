//go:build unix

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

type codexCatalogAdapter struct {
	client  *native.Client
	catalog *native.AuthorizedCatalog
}

func openCodexCatalog(ctx context.Context, p codexRuntimeProfile) (codexCatalog, error) {
	if p.NativeUID == nil || *p.NativeUID != uint32(os.Geteuid()) {
		return nil, errCodexUnavailable
	}
	sources := make([]native.ReservationSource, 0, len(p.Reservations))
	for _, source := range p.Reservations {
		sources = append(sources, native.ReservationSource{Path: source.Path, ApplicationID: source.ApplicationID, Contract: source.Contract})
	}
	dial := native.Dial
	if p.AllowMessages || p.AllowCreate {
		dial = native.DialForOwnerReviews
	}
	client, err := dial(ctx, p.SocketPath)
	if err != nil {
		return nil, err
	}
	catalog, err := native.NewAuthorizedCatalog(client, native.Enrollment{WebMuxOwner: p.WebMuxOwner, NativeUID: *p.NativeUID, Reservations: sources})
	if err != nil {
		client.Close()
		return nil, err
	}
	return &codexCatalogAdapter{client, catalog}, nil
}
func (c *codexCatalogAdapter) Current() error { return c.catalog.Current() }
func (c *codexCatalogAdapter) Close() error   { return c.client.Close() }
func (c *codexCatalogAdapter) Check(owner string, assert func() error) (string, error) {
	return c.catalog.Check(owner, assert)
}
func projectCodexThread(t native.Thread) codexNativeThread {
	name := ""
	if t.Name != nil {
		name = *t.Name
	}
	return codexNativeThread{ID: t.ID, Name: name, Cwd: t.Cwd, CreatedAt: t.CreatedAt}
}
func (c *codexCatalogAdapter) List(ctx context.Context, owner, cursor string, assert func() error) (codexNativePage, error) {
	page, err := c.catalog.List(ctx, owner, cursor, assert)
	if err != nil {
		return codexNativePage{}, err
	}
	rows := []codexNativeThread{}
	for _, thread := range page.Data {
		rows = append(rows, projectCodexThread(thread))
	}
	return codexNativePage{Threads: rows, NextCursor: page.NextCursor, ReservationRevision: page.ReservationRevision, ObservedAtMS: page.ObservedAtMS}, nil
}
func (c *codexCatalogAdapter) Read(ctx context.Context, owner, id string, assert func() error) (codexNativeThread, string, error) {
	thread, revision, err := c.catalog.ReadThread(ctx, owner, id, assert)
	if err != nil {
		return codexNativeThread{}, "", err
	}
	row := projectCodexThread(thread)
	row.ObservedStatus = thread.ObservedStatus()
	return row, revision, nil
}

func (c *codexCatalogAdapter) Queue(ctx context.Context, owner string, t codexNativeThread, clientID, text string, assert func() error) error {
	_, err := c.QueueObserved(ctx, owner, t, clientID, text, assert)
	return err
}
func (c *codexCatalogAdapter) QueueObserved(ctx context.Context, owner string, t codexNativeThread, clientID, text string, assert func() error) (codexMessageObservation, error) {
	q, err := c.catalog.QueueMessage(ctx, owner, native.Thread{ID: t.ID, Cwd: t.Cwd, CreatedAt: t.CreatedAt}, clientID, text, assert)
	if errors.Is(err, native.ErrNotDispatched) {
		err = errCodexNotDispatched
	}
	return codexMessageObservation{AttachmentOutcome: q.AttachmentOutcome, AttachmentNativeCode: q.AttachmentNativeCode, StartOutcome: q.StartOutcome, StartNativeCode: q.StartNativeCode, StartedTurnID: q.StartedTurnID}, err
}
func (c *codexCatalogAdapter) Evidence(ctx context.Context, owner, id, cursor string, assert func() error) ([]codexQueueEvidence, *string, error) {
	_, revision, err := c.catalog.ReadThread(ctx, owner, id, assert)
	if err != nil {
		return nil, nil, err
	}
	guard := func() error {
		fresh, err := c.catalog.Check(owner, assert)
		if err != nil || fresh != revision {
			return errCodexUnavailable
		}
		return nil
	}
	page, err := c.client.QueueEvidence(ctx, id, cursor, guard)
	if err != nil {
		return nil, nil, err
	}
	result := []codexQueueEvidence{}
	for _, item := range page.Data {
		result = append(result, codexQueueEvidence{ClientMessageID: item.ClientMessageID, TextSHA256: item.TextSHA256})
	}
	return result, page.NextCursor, nil
}

func (c *codexCatalogAdapter) Inventory(ctx context.Context, owner string, assert func() error) (codexNativeInventory, error) {
	snapshot, err := c.catalog.Inventory(ctx, owner, assert)
	if errors.Is(err, native.ErrInventoryChanged) {
		return codexNativeInventory{}, errCodexInventoryChanged
	}
	if err != nil {
		return codexNativeInventory{}, err
	}
	pages := make([][]codexNativeThread, 0, len(snapshot.Pages))
	for _, page := range snapshot.Pages {
		values := []codexNativeThread{}
		for _, thread := range page {
			values = append(values, projectCodexThread(thread))
		}
		pages = append(pages, values)
	}
	return codexNativeInventory{Partial: snapshot.Partial, Pages: pages, Membership: snapshot.Membership, ReservationRevision: snapshot.ReservationRevision, ObservedAtMS: snapshot.ObservedAtMS}, nil
}

func projectCodexReview(q native.NativeReview) codexNativeReview {
	return codexNativeReview{ID: q.ID, ThreadID: q.ThreadID, Method: q.Method, Params: q.Params, TerminalOnly: q.TerminalOnly,
		ResponseAttempted: q.ResponseAttempted, ResponseSubmitted: q.ResponseSubmitted, NativeResolved: q.NativeResolved}
}
func (c *codexCatalogAdapter) PendingReviews(ctx context.Context, owner, thread string, assert func() error) ([]codexNativeReview, error) {
	rows, err := c.catalog.PendingReviews(ctx, owner, thread, assert)
	if err != nil {
		return nil, err
	}
	result := make([]codexNativeReview, 0, len(rows))
	for _, q := range rows {
		result = append(result, projectCodexReview(q))
	}
	return result, nil
}
func (c *codexCatalogAdapter) RespondReview(ctx context.Context, owner, thread, id string, result json.RawMessage, assert func() error) (codexNativeReview, error) {
	q, err := c.catalog.RespondReview(ctx, owner, thread, id, result, assert)
	if errors.Is(err, native.ErrReviewConflict) {
		err = errNativeReviewConflict
	}
	if errors.Is(err, native.ErrReviewUnsupported) {
		err = errNativeReviewUnsupported
	}
	if errors.Is(err, native.ErrReviewResolved) {
		err = errNativeReviewResolved
	}
	return projectCodexReview(q), err
}

func (c *codexCatalogAdapter) CreateIndependent(ctx context.Context, owner, cwd string, assert func() error) (codexNativeThread, error) {
	t, err := c.catalog.CreateIndependent(ctx, owner, cwd, assert)
	if errors.Is(err, native.ErrCreateAcknowledged) {
		err = errCodexCreateAcknowledged
	}
	if errors.Is(err, native.ErrNotDispatched) {
		err = errCodexNotDispatched
	}
	return projectCodexThread(t), err
}

func (c *codexCatalogAdapter) Items(ctx context.Context, owner string, t codexNativeThread, cursor string, assert func() error) (codexTranscriptPage, error) {
	page, err := c.catalog.Items(ctx, owner, native.Thread{ID: t.ID, Cwd: t.Cwd, CreatedAt: t.CreatedAt}, cursor, assert)
	return codexTranscriptPage{Items: page.Data, NextCursor: page.NextCursor, ScannedItems: page.ScannedItems, OmittedItems: page.OmittedItems}, err
}

func (c *codexCatalogAdapter) Task(ctx context.Context, owner string, expected codexNativeThread, assert func() error) (json.RawMessage, error) {
	task, err := c.catalog.Task(ctx, owner, native.Thread{ID: expected.ID, Cwd: expected.Cwd, CreatedAt: expected.CreatedAt}, assert)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(task)
	return json.RawMessage(raw), err
}

func (c *codexCatalogAdapter) Loaded(ctx context.Context, owner string, assert func() error) (codexNativeInventory, error) {
	snapshot, err := c.catalog.Loaded(ctx, owner, assert)
	if err != nil {
		return codexNativeInventory{}, err
	}
	rows := []codexNativeThread{}
	for _, thread := range snapshot.Data {
		row := projectCodexThread(thread)
		row.ObservedStatus = thread.ObservedStatus()
		rows = append(rows, row)
	}
	return codexNativeInventory{Partial: snapshot.Partial, Pages: [][]codexNativeThread{rows}, ReservationRevision: snapshot.ReservationRevision, ObservedAtMS: snapshot.ObservedAtMS}, nil
}

func (c *codexCatalogAdapter) CoordinatorTask(ctx context.Context, owner string, thread codexNativeThread, assert func() error) (nativeCoordinatorTask, error) {
	snapshot, err := c.catalog.Task(ctx, owner, native.Thread{ID: thread.ID, Cwd: thread.Cwd, CreatedAt: thread.CreatedAt}, assert)
	if err != nil {
		return nativeCoordinatorTask{}, err
	}
	return c.coordinatorTask(snapshot, owner, assert), nil
}
func (c *codexCatalogAdapter) CoordinatorReadback(ctx context.Context, owner string, thread codexNativeThread, assert func() error) (nativeCoordinatorTask, error) {
	snapshot, err := c.catalog.ReceiptContext(ctx, owner, native.Thread{ID: thread.ID, Cwd: thread.Cwd, CreatedAt: thread.CreatedAt}, assert)
	if err != nil {
		return nativeCoordinatorTask{}, err
	}
	return c.coordinatorTask(snapshot, owner, assert), nil
}
func (c *codexCatalogAdapter) coordinatorTask(snapshot native.TaskSnapshot, owner string, assert func() error) nativeCoordinatorTask {
	task := nativeCoordinatorTask{ID: snapshot.TaskID, Revision: snapshot.Revision, Instance: snapshot.NativeInstance, CanSteer: snapshot.CanSteer(), CanResumeGoal: snapshot.CanResumeGoal(), ResumeBinding: snapshot.GoalResumeIntent().Digest(), Scope: fmt.Sprintf("Preserve the original native %s %s in conversation %s and its exact scope revision %s, including all required validation. This record neither starts nor duplicates that job.", snapshot.Kind, snapshot.TaskID, snapshot.ThreadID, snapshot.Revision)}
	task.WorkerBinding = func(ctx context.Context, server, public, invocation, nonce string) (workerbinding.Proof, error) {
		return c.catalog.WorkerBinding(ctx, owner, snapshot, server, public, invocation, nonce, assert)
	}
	task.Metadata, _ = json.Marshal(snapshot)
	task.Goal = snapshot.Kind == "goal" && snapshot.Goal != nil
	task.CompletedGoal = snapshot.CompletedManagedWork()
	task.ObservedAt = snapshot.ObservedAt
	if snapshot.Goal != nil {
		task.GoalStatus = snapshot.Goal.Status
		objective := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' {
				return -1
			}
			return r
		}, snapshot.Goal.Objective)
		label := "Original native goal"
		if len(objective) > 2048 {
			objective = strings.ToValidUTF8(objective[:2048], "")
			label = "Original native goal excerpt (full scope bound by revision)"
		}
		task.Scope += "\n" + label + ":\n" + objective
	}
	if snapshot.Turn != nil {
		task.Turn = snapshot.Turn.ID
	}
	project := func(r native.TaskSteeringReceipt) nativeSteeringReceipt {
		return nativeSteeringReceipt{Outcome: r.Outcome, Turn: r.TurnID, ClientID: r.ClientMessageID, Digest: r.InputSHA256, NativeCode: r.NativeCode}
	}
	task.Steer = func(ctx context.Context, id, text string, permit func() error) (nativeSteeringReceipt, error) {
		guard := func() error {
			if e := assert(); e != nil {
				return e
			}
			if permit == nil || permit() != nil {
				return errCodexNotDispatched
			}
			return nil
		}
		receipt, e := c.catalog.SteerTask(ctx, owner, snapshot, id, text, guard)
		if errors.Is(e, native.ErrNotDispatched) {
			e = errCodexNotDispatched
		}
		return project(receipt), e
	}
	task.PrepareResume = func(id string) (plane.TaskDispatch, error) {
		if !snapshot.CanResumeGoal() {
			return plane.TaskDispatch{}, errCodexNotDispatched
		}
		intent := plane.GoalResumeIntent(snapshot.GoalResumeIntent())
		return plane.TaskDispatch{ID: id, Action: "resume_goal", InputDigest: intent.Digest(), GoalResume: &intent}, nil
	}
	task.Resume = func(ctx context.Context, id string, permit func() error) (nativeSteeringReceipt, error) {
		guard := func() error {
			if e := assert(); e != nil {
				return e
			}
			if permit == nil || permit() != nil {
				return errCodexNotDispatched
			}
			return nil
		}
		r, e := c.catalog.ResumeGoal(ctx, owner, snapshot, guard)
		if errors.Is(e, native.ErrNotDispatched) {
			e = errCodexNotDispatched
		}
		intent := plane.GoalResumeIntent(r.Intent)
		return nativeSteeringReceipt{Outcome: r.Outcome, ClientID: id, Digest: r.InputSHA256, NativeCode: r.NativeCode, GoalResume: &intent}, e
	}
	task.Readback = func(ctx context.Context, dispatch plane.TaskDispatch, cursor string) (nativeSteeringReadback, error) {
		if dispatch.Action == "resume_goal" {
			if dispatch.GoalResume == nil {
				return nativeSteeringReadback{}, errCodexNotDispatched
			}
			r, e := c.catalog.GoalResumeReadback(ctx, owner, snapshot.Thread, native.GoalResumeIntent(*dispatch.GoalResume), assert)
			intent := plane.GoalResumeIntent(r.Intent)
			return nativeSteeringReadback{Receipt: nativeSteeringReceipt{Outcome: r.Outcome, ClientID: dispatch.ID, Digest: r.InputSHA256, GoalResume: &intent}}, e
		}

		id, turn, digest := dispatch.ID, dispatch.NativeTurn, dispatch.InputDigest
		retained := snapshot
		retained.Turn = &native.TaskTurn{ID: turn}
		receipt, e := c.catalog.SteeringReceipt(ctx, owner, retained, id, digest, cursor, assert)
		return nativeSteeringReadback{Receipt: project(receipt.Receipt), MessageID: receipt.NativeMessageID, Next: receipt.NextCursor}, e
	}
	return task
}

func (c *codexCatalogAdapter) ActivityHints() <-chan struct{} { return c.catalog.ActivityHints() }
func (c *codexCatalogAdapter) Activity(ctx context.Context, owner string, assert func() error) (codexActivitySnapshot, error) {
	snapshot, err := c.catalog.Activity(ctx, owner, assert)
	if err != nil {
		return codexActivitySnapshot{}, err
	}
	out := codexActivitySnapshot{ReservationRevision: snapshot.ReservationRevision, Rows: []codexActivityThread{}, Partial: snapshot.Partial, ObservedAtMS: snapshot.ObservedAtMS}
	for _, value := range snapshot.Data {
		thread := projectCodexThread(value.Thread)
		thread.ObservedStatus = value.Thread.ObservedStatus()
		row := codexActivityThread{Thread: thread, Flags: value.Flags, GoalKnown: value.GoalKnown}
		if value.Goal != nil {
			row.Goal = &commonActivityGoal{Status: value.Goal.Status, CreatedAt: value.Goal.CreatedAt}
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}
