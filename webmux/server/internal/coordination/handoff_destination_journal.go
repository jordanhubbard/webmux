package coordination

import (
	"encoding/json"
	"math"
	"path"
	"reflect"
	"time"

	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	bolt "go.etcd.io/bbolt"
)

const destinationBucket = "handoff_destinations_v1"

// DestinationLaunch is allocated by the receiver and retained BEFORE native
// launch/import. These are private local paths, never a peer's suggested paths.
type DestinationLaunch struct {
	SourceRoute         HandoffSourceRoute `json:"source_route,omitzero"`
	Binary              string             `json:"binary"`
	BinarySHA256        string             `json:"binary_sha256"`
	AccountHome         string             `json:"account_home"`
	NativeHome          string             `json:"native_home"`
	RuntimeBase         string             `json:"runtime_base"`
	SupervisorDirectory string             `json:"supervisor_directory"`
	ImportStore         string             `json:"import_store"`
}

func (l DestinationLaunch) valid() bool {
	if (l.SourceRoute != (HandoffSourceRoute{}) && !l.SourceRoute.Valid()) || !validHex(l.BinarySHA256, 32) {
		return false
	}
	for _, p := range []string{l.Binary, l.AccountHome, l.NativeHome, l.RuntimeBase, l.SupervisorDirectory, l.ImportStore} {
		if !path.IsAbs(p) || p == "/" || path.Clean(p) != p || !validText(p, 4096) {
			return false
		}
	}
	return true
}

// DestinationHandoff quarantines one original conversation before history can
// appear in any account catalog. No missing connection/expired lease removes it.
// Source is a trusted authenticated authority snapshot, not a worker assertion.
type DestinationHandoff struct {
	Final        *HandoffFinalSnapshot `json:"final,omitempty"`
	ID           string                `json:"id"`
	Node         string                `json:"node"`
	Owner        string                `json:"owner"`
	Thread       string                `json:"thread"`
	State        string                `json:"state"`
	Revision     uint64                `json:"revision"`
	Source       CoordinatorTask       `json:"source"`
	Checkpoint   checkpoint.Receipt    `json:"checkpoint"`
	Launch       DestinationLaunch     `json:"launch"`
	Claim        *ManagedExecution     `json:"claim,omitempty"`
	Continuation *HandoffContinuation  `json:"continuation,omitempty"`
	Created      time.Time             `json:"created_at"`
	Updated      time.Time             `json:"updated_at"`
}

// validDestinationSource validates retained peer evidence again on every read.
// Authentication is the peer adapter's job; a well-formed snapshot alone is not
// permission to import history or launch a worker.
func validDestinationSource(s CoordinatorTask, node, owner string, cp checkpoint.Receipt) bool {
	h := s.Handoff
	if h != nil && h.DestinationRoute != (HandoffSourceRoute{}) && (!h.DestinationRoute.Valid() || h.DestinationRoute.Node != node || h.DestinationRoute.Owner != owner) {
		return false
	}
	if h == nil || s.Contract != TaskContract || !validHex(s.ID, 32) || !validHex(s.Authority, 16) || s.Authority == node || s.Owner != owner || !ValidProjectSelector(s.Project) || !validTaskSpec(s.Spec) || s.Spec.Runtime != "codex" || s.Spec.ScopeKind != "" || s.Revision == 0 || s.Fence == 0 || s.Created.IsZero() || s.Updated.Before(s.Created) {
		return false
	}
	if !validText(h.ID, 128) || !s.ValidHandoffFence() || h.Source != s.Spec.Original || h.Source.Node != s.Authority || h.Source.Owner != owner || h.Source.Session != "codex:"+s.Spec.NativeSession || h.Source.Incarnation != s.Spec.NativeIncarnation[:32] || s.Spec.Transport != "native-codex" || !validRef(h.Source) || !validRef(h.Destination) || h.Destination.Node != node || h.Destination.Owner != owner || !validHandoffDomain(h.Domain) || !validHex(h.Checkpoint, 32) || !validHex(h.GoalAccounting, 32) || !validHex(h.AcceptancePolicy, 32) || h.Stop == nil || !h.Stop.Frozen || h.Stop.Source != h.Domain || h.Stop.VerifiedAt.IsZero() || (h.Stop.Verification != "pinned-cgroup-empty-after-manager-stop" && h.Stop.Verification != "pinned-cgroup-removed-after-manager-stop") {
		return false
	}
	b := cp.Binding
	return cp.Contract == checkpoint.Contract && validHex(cp.SHA256, 32) && validHex(cp.ManifestSHA256, 32) && validHex(cp.AccountingSHA256, 32) && cp.Bytes > 0 && cp.Entries > 0 && b.Purpose == "" && b.Task == s.ID && b.Owner == owner && b.SourceNode == s.Authority && b.Thread == s.Spec.NativeSession && b.OriginalGoal == s.Spec.NativeTask && b.CurrentGoal == s.Spec.NativeTask && b.NativeRevision == s.Spec.NativeRevision && b.ScopeSHA256 == s.Spec.NativeRevision && b.NativeIncarnation == s.Spec.NativeIncarnation && cp.SHA256 == h.Checkpoint && cp.AccountingSHA256 == h.GoalAccounting
}

func validDestinationContinuation(r DestinationHandoff, m ManagedExecution, c HandoffContinuation) bool {
	return m.valid() && m.SupervisorID != "" && m.Owner == r.Owner && m.Thread == r.Thread && m.BinarySHA256 == r.Launch.BinarySHA256 && m.NativeHome == r.Launch.NativeHome && m.SupervisorDirectory == r.Launch.SupervisorDirectory && validRef(c.Ref) && c.Ref.Node == r.Node && c.Ref.Owner == r.Owner && c.Ref.Session == "codex:"+r.Thread && c.Ref.Incarnation == m.NativeInstance[:32] && c.Goal.ThreadID == r.Thread && c.Goal.NativeInstance == m.NativeInstance && c.Goal.NativeInstance != r.Source.Spec.NativeIncarnation && c.Domain == m.Domain && c.Domain != r.Source.Handoff.Domain && validHandoffDomain(c.Domain) && c.Generation == 1 && c.Goal.valid() && c.validAccounting() && validHex(c.Accounting, 32) && digest(marshalTaskScope(r.Thread, r.Source.Spec.NativeTask, c.Goal.ObjectiveSHA256)) == r.Source.Spec.NativeRevision && digest(marshalTaskScope(r.Thread, c.Goal.GoalID, c.Goal.ObjectiveSHA256)) == c.Goal.Revision
}

func (r DestinationHandoff) valid() bool {
	h := r.Source.Handoff
	if route := r.Launch.SourceRoute; route != (HandoffSourceRoute{}) && (route.Node != r.Source.Authority || route.Owner != r.Source.Owner) {
		return false
	}
	if !validDestinationSource(r.Source, r.Node, r.Owner, r.Checkpoint) || !validHex(r.Node, 16) || !validText(r.Owner, 256) || r.Thread != r.Source.Spec.NativeSession || r.Revision == 0 || !r.Launch.valid() || r.Created.IsZero() || r.Updated.Before(r.Created) || (r.Final != nil && !r.Final.Valid(r.Source)) {
		return false
	}
	if r.ID != digest([]byte(r.Source.Authority+"\n"+r.Source.ID+"\n"+h.ID+"\n"+r.Node)) {
		return false
	}

	if r.Final != nil && r.State != "result-sealed" && r.State != "closed" {
		return false
	}
	switch r.State {
	case "reserved", "prepare-pending":
		return r.Claim == nil && r.Continuation == nil && h.State == "source-stopped" && r.Source.Custodian == h.Source
	case "prepared", "start-pending", "active", "finalize-pending", "finalize-capture-pending", "result-sealed", "closed":
		if r.Claim == nil || r.Continuation == nil || !validDestinationContinuation(r, *r.Claim, *r.Continuation) {
			return false
		}
		switch r.State {
		case "prepared":
			return h.State == "source-stopped" && r.Source.Custodian == h.Source
		case "start-pending":
			return h.State == "destination-start-pending" && h.Continuation != nil && h.Continuation.Digest() == r.Continuation.Digest() && r.Source.Custodian == r.Continuation.Ref
		case "active":
			return h.State == "destination-running" && h.Continuation != nil && h.Continuation.Digest() == r.Continuation.Digest() && r.Source.Custodian == r.Continuation.Ref
		case "finalize-pending", "finalize-capture-pending", "result-sealed":
			return (h.State == "destination-start-pending" || h.State == "destination-running") && h.Continuation != nil && h.Continuation.Digest() == r.Continuation.Digest() && r.Source.Custodian == r.Continuation.Ref && ((r.State == "result-sealed") == (r.Final != nil))
		case "closed":
			return (h.State == "result-ready" || h.State == "complete") && h.Continuation != nil && h.Continuation.Digest() == r.Continuation.Digest() && r.Source.Custodian == r.Continuation.Ref
		}
		return false
	default:
		return false
	}
}
func (r DestinationHandoff) Published() bool {
	return r.valid() && r.State == "active" && r.Source.Handoff.State == "destination-running"
}
func destinationKey(thread string) string { return digest([]byte("destination-thread:" + thread)) }
func destinationTable(tx *bolt.Tx, create bool) (*bolt.Bucket, error) {
	b := tx.Bucket([]byte(destinationBucket))
	if b == nil && create {
		return tx.CreateBucket([]byte(destinationBucket))
	}
	return b, nil
}
func destinationByThread(tx *bolt.Tx, thread string) (DestinationHandoff, bool, error) {
	b, e := destinationTable(tx, false)
	if e != nil || b == nil {
		return DestinationHandoff{}, false, e
	}
	r, ok, e := get[DestinationHandoff](b, destinationKey(thread))
	if e != nil || ok && !r.valid() {
		return DestinationHandoff{}, false, ErrTaskConflict
	}
	return r, ok, nil
}
func writeDestination(tx *bolt.Tx, r DestinationHandoff) error {
	if !r.valid() {
		return ErrTaskConflict
	}
	b, e := destinationTable(tx, true)
	if e != nil {
		return e
	}
	if b.Stats().KeyN >= 1024 && b.Get([]byte(destinationKey(r.Thread))) == nil {
		return ErrTaskLimit
	}
	if e = bucket(tx, "meta").Put([]byte("task_schema"), []byte("2")); e != nil {
		return e
	}
	return put(b, destinationKey(r.Thread), r)
}
func sameDestinationSource(old, next CoordinatorTask) bool {
	if old.Handoff == nil || next.Handoff == nil || old.ID != next.ID || old.Owner != next.Owner || old.Project != next.Project || old.Authority != next.Authority || old.Contract != next.Contract || !old.Created.Equal(next.Created) || !reflect.DeepEqual(old.Spec, next.Spec) || next.Fence < old.Fence || next.Revision < old.Revision {
		return false
	}
	a, b := old.Handoff, next.Handoff
	return a.DestinationRoute == b.DestinationRoute && a.ID == b.ID && a.Fence == b.Fence && a.Source == b.Source && a.Destination == b.Destination && a.Domain == b.Domain && a.Checkpoint == b.Checkpoint && a.GoalAccounting == b.GoalAccounting && a.AcceptancePolicy == b.AcceptancePolicy && reflect.DeepEqual(a.Stop, b.Stop)
}

// ReserveHandoffDestination is called only after the peer adapter authenticates
// the pinned source authority and owner migration policy. It never launches work
// or treats an API/model-supplied stop assertion as verification.
func (s *Service) ReserveHandoffDestination(node, owner string, source CoordinatorTask, cp checkpoint.Receipt, launch DestinationLaunch) (DestinationHandoff, error) {
	var out DestinationHandoff
	h := source.Handoff
	if !validDestinationSource(source, node, owner, cp) || h.State != "source-stopped" || source.Custodian != h.Source || !launch.valid() {
		return out, ErrTaskConflict
	}

	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		pin, ok, e := get[TaskAuthority](bucket(tx, "task_authorities"), taskScope(owner, source.Project))
		if e != nil || !ok || pin.Node != source.Authority {
			return ErrTaskAuthority
		}
		previous, exists, e := destinationByThread(tx, source.Spec.NativeSession)
		if e != nil {
			return e
		}
		if exists {
			if previous.Owner != owner || !sameDestinationSource(previous.Source, source) || previous.Checkpoint != cp || previous.Launch != launch {
				return ErrTaskConflict
			}
			out = previous
			return nil
		}
		if err := s.admitMigrationDestination(tx, node, source, "migration-reserve"); err != nil {
			return err
		}
		if b, e := managedExecutions(tx, false); e != nil {
			return e
		} else if b != nil {
			var conflict bool
			e = b.ForEach(func(_, raw []byte) error {
				var m ManagedExecution
				if json.Unmarshal(raw, &m) != nil || !m.valid() {
					return ErrManagedExecutionConflict
				}
				conflict = conflict || m.Thread == source.Spec.NativeSession
				return nil
			})
			if e != nil {
				return e
			}
			if conflict {
				return ErrManagedExecutionConflict
			}
		}
		id := digest([]byte(source.Authority + "\n" + source.ID + "\n" + h.ID + "\n" + node))
		out = DestinationHandoff{ID: id, Node: node, Owner: owner, Thread: source.Spec.NativeSession, State: "reserved", Revision: 1, Source: source, Checkpoint: cp, Launch: launch, Created: now, Updated: now}
		return writeDestination(tx, out)
	})
	return out, err
}
func findDestination(tx *bolt.Tx, owner, id string) (DestinationHandoff, error) {
	b, e := destinationTable(tx, false)
	if e != nil || b == nil {
		return DestinationHandoff{}, ErrTaskConflict
	}
	var out DestinationHandoff
	e = b.ForEach(func(key, raw []byte) error {
		var r DestinationHandoff
		if json.Unmarshal(raw, &r) != nil || !r.valid() || string(key) != destinationKey(r.Thread) {
			return ErrTaskConflict
		}
		if r.ID == id && r.Owner == owner {
			out = r
		}
		return nil
	})
	if e != nil || out.ID == "" {
		return out, ErrTaskConflict
	}
	return out, nil
}

// DestinationRoutingFence exposes only the data needed to exclude reserved
// conversation IDs from an account catalog. Foreign owners' reservations also
// exclude a shared-history entry; no launch paths or task evidence are returned.
type DestinationRoutingFence struct {
	Thread   string `json:"thread"`
	Revision uint64 `json:"revision"`
	Visible  bool   `json:"visible"`
}

func (f DestinationRoutingFence) Published() bool { return f.Visible }
func (s *Service) DestinationRoutingFences(owner string) ([]DestinationRoutingFence, error) {
	rows, err := s.destinationHandoffs("", true)
	if err != nil {
		return nil, err
	}
	out := make([]DestinationRoutingFence, 0, len(rows))
	for _, r := range rows {
		out = append(out, DestinationRoutingFence{Thread: r.Thread, Revision: r.Revision, Visible: r.Owner == owner && r.Published()})
	}
	return out, nil
}

func (s *Service) DestinationHandoffs(owner string) ([]DestinationHandoff, error) {
	return s.destinationHandoffs(owner, false)
}
func (s *Service) destinationHandoffs(owner string, all bool) ([]DestinationHandoff, error) {

	out := []DestinationHandoff{}
	db, e := s.openDatabase()
	if e != nil {
		return nil, e
	}
	e = db.View(func(tx *bolt.Tx) error {
		b, e := destinationTable(tx, false)
		if e != nil || b == nil {
			return e
		}
		return b.ForEach(func(key, raw []byte) error {
			var r DestinationHandoff
			if json.Unmarshal(raw, &r) != nil || !r.valid() || string(key) != destinationKey(r.Thread) {
				return ErrTaskConflict
			}
			if all || r.Owner == owner {
				out = append(out, r)
			}
			return nil
		})
	})
	return out, e
}
func (s *Service) DestinationHandoff(owner, id string) (DestinationHandoff, error) {
	db, e := s.openDatabase()
	if e != nil {
		return DestinationHandoff{}, e
	}
	var out DestinationHandoff
	e = db.View(func(tx *bolt.Tx) error { var e error; out, e = findDestination(tx, owner, id); return e })
	return out, e
}
func (s *Service) destinationTransition(node, owner, id string, revision uint64, apply func(*bolt.Tx, *DestinationHandoff) (bool, error)) (DestinationHandoff, bool, error) {
	var out DestinationHandoff
	once := false
	e := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		r, e := findDestination(tx, owner, id)
		if e != nil || r.Node != node {
			return ErrTaskConflict
		}
		changed, e := apply(tx, &r)
		if e != nil {
			return e
		}
		if !changed {
			out = r
			return nil
		}
		if r.Revision != revision || r.Revision == math.MaxUint64 {
			return ErrTaskConflict
		}
		r.Revision++
		r.Updated = now
		if e = writeDestination(tx, r); e != nil {
			return e
		}
		out = r
		once = true
		return nil
	})
	return out, once, e
}

// BeginDestinationPreparation grants a native preparation attempt once. Launch
// itself also uses the independent supervisor's retained launch directory.
func (s *Service) BeginDestinationPreparation(node, owner, id string, revision uint64) (DestinationHandoff, bool, error) {
	return s.destinationTransition(node, owner, id, revision, func(tx *bolt.Tx, r *DestinationHandoff) (bool, error) {
		if r.State != "reserved" {
			return false, nil
		}
		if err := s.admitMigrationDestination(tx, node, r.Source, "migration-prepare"); err != nil {
			return false, err
		}
		r.State = "prepare-pending"
		return true, nil
	})
}

// CheckDestinationAdmission revalidates policy before performing a newly
// granted effect. Reading an earlier supervisor or native receipt needs no
// such permit.
func (s *Service) CheckDestinationAdmission(node, owner, id string, revision uint64) error {
	return s.taskUpdate(node, func(tx *bolt.Tx, _ time.Time) error {
		r, err := findDestination(tx, owner, id)
		if err != nil || r.Node != node || r.Revision != revision ||
			r.State != "prepare-pending" && r.State != "prepared" && r.State != "start-pending" {
			return ErrTaskConflict
		}
		return s.admitMigrationDestination(tx, node, r.Source, "migration-dispatch")
	})
}

// RecordDestinationPrepared publishes no native access: claim, original-task
// mirror and alias are committed atomically while the reservation stays hidden.
func (s *Service) RecordDestinationPrepared(node, owner, id string, revision uint64, m ManagedExecution, c HandoffContinuation) (DestinationHandoff, error) {
	out, _, e := s.destinationTransition(node, owner, id, revision, func(tx *bolt.Tx, r *DestinationHandoff) (bool, error) {
		if r.State != "prepare-pending" {
			if r.Claim != nil && *r.Claim == m && r.Continuation != nil && reflect.DeepEqual(*r.Continuation, c) {
				return false, nil
			}
			return false, ErrTaskConflict
		}
		original := r.Source
		if !validDestinationContinuation(*r, m, c) {
			return false, ErrTaskConflict
		}
		if e := registerManagedExecution(tx, m); e != nil {
			return false, e
		}
		if old, exists, e := get[CoordinatorTask](bucket(tx, "tasks"), original.ID); e != nil {
			return false, e
		} else if exists && !reflect.DeepEqual(old, original) {
			return false, ErrTaskConflict
		}
		if e := put(bucket(tx, "tasks"), original.ID, original); e != nil {
			return false, e
		}
		origin := digest([]byte(owner + "\n" + original.Project + "\n" + node + "\ncodex\n" + r.Thread + "\n" + c.Goal.GoalID))
		if prior := bucket(tx, "task_origins").Get([]byte(origin)); prior != nil && string(prior) != original.ID {
			return false, ErrTaskConflict
		}
		if e := bucket(tx, "task_origins").Put([]byte(origin), []byte(original.ID)); e != nil {
			return false, e
		}
		r.Claim = &m
		r.Continuation = &c
		r.State = "prepared"
		return true, nil
	})
	return out, e
}

// RetainDestinationStart persists the exact authoritative custody transfer
// before a native start. Repeated source replies never return another permit.
func (s *Service) RetainDestinationStart(node, owner, id string, revision uint64, source CoordinatorTask) (DestinationHandoff, bool, error) {
	return s.destinationTransition(node, owner, id, revision, func(tx *bolt.Tx, r *DestinationHandoff) (bool, error) {
		if !sameDestinationSource(r.Source, source) || r.Continuation == nil || source.Handoff.Continuation == nil || source.Handoff.Continuation.Digest() != r.Continuation.Digest() || source.Custodian != r.Continuation.Ref || source.Handoff.State != "destination-start-pending" {
			return false, ErrTaskConflict
		}
		if r.State != "prepared" {
			if r.State == "start-pending" || r.State == "active" || r.State == "closed" {
				return false, nil
			}
			return false, ErrTaskConflict
		}
		if err := s.admitMigrationDestination(tx, node, r.Source, "migration-start"); err != nil {
			return false, err
		}
		r.Source = source
		r.State = "start-pending"
		return true, put(bucket(tx, "tasks"), source.ID, source)
	})
}

// ObserveDestinationAuthority can publish access only after source-authority
// confirmation of the exact original continuation. It cannot grant a start.
func (s *Service) ObserveDestinationAuthority(node, owner, id string, revision uint64, source CoordinatorTask) (DestinationHandoff, error) {
	out, _, e := s.destinationTransition(node, owner, id, revision, func(tx *bolt.Tx, r *DestinationHandoff) (bool, error) {
		if !sameDestinationSource(r.Source, source) || r.Continuation == nil || source.Handoff.Continuation == nil || source.Handoff.Continuation.Digest() != r.Continuation.Digest() || source.Custodian != r.Continuation.Ref {
			return false, ErrTaskConflict
		}
		state := ""
		switch source.Handoff.State {
		case "destination-running":
			state = "active"
		case "result-ready", "complete":
			state = "closed"
		default:
			return false, ErrTaskConflict
		}
		if r.State != "start-pending" && r.State != "active" && r.State != "result-sealed" && r.State != "closed" {
			return false, ErrTaskConflict
		}
		if (r.State == "closed" || r.State == "result-sealed") && state != "closed" {
			return false, ErrTaskConflict
		}
		if r.Source.Revision == source.Revision {
			if !reflect.DeepEqual(r.Source, source) {
				return false, ErrTaskConflict
			}
			return false, nil
		}
		r.Source = source
		r.State = state
		return true, put(bucket(tx, "tasks"), source.ID, source)
	})
	return out, e
}

// destinationNativeTask resolves the admitted new native goal to its ORIGINAL
// task. It does not rebind its authority or grant a local steering lease.
func destinationNativeTask(tx *bolt.Tx, node, owner, project string, spec TaskSpec) (CoordinatorTask, bool, error) {
	r, exists, err := destinationByThread(tx, spec.NativeSession)
	if err != nil || !exists {
		return CoordinatorTask{}, exists, err
	}
	if !r.Published() || r.Node != node || r.Owner != owner || r.Source.Project != project || r.Continuation == nil || !validTaskSpec(spec) {
		return CoordinatorTask{}, true, ErrTaskConflict
	}
	c := r.Continuation
	if spec.ScopeKind != "" || spec.Runtime != "codex" || spec.Transport != r.Source.Spec.Transport || spec.Original != c.Ref || spec.NativeIncarnation != c.Goal.NativeInstance || spec.NativeTask != c.Goal.GoalID || spec.NativeRevision != c.Goal.Revision || !reflect.DeepEqual(spec.Requirements, r.Source.Spec.Requirements) {
		return CoordinatorTask{}, true, ErrTaskConflict
	}
	pin, ok, err := get[TaskAuthority](bucket(tx, "task_authorities"), taskScope(owner, project))
	if err != nil || !ok || pin.Node != r.Source.Authority {
		return CoordinatorTask{}, true, ErrTaskAuthority
	}
	saved, ok, err := get[CoordinatorTask](bucket(tx, "tasks"), r.Source.ID)
	if err != nil || !ok || !reflect.DeepEqual(saved, r.Source) {
		return CoordinatorTask{}, true, ErrTaskConflict
	}
	return saved, true, nil
}

// BeginDestinationFinalization fences ordinary input without claiming that a
// capture has run. An in-flight turn may finish before the capture permit.
func (s *Service) BeginDestinationFinalization(node, owner, id string, revision uint64) (DestinationHandoff, error) {
	out, _, err := s.destinationTransition(node, owner, id, revision, func(_ *bolt.Tx, r *DestinationHandoff) (bool, error) {
		if r.State == "start-pending" || r.State == "active" {
			r.State = "finalize-pending"
			return true, nil
		}
		if r.State == "finalize-pending" || r.State == "finalize-capture-pending" || r.State == "result-sealed" || r.State == "closed" {
			return false, nil
		}
		return false, ErrTaskConflict
	})
	return out, err
}
func (s *Service) ClaimDestinationFinalCapture(node, owner, id string, revision uint64) (DestinationHandoff, bool, error) {
	return s.destinationTransition(node, owner, id, revision, func(_ *bolt.Tx, r *DestinationHandoff) (bool, error) {
		if r.State == "finalize-pending" {
			r.State = "finalize-capture-pending"
			return true, nil
		}
		if r.State == "finalize-capture-pending" || r.State == "result-sealed" || r.State == "closed" {
			return false, nil
		}
		return false, ErrTaskConflict
	})
}
func (s *Service) RecordDestinationFinal(node, owner, id string, revision uint64, final HandoffFinalSnapshot) (DestinationHandoff, error) {
	out, _, err := s.destinationTransition(node, owner, id, revision, func(_ *bolt.Tx, r *DestinationHandoff) (bool, error) {
		if r.Final != nil {
			if reflect.DeepEqual(*r.Final, final) {
				return false, nil
			}
			return false, ErrTaskConflict
		}
		if r.State != "finalize-capture-pending" || !final.Valid(r.Source) {
			return false, ErrTaskConflict
		}
		r.Final = &final
		r.State = "result-sealed"
		return true, nil
	})
	return out, err
}
