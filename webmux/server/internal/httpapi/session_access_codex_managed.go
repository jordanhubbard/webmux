package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"sync"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

// Managed endpoints supplement the normal account daemon. Persistent claims
// survive loss of this map: a missing live binding is unavailable, never an
// invitation to resume the same history through the shared daemon.
type completeCodexCatalog interface {
	codexCatalog
	codexObservedQueue
	codexReviewCatalog
	codexCreateCatalog
	codexTranscriptCatalog
	codexTaskCatalog
	codexLoadedCatalog
	codexTaskCoordinator
	codexActivityCatalog
}
type codexManagedBinding struct {
	claim   plane.ManagedExecution
	catalog completeCodexCatalog
	current func() error
	release func() error
	profile string
}
type codexManagedRegistry struct {
	hintsChanged chan struct{}
	mu           sync.RWMutex
	bindings     map[string]*codexManagedBinding
	closed       bool
	restoreGate  chan struct{}
	retry        map[string]managedCodexRetry
}
type managedCodexCatalog struct {
	base       completeCodexCatalog
	server     *Server
	profile    string
	fallback   bool      // Shared account daemon unavailable; managed claims remain authoritative.
	probeAfter time.Time // Protected by commonCodex.mu.
}

func managedCodexKey(owner, thread string) string { return owner + "\x00" + thread }
func (r *managedCodexCatalog) claims(owner string) ([]plane.ManagedExecution, error) {
	return r.server.sessionCoord.service.ManagedExecutions(owner)
}
func (r *managedCodexCatalog) destinations(owner string) ([]plane.DestinationRoutingFence, error) {
	return r.server.sessionCoord.service.DestinationRoutingFences(owner)
}
func destinationHidden(rows []plane.DestinationRoutingFence, thread string) bool {
	for _, r := range rows {
		if r.Thread == thread {
			return !r.Published()
		}
	}
	return false
}
func reservedThreads(claims []plane.ManagedExecution, rows []plane.DestinationRoutingFence) map[string]bool {
	out := claimedThreads(claims)
	for _, r := range rows {
		out[r.Thread] = true
	}
	return out
}
func (r *managedCodexCatalog) binding(claim plane.ManagedExecution) (*codexManagedBinding, error) {
	registry := &r.server.managedCodex
	registry.mu.RLock()
	b := registry.bindings[managedCodexKey(claim.Owner, claim.Thread)]
	closed := registry.closed
	registry.mu.RUnlock()
	if closed || b == nil || b.claim != claim || b.profile != r.profile || b.current == nil || b.current() != nil {
		return nil, errCodexUnavailable
	}
	return b, nil
}
func (r *managedCodexCatalog) Current() error {
	if r.fallback {
		return nil
	}
	if err := r.base.Current(); err == nil {
		return nil
	}
	registry := &r.server.managedCodex
	registry.mu.RLock()
	bindings := make([]*codexManagedBinding, 0, len(registry.bindings))
	for _, binding := range registry.bindings {
		bindings = append(bindings, binding)
	}
	closed := registry.closed
	registry.mu.RUnlock()
	if !closed {
		for _, binding := range bindings {
			if binding.profile == r.profile && binding.current != nil && binding.current() == nil {
				return nil
			}
		}
	}
	return errCodexUnavailable
}
func (r *managedCodexCatalog) Close() error { return r.base.Close() }
func (r *managedCodexCatalog) Check(owner string, assert func() error) (string, error) {
	if assert == nil || assert() != nil {
		return "", errCodexUnavailable
	}
	claims, err := r.claims(owner)
	if err != nil {
		return "", err
	}
	destinations, err := r.destinations(owner)
	if err != nil {
		return "", err
	}
	revision, baseErr := r.base.Check(owner, assert)
	if baseErr != nil {
		// The account daemon is not a dependency of an independently owned worker.
		// Obtain the same fresh enrollment/privacy revision from a live owned catalog.
		revision = ""
		for _, claim := range claims {
			binding, e := r.binding(claim)
			if e != nil {
				continue
			}
			enrolled, e := binding.catalog.Check(owner, assert)
			if e == nil {
				revision = "managed-only:" + enrolled
				break
			}
		}
		if revision == "" {
			return "", baseErr
		}
	}
	if len(claims) == 0 && len(destinations) == 0 {
		return revision, nil
	}
	raw, _ := json.Marshal([]any{revision, claims, destinations})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func validManagedRow(claim plane.ManagedExecution, row codexNativeThread) bool {
	return row.ID == claim.Thread && row.CreatedAt == claim.ThreadCreated && row.Cwd == claim.Directory
}
func (r *managedCodexCatalog) route(owner, thread string, write bool, assert func() error) (completeCodexCatalog, func() error, error) {
	revision, err := r.Check(owner, assert)
	if err != nil {
		return nil, nil, err
	}
	claims, err := r.claims(owner)
	if err != nil {
		return nil, nil, err
	}
	destinations, err := r.destinations(owner)
	if err != nil || destinationHidden(destinations, thread) {
		return nil, nil, errCodexUnavailable
	}
	var selected *codexManagedBinding
	target := r.base
	for _, claim := range claims {
		if claim.Thread == thread {
			selected, err = r.binding(claim)
			if err != nil {
				return nil, nil, err
			}
			target = selected.catalog
			break
		}
	}
	guard := func() error {
		current, e := r.Check(owner, assert)
		if e != nil || current != revision {
			return errCodexUnavailable
		}
		if selected != nil {
			if _, e = r.binding(selected.claim); e != nil {
				return e
			}
			if write {
				return r.server.sessionCoord.service.ManagedExecutionWritable(selected.claim)
			}
		}
		return nil
	}
	if err = guard(); err != nil {
		return nil, nil, err
	}
	return target, guard, nil
}
func (r *managedCodexCatalog) Read(ctx context.Context, owner, id string, assert func() error) (codexNativeThread, string, error) {
	target, guard, err := r.route(owner, id, false, assert)
	if err != nil {
		return codexNativeThread{}, "", err
	}
	row, _, err := target.Read(ctx, owner, id, guard)
	if err != nil {
		return codexNativeThread{}, "", err
	}
	claims, err := r.claims(owner)
	if err != nil {
		return codexNativeThread{}, "", err
	}
	for _, claim := range claims {
		if claim.Thread == id && !validManagedRow(claim, row) {
			return codexNativeThread{}, "", errCodexUnavailable
		}
	}
	revision, err := r.Check(owner, assert)
	if err != nil || guard() != nil {
		return codexNativeThread{}, "", errCodexUnavailable
	}
	return row, revision, nil
}
func (r *managedCodexCatalog) ActivityHints() <-chan struct{} { return r.base.ActivityHints() }

// notifyHintsLocked invalidates subscriptions when a retained worker is attached
// or registry shutdown begins. Callers hold registry.mu exclusively.
func (r *codexManagedRegistry) notifyHintsLocked() {
	if r.hintsChanged != nil {
		close(r.hintsChanged)
	}
	r.hintsChanged = make(chan struct{})
}

// SubscribeActivityHints joins the owned private peers with the account daemon.
// Hints contain no identity or content and never authorize a read. The caller
// still samples under current enrollment/custody guards. One bounded HTTP
// subscription owns this goroutine; cancellation and registry close release it.
func (r *managedCodexCatalog) SubscribeActivityHints(ctx context.Context, owner string) <-chan struct{} {
	out := make(chan struct{}, 1)
	registry := &r.server.managedCodex
	// Retain the change generation before returning. Registration immediately
	// after Subscribe must not disappear before its goroutine's first snapshot.
	registry.mu.Lock()
	if registry.hintsChanged == nil {
		registry.hintsChanged = make(chan struct{})
	}
	initialChange := registry.hintsChanged
	registry.mu.Unlock()
	go func() {
		defer close(out)
		disabled := map[<-chan struct{}]bool{}
		seenChange := initialChange
		wake := false
		for {
			registry.mu.Lock()
			if registry.closed {
				registry.mu.Unlock()
				return
			}
			if registry.hintsChanged == nil {
				registry.hintsChanged = make(chan struct{})
			}
			changed := registry.hintsChanged
			channels := []<-chan struct{}{r.base.ActivityHints()}
			for _, b := range registry.bindings {
				if b.claim.Owner == owner && b.profile == r.profile {
					channels = append(channels, b.catalog.ActivityHints())
				}
			}
			registry.mu.Unlock()
			if changed != seenChange {
				wake = true
				seenChange = changed
			}
			cases := []reflect.SelectCase{{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(ctx.Done())}, {Dir: reflect.SelectRecv, Chan: reflect.ValueOf(changed)}}
			selected := []<-chan struct{}{ctx.Done(), changed}
			seen := map[<-chan struct{}]bool{}
			for _, ch := range channels {
				if ch == nil || disabled[ch] || seen[ch] {
					continue
				}
				seen[ch] = true
				cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(ch)})
				selected = append(selected, ch)
			}
			// Refresh the watched generation before waking the reader. Otherwise
			// it could consume the wake, register a peer, and have that peer's
			// change absorbed silently by our next snapshot.
			if wake {
				select {
				case out <- struct{}{}:
				default:
				}
				wake = false
			}
			index, _, open := reflect.Select(cases)
			if index == 0 {
				return
			}
			if index > 1 && !open {
				disabled[selected[index]] = true
				continue
			}
			wake = true
		}
	}()
	return out
}

func (s *Server) closeManagedCodex() error {
	registry := &s.managedCodex
	registry.mu.Lock()
	registry.closed = true
	registry.notifyHintsLocked()
	bindings := registry.bindings
	registry.bindings = nil
	registry.mu.Unlock()
	var err error
	for _, b := range bindings {
		if b.release != nil {
			err = errors.Join(err, b.release())
		} else {
			err = errors.Join(err, b.catalog.Close())
		}
	}
	return err
}
func (r *managedCodexCatalog) Queue(ctx context.Context, owner string, t codexNativeThread, clientID, text string, assert func() error) error {
	target, guard, err := r.route(owner, t.ID, true, assert)
	if err != nil {
		return err
	}
	return target.Queue(ctx, owner, t, clientID, text, guard)
}
func (r *managedCodexCatalog) QueueObserved(ctx context.Context, owner string, t codexNativeThread, clientID, text string, assert func() error) (codexMessageObservation, error) {
	target, guard, err := r.route(owner, t.ID, true, assert)
	if err != nil {
		return codexMessageObservation{}, err
	}
	return target.QueueObserved(ctx, owner, t, clientID, text, guard)
}
func (r *managedCodexCatalog) Evidence(ctx context.Context, owner string, id, cursor string, assert func() error) ([]codexQueueEvidence, *string, error) {
	target, guard, err := r.route(owner, id, false, assert)
	if err != nil {
		return nil, nil, err
	}
	return target.Evidence(ctx, owner, id, cursor, guard)
}
func (r *managedCodexCatalog) PendingReviews(ctx context.Context, owner string, id string, assert func() error) ([]codexNativeReview, error) {
	target, guard, err := r.route(owner, id, false, assert)
	if err != nil {
		return nil, err
	}
	return target.PendingReviews(ctx, owner, id, guard)
}
func (r *managedCodexCatalog) RespondReview(ctx context.Context, owner string, id, review string, result json.RawMessage, assert func() error) (codexNativeReview, error) {
	target, guard, err := r.route(owner, id, true, assert)
	if err != nil {
		return codexNativeReview{}, err
	}
	return target.RespondReview(ctx, owner, id, review, result, guard)
}
func (r *managedCodexCatalog) Items(ctx context.Context, owner string, t codexNativeThread, cursor string, assert func() error) (codexTranscriptPage, error) {
	target, guard, err := r.route(owner, t.ID, false, assert)
	if err != nil {
		return codexTranscriptPage{}, err
	}
	return target.Items(ctx, owner, t, cursor, guard)
}
func (r *managedCodexCatalog) Task(ctx context.Context, owner string, t codexNativeThread, assert func() error) (json.RawMessage, error) {
	target, guard, err := r.route(owner, t.ID, false, assert)
	if err != nil {
		return nil, err
	}
	return target.Task(ctx, owner, t, guard)
}
func (r *managedCodexCatalog) CoordinatorReadback(ctx context.Context, owner string, t codexNativeThread, assert func() error) (nativeCoordinatorTask, error) {
	target, guard, err := r.route(owner, t.ID, false, assert)
	if err != nil {
		return nativeCoordinatorTask{}, err
	}
	return target.CoordinatorReadback(ctx, owner, t, guard)
}
func (r *managedCodexCatalog) CreateIndependent(ctx context.Context, owner, cwd string, assert func() error) (codexNativeThread, error) {
	// Managed creation is an explicit launcher/controller operation. This existing
	// API continues creating independent work on the configured account daemon.
	return r.base.CreateIndependent(ctx, owner, cwd, assert)
}
func (r *managedCodexCatalog) CoordinatorTask(ctx context.Context, owner string, t codexNativeThread, assert func() error) (nativeCoordinatorTask, error) {
	target, guard, err := r.route(owner, t.ID, false, assert)
	if err != nil {
		return nativeCoordinatorTask{}, err
	}
	task, err := target.CoordinatorTask(ctx, owner, t, guard)
	if err != nil {
		return task, err
	}
	writable := func(permit func() error) func() error {
		// Bind the write route once per attempt. Rebuilding it inside every
		// native guard recursively wrapped the observation guard, multiplying
		// configuration/native checks until fresh reads missed their deadline.
		// The captured observation guard still pins its original route; check
		// independently rechecks current write routing at every effect boundary.
		if guard() != nil || permit == nil {
			return func() error { return errCodexNotDispatched }
		}
		_, check, routeErr := r.route(owner, t.ID, true, assert)
		return func() error {
			if routeErr != nil || check() != nil || permit() != nil {
				return errCodexNotDispatched
			}
			return nil
		}
	}
	if send := task.Steer; send != nil {
		task.Steer = func(ctx context.Context, id, text string, permit func() error) (nativeSteeringReceipt, error) {
			return send(ctx, id, text, writable(permit))
		}
	}
	if resume := task.Resume; resume != nil {
		task.Resume = func(ctx context.Context, id string, permit func() error) (nativeSteeringReceipt, error) {
			return resume(ctx, id, writable(permit))
		}
	}
	return task, nil
}

func claimedThreads(claims []plane.ManagedExecution) map[string]bool {
	result := map[string]bool{}
	for _, claim := range claims {
		result[claim.Thread] = true
	}
	return result
}
func (r *managedCodexCatalog) managedRows(ctx context.Context, owner string, claims []plane.ManagedExecution, assert func() error) ([]codexNativeThread, bool) {
	rows := []codexNativeThread{}
	partial := false
	for _, claim := range claims {
		row, _, err := r.Read(ctx, owner, claim.Thread, assert)
		if err != nil {
			partial = true
			continue
		}
		rows = append(rows, row)
	}
	return rows, partial
}
func (r *managedCodexCatalog) Inventory(ctx context.Context, owner string, assert func() error) (codexNativeInventory, error) {
	revision, err := r.Check(owner, assert)
	if err != nil {
		return codexNativeInventory{}, err
	}
	claims, err := r.claims(owner)
	if err != nil {
		return codexNativeInventory{}, err
	}
	destinations, err := r.destinations(owner)
	if err != nil {
		return codexNativeInventory{}, err
	}
	guard := func() error {
		fresh, e := r.Check(owner, assert)
		if e != nil || fresh != revision {
			return errCodexInventoryChanged
		}
		return nil
	}
	page, err := r.base.Inventory(ctx, owner, guard)
	if err != nil {
		if len(claims) == 0 && len(destinations) == 0 {
			return page, err
		}
		page = codexNativeInventory{Pages: [][]codexNativeThread{}, Partial: true, ObservedAtMS: time.Now().UnixMilli()}
	}
	if len(claims) == 0 && len(destinations) == 0 {
		return page, nil
	}
	claimed := reservedThreads(claims, destinations)
	rows := []codexNativeThread{}
	for _, batch := range page.Pages {
		for _, row := range batch {
			if !claimed[row.ID] {
				rows = append(rows, row)
			}
		}
	}
	managed, partial := r.managedRows(ctx, owner, claims, guard)
	rows = append(rows, managed...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	// Preserve bounded HTTP pages after replacing shared-history rows. A large
	// managed registry must not turn the first sessions response into the entire
	// fleet or invalidate the existing native pagination contract.
	page.Pages = [][]codexNativeThread{}
	for start := 0; start < len(rows); start += 32 {
		page.Pages = append(page.Pages, rows[start:min(start+32, len(rows))])
	}
	if len(page.Pages) == 0 {
		page.Pages = [][]codexNativeThread{{}}
	}
	page.Partial = page.Partial || partial || hasUnpublishedDestination(destinations)
	page.ReservationRevision = revision
	ids := []string{}
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	raw, _ := json.Marshal([]any{revision, ids})
	sum := sha256.Sum256(raw)
	page.Membership = hex.EncodeToString(sum[:])
	if guard() != nil {
		return codexNativeInventory{}, errCodexInventoryChanged
	}
	return page, nil
}
func (r *managedCodexCatalog) List(ctx context.Context, owner, cursor string, assert func() error) (codexNativePage, error) {
	revision, err := r.Check(owner, assert)
	if err != nil {
		return codexNativePage{}, err
	}
	guard := func() error {
		fresh, e := r.Check(owner, assert)
		if e != nil || fresh != revision {
			return errCodexInventoryChanged
		}
		return nil
	}
	claims, err := r.claims(owner)
	if err != nil {
		return codexNativePage{}, err
	}
	destinations, err := r.destinations(owner)
	if err != nil {
		return codexNativePage{}, err
	}
	page, err := r.base.List(ctx, owner, cursor, guard)
	if err != nil {
		return page, err
	}
	claimed := reservedThreads(claims, destinations)
	rows := []codexNativeThread{}
	for _, row := range page.Threads {
		if !claimed[row.ID] {
			rows = append(rows, row)
		}
	}
	if cursor == "" {
		managed, _ := r.managedRows(ctx, owner, claims, guard)
		rows = append(rows, managed...)
	}
	page.Threads = rows
	page.ReservationRevision = revision
	if guard() != nil {
		return codexNativePage{}, errCodexInventoryChanged
	}
	return page, nil
}
func (r *managedCodexCatalog) Loaded(ctx context.Context, owner string, assert func() error) (codexNativeInventory, error) {
	revision, err := r.Check(owner, assert)
	if err != nil {
		return codexNativeInventory{}, err
	}
	outer := assert
	assert = func() error {
		fresh, e := r.Check(owner, outer)
		if e != nil || fresh != revision {
			return errCodexInventoryChanged
		}
		return nil
	}
	page, err := r.base.Loaded(ctx, owner, assert)
	baseErr := err
	if err != nil {
		page = codexNativeInventory{Partial: true, ObservedAtMS: time.Now().UnixMilli()}
	}
	claims, err := r.claims(owner)
	if err != nil {
		return codexNativeInventory{}, err
	}
	destinations, err := r.destinations(owner)
	if err != nil {
		return codexNativeInventory{}, err
	}
	if baseErr != nil && len(claims) == 0 && len(destinations) == 0 {
		return page, baseErr
	}
	claimed := reservedThreads(claims, destinations)
	rows := []codexNativeThread{}
	for _, batch := range page.Pages {
		for _, row := range batch {
			if !claimed[row.ID] {
				rows = append(rows, row)
			}
		}
	}
	managed, partial := r.managedRows(ctx, owner, claims, assert)
	for _, row := range managed {
		if row.ObservedStatus == "idle" || row.ObservedStatus == "active" {
			rows = append(rows, row)
		}
	}
	page.Pages = [][]codexNativeThread{rows}
	page.Partial = page.Partial || partial || hasUnpublishedDestination(destinations)
	page.ReservationRevision, err = r.Check(owner, assert)
	if err == nil {
		err = assert()
	}
	return page, err
}
func (r *managedCodexCatalog) Activity(ctx context.Context, owner string, assert func() error) (codexActivitySnapshot, error) {
	revision, err := r.Check(owner, assert)
	if err != nil {
		return codexActivitySnapshot{}, err
	}
	outer := assert
	assert = func() error {
		fresh, e := r.Check(owner, outer)
		if e != nil || fresh != revision {
			return errCodexInventoryChanged
		}
		return nil
	}
	page, err := r.base.Activity(ctx, owner, assert)
	baseErr := err
	if err != nil {
		page = codexActivitySnapshot{Partial: true, ObservedAtMS: time.Now().UnixMilli()}
	}
	claims, err := r.claims(owner)
	if err != nil {
		return codexActivitySnapshot{}, err
	}
	destinations, err := r.destinations(owner)
	if err != nil {
		return codexActivitySnapshot{}, err
	}
	if baseErr != nil && len(claims) == 0 && len(destinations) == 0 {
		return page, baseErr
	}
	claimed := reservedThreads(claims, destinations)
	rows := []codexActivityThread{}
	for _, row := range page.Rows {
		if !claimed[row.Thread.ID] {
			rows = append(rows, row)
		}
	}
	for _, claim := range claims {
		if destinationHidden(destinations, claim.Thread) {
			page.Partial = true
			continue
		}
		binding, e := r.binding(claim)
		if e != nil {
			page.Partial = true
			continue
		}
		activity, e := binding.catalog.Activity(ctx, owner, assert)
		if e != nil {
			page.Partial = true
			continue
		}
		found := false
		for _, row := range activity.Rows {
			if validManagedRow(claim, row.Thread) {
				rows = append(rows, row)
				found = true
			}
		}
		page.Partial = page.Partial || activity.Partial || !found
	}
	page.Partial = page.Partial || hasUnpublishedDestination(destinations)
	page.Rows = rows
	page.ObservedAtMS = time.Now().UnixMilli()
	page.ReservationRevision, err = r.Check(owner, assert)
	if err == nil {
		err = assert()
	}
	return page, err
}

func hasUnpublishedDestination(rows []plane.DestinationRoutingFence) bool {
	for _, r := range rows {
		if !r.Published() {
			return true
		}
	}
	return false
}
