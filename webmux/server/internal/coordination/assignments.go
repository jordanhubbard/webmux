package coordination

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
	bolt "go.etcd.io/bbolt"
)

const AssignmentContract = "webmux-work-assignment/v1"
const assignmentLimit = 1024

var (
	ErrCapacity           = errors.New("fresh verified execution capacity is unavailable")
	ErrAssignmentConflict = errors.New("work assignment or worker offer changed")
)

// WorkNeeds describes one explicitly independent work unit. Reservations are
// conservative admission accounting, not OS resource isolation. Disk bytes may
// use the home sample only after the server proves the workspace shares its FS.
type WorkNeeds struct {
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	CPUMillis    uint64 `json:"cpu_millis"`
	MemoryBytes  uint64 `json:"memory_bytes"`
	DiskBytes    uint64 `json:"disk_bytes,omitempty"`
	GPUCount     int    `json:"gpu_count,omitempty"`
	GPUVRAMBytes uint64 `json:"gpu_vram_bytes,omitempty"`
}
type WorkSpec struct {
	Key           string    `json:"key"`
	Parent        string    `json:"parent_task_id"`
	Scope         string    `json:"scope"`
	ContextDigest string    `json:"context_sha256"`
	Needs         WorkNeeds `json:"needs"`
}

// ValidateWorkRequest checks the immutable user-authored work description. The context
// digest and parent ID are supplied separately by trusted server observation.
func ValidateWorkRequest(key, scope string, needs WorkNeeds) error {
	if !validText(key, 128) || !validWorkText(scope, 8192) || !validWorkNeeds(needs) {
		return ErrInvalid
	}
	return nil
}

// WorkerContext is assembled by the execution-host resolver, never decoded
// from a worker's availability request. ContextDigest identifies verified input
// artifacts, not a CWD or self-reported branch name.
type WorkerContext struct {
	Invocation     string
	Native         *WorkNativeIdentity
	Instance       string
	BrokerRun      uint64
	ObservedAt     time.Time
	ExpiresAt      time.Time
	Worktree       string
	Local          bool
	ExecutionHost  string
	Ref            Ref
	Project        string
	ContextDigest  string
	HomeFilesystem bool
}
type WorkOffer struct {
	BrokerRun         uint64              `json:"broker_run"`
	NativeQualified   bool                `json:"native_qualified"`
	NativeUnavailable string              `json:"native_unavailable,omitempty"`
	Invocation        string              `json:"invocation_id,omitempty"`
	Native            *WorkNativeIdentity `json:"native_execution,omitempty"`
	Instance          string              `json:"execution_instance"`
	Worktree          string              `json:"worktree"`
	ExecutionHost     string              `json:"execution_host"`
	Worker            Ref                 `json:"worker"`
	Project           string              `json:"project_id"`
	ContextDigest     string              `json:"context_sha256"`
	HomeFilesystem    bool                `json:"home_filesystem"`
	Revision          uint64              `json:"revision"`
	Available         bool                `json:"available"`
	Expires           time.Time           `json:"expires_at"`
}
type WorkAssignment struct {
	ClosedPeerWork       []PeerWorkClosure   `json:"closed_peer_selections,omitempty"`
	PeerExecution        *PeerWorkSelection  `json:"peer_execution,omitempty"`
	PeerOrigin           *PeerWorkEnvelope   `json:"peer_origin,omitempty"`
	SourceNotice         *WorkResultNotice   `json:"source_notification,omitempty"`
	Acceptance           *WorkAcceptance     `json:"source_decision,omitempty"`
	DeliveryInput        string              `json:"delivery_input,omitempty"`
	WorkerInvocation     string              `json:"worker_invocation,omitempty"`
	ParentRuntime        string              `json:"parent_runtime,omitempty"`
	ParentNativeSession  string              `json:"parent_native_session_id,omitempty"`
	ParentNativeInstance string              `json:"parent_native_instance,omitempty"`
	DeliveryState        string              `json:"delivery_state,omitempty"`
	DeliveryReceipt      string              `json:"delivery_receipt_sha256,omitempty"`
	Native               *WorkNativeIdentity `json:"native_execution,omitempty"`
	SourceWorktree       string              `json:"source_worktree"`
	WorkerInstance       string              `json:"execution_instance,omitempty"`
	Worktree             string              `json:"worktree,omitempty"`
	Contract             string              `json:"contract"`
	ID                   string              `json:"id"`
	Owner                string              `json:"owner"`
	Project              string              `json:"project_id"`
	Authority            string              `json:"authority_node_id"`
	Spec                 WorkSpec            `json:"spec"`
	ParentScope          string              `json:"parent_scope"`
	ParentNativeRevision string              `json:"parent_native_revision"`
	State                string              `json:"state"`
	Worker               *Ref                `json:"worker,omitempty"`
	OfferRevision        uint64              `json:"offer_revision,omitempty"`
	Fence                uint64              `json:"fence"`
	GPUs                 []string            `json:"gpu_ids"`
	Result               string              `json:"reported_result,omitempty"`
	ReportedOutcome      string              `json:"reported_outcome,omitempty"`
	StopEvidence         string              `json:"stop_evidence_sha256,omitempty"`
	Created              time.Time           `json:"created_at"`
	Updated              time.Time           `json:"updated_at"`
}

// WorkReport is an explicit worker receipt, not independently verified native
// completion. A result never releases capacity; only native stop confirmation
// may do that. Timeout, disappearance and offer withdrawal do not release it.
type WorkReport struct {
	Request    string `json:"request_id"`
	Assignment string `json:"assignment_id"`
	Fence      uint64 `json:"fence"`
	Action     string `json:"action"`
	Text       string `json:"text,omitempty"`
}

// WorkReportResult separates a unique start claim from historical receipts.
// An acknowledged/reporting response and every replay grant no execution.
type WorkReportResult struct {
	Assignment  WorkAssignment `json:"assignment"`
	Disposition string         `json:"disposition"`
	Replayed    bool           `json:"replayed"`
}

func currentWorkSource(inputs []MemberInput, worker Ref, proof WorkerContext, now time.Time) bool {
	if !freshWorkContext(proof, now) || !validHex(proof.Instance, 32) || proof.BrokerRun == 0 {
		return false
	}
	for _, input := range inputs {
		if input.Ref == worker {
			return input.Active && input.BrokerRun == proof.BrokerRun
		}
	}
	return false
}
func freshWorkContext(p WorkerContext, now time.Time) bool {
	return !p.ObservedAt.IsZero() && !p.ObservedAt.After(now.Add(5*time.Second)) && p.ExpiresAt.After(p.ObservedAt) && p.ExpiresAt.Sub(p.ObservedAt) <= 10*time.Second && now.Before(p.ExpiresAt)
}

type workReceipt struct {
	Hash  string         `json:"hash"`
	Value WorkAssignment `json:"value"`
}

var assignmentBuckets = []string{"work_assignments", "work_offers", "work_reports"}

func assignmentTables(tx *bolt.Tx) error {
	meta := bucket(tx, "meta")
	version := string(meta.Get([]byte("assignment_schema")))
	if version != "" && version != "1" && version != "2" && version != "3" && version != "4" && version != "5" {
		return errors.New("unsupported work assignment schema")
	}
	if (version == "4" || version == "5") != (bucket(tx, peerWorkDeliveriesBucket) != nil) {
		return errors.New("invalid retained peer work delivery history")
	}
	if (version == "5") != (bucket(tx, peerWorkCancellationsBucket) != nil) {
		return errors.New("invalid retained peer work cancellation history")
	}
	for _, name := range assignmentBuckets {
		exists := bucket(tx, name) != nil
		if (version != "" && !exists) || (version == "" && exists) {
			return errors.New("invalid retained work assignment history")
		}
	}
	if version == "" {
		for _, name := range assignmentBuckets {
			if _, err := tx.CreateBucket([]byte(name)); err != nil {
				return err
			}
		}
		return meta.Put([]byte("assignment_schema"), []byte("1"))
	}
	return nil
}
func (s *Service) assignmentUpdate(node string, inputs []MemberInput, fn func(*bolt.Tx, time.Time) error) error {
	return s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		if err := assignmentTables(tx); err != nil {
			return err
		}
		if inputs != nil {
			if err := syncMembers(tx, node, inputs, now); err != nil {
				return err
			}
		}
		return fn(tx, now)
	})
}
func validWorkText(s string, limit int) bool {
	return len(s) > 0 && len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' })
}
func validWorkNeeds(n WorkNeeds) bool {
	const maxSafe = 1<<53 - 1
	return validText(n.OS, 32) && validText(n.Arch, 32) && n.CPUMillis > 0 && n.CPUMillis <= 1<<30 && n.MemoryBytes > 0 && n.MemoryBytes <= maxSafe && n.DiskBytes <= maxSafe && n.GPUCount >= 0 && n.GPUCount <= 32 && n.GPUVRAMBytes <= maxSafe && ((n.GPUCount == 0) == (n.GPUVRAMBytes == 0))
}
func workID(owner, project, parent, key string) string {
	return digest([]byte(owner + "\n" + project + "\n" + parent + "\n" + key))
}
func holdsCapacity(a WorkAssignment) bool {
	return a.State != "proposed" && a.State != "completed" && a.State != "failed"
}

// Resolve the policy subject from the ledger rather than an offer, assignment
// or peer payload. Configured owners with missing repository evidence must
// reach the same policy decision as other standalone admission entry points.
func (s *Service) admitAssignmentMember(tx *bolt.Tx, owner, project string, ref Ref, action string) error {
	if s.AdmissionGate == nil {
		return nil
	}
	member, found, err := get[Member](bucket(tx, "members"), ref.Key())
	if err != nil {
		return err
	}
	if !found || member.Ref != ref || member.Ref.Owner != owner || projectID(member) != project {
		return s.admit(owner, nil, action)
	}
	return s.admit(owner, member.Project, action)
}

// ProposeWork retains an explicit work unit and its original parent scope. It
// neither starts a worker nor changes the parent's execution/steering custody.
func (s *Service) ProposeWork(node, owner string, spec WorkSpec) (WorkAssignment, error) {
	return s.proposeWork(node, owner, spec, nil, nil, nil)
}

// ProposeNativeWork connects explicit owner intake to fresh native task and
// committed-input observations. Neither proof may come from the HTTP body.
func (s *Service) ProposeNativeWork(node, owner string, spec WorkSpec, native NativeTaskInput, context WorkerContext) (WorkAssignment, error) {
	return s.proposeWork(node, owner, spec, &native, &context, nil)
}

// RequestNativeWork admits a caller's own explicit work proposal, not execution.
// Capability, broker incarnation, project and native parent are checked in the
// same transaction that retains the proposal, including idempotent retries.
func (s *Service) RequestNativeWork(node, token string, inputs []MemberInput, caller WorkerContext, spec WorkSpec, native NativeTaskInput, context WorkerContext) (WorkAssignment, error) {
	return s.proposeWork(node, caller.Ref.Owner, spec, &native, &context, &workRequestCaller{token: token, inputs: inputs, proof: caller})
}

type workRequestCaller struct {
	token  string
	inputs []MemberInput
	proof  WorkerContext
}

func (s *Service) proposeWork(node, owner string, spec WorkSpec, native *NativeTaskInput, context *WorkerContext, caller *workRequestCaller) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || ValidateWorkRequest(spec.Key, spec.Scope, spec.Needs) != nil || !validHex(spec.Parent, 32) || !validHex(spec.ContextDigest, 32) {
		return out, ErrInvalid
	}
	var inputs []MemberInput
	if caller != nil {
		inputs = caller.inputs
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		if caller != nil {
			self, e := authenticate(tx, caller.token)
			if e != nil {
				return e
			}
			p := caller.proof
			if native == nil || context == nil || self.Ref != p.Ref || self.Ref.Owner != owner || !currentWorkSource(inputs, self.Ref, p, now) || !validHex(p.Invocation, 16) || !p.Local || self.ExecutionHost != node || p.ExecutionHost != node || self.Project == nil || self.Project.Source != "verified-git" || projectID(self) != p.Project || self.Project.Worktree != p.Worktree || p.Project != context.Project || p.Worktree != context.Worktree || p.ContextDigest != context.ContextDigest {
				return ErrUnauthorized
			}
			identity := WorkNativeIdentity{Runtime: native.Runtime, Session: native.NativeSession, Task: native.NativeTask, Revision: native.NativeRevision, Instance: native.NativeIncarnation}
			if !validWorkNative(p.Native) || !sameWorkNative(p.Native, &identity) {
				return ErrAssignmentConflict
			}
		}
		parent, ok, err := get[CoordinatorTask](bucket(tx, "tasks"), spec.Parent)
		if err != nil {
			return err
		}
		if !ok || parent.Owner != owner {
			return ErrUnauthorized
		}
		if parent.Spec.ScopeKind == "conversation_advice" || parent.Handoff != nil {
			return ErrAssignmentConflict
		}
		if native != nil && (!nativeTaskSubject(*native, parent.Spec, owner, node, parent.Project) || context == nil || !freshWorkContext(*context, now) || !context.Local || context.Ref != native.Ref || context.Project != parent.Project || context.ContextDigest != spec.ContextDigest || context.ExecutionHost != node || native.ExecutionHost != node || native.Project == nil || context.Worktree != native.Project.Worktree) {
			return ErrAssignmentConflict
		}
		if err = checkTaskAuthority(tx, node, owner, parent.Project); err != nil {
			return err
		}
		sourceWorktree := ""
		if context != nil {
			sourceWorktree = context.Worktree
		} else {
			member, exists, e := get[Member](bucket(tx, "members"), parent.Custodian.Key())
			if e != nil {
				return e
			}
			if exists && member.Project != nil && member.Project.ID == parent.Project {
				sourceWorktree = member.Project.Worktree
			}
		}
		if sourceWorktree == "" {
			return ErrAssignmentConflict
		}
		if err = s.admitAssignmentMember(tx, owner, parent.Project, parent.Custodian, "work-propose"); err != nil {
			return err
		}
		id := workID(owner, parent.Project, spec.Parent, spec.Key)
		prior, ok, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
		if err != nil {
			return err
		}
		if ok {
			a, _ := json.Marshal(prior.Spec)
			b, _ := json.Marshal(spec)
			if string(a) != string(b) || prior.SourceWorktree != sourceWorktree {
				return ErrAssignmentConflict
			}
			out = prior
			return nil
		}
		if bucket(tx, "work_assignments").Stats().KeyN >= assignmentLimit {
			return ErrTaskLimit
		}
		out = WorkAssignment{Contract: AssignmentContract, ID: id, Owner: owner, Project: parent.Project, Authority: node, Spec: spec, SourceWorktree: sourceWorktree, ParentScope: parent.Spec.Scope, ParentNativeRevision: parent.Spec.NativeRevision, ParentRuntime: parent.Spec.Runtime, ParentNativeSession: parent.Spec.NativeSession, ParentNativeInstance: parent.Spec.NativeIncarnation, State: "proposed", GPUs: []string{}, Created: now, Updated: now}
		return put(bucket(tx, "work_assignments"), id, out)
	})
	return out, err
}

// OfferWork has no agent-supplied identity or resource counters. The trusted
// execution-host resolver binds context to this exact live capability holder.
func (s *Service) OfferWork(node, token string, inputs []MemberInput, proof WorkerContext, available bool, seconds int) (WorkOffer, error) {
	var out WorkOffer
	if seconds < 15 || seconds > 120 || !validHex(proof.ContextDigest, 32) || proof.Native != nil && (!validWorkNative(proof.Native) || !validHex(proof.Invocation, 16)) {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		self, err := authenticate(tx, token)
		if err != nil {
			return err
		}
		if !currentWorkSource(inputs, self.Ref, proof, now) {
			return ErrAssignmentConflict
		}
		if self.Ref != proof.Ref || projectID(self) != proof.Project || self.Project == nil || self.Project.Source != "verified-git" || (!proof.Local || self.ExecutionHost != proof.ExecutionHost || self.Project.Worktree != proof.Worktree) {
			return ErrUnauthorized
		}
		if available {
			if err = s.admit(self.Ref.Owner, self.Project, "work-offer"); err != nil {
				return err
			}
		}
		previous, ok, err := get[WorkOffer](bucket(tx, "work_offers"), self.Ref.Key())
		if err != nil {
			return err
		}
		revision := uint64(1)
		if ok {
			if previous.Revision == math.MaxUint64 {
				return ErrTaskLimit
			}
			revision = previous.Revision + 1
		}
		if !ok && bucket(tx, "work_offers").Stats().KeyN >= assignmentLimit {
			return ErrTaskLimit
		}
		out = WorkOffer{BrokerRun: proof.BrokerRun, Invocation: proof.Invocation, Native: proof.Native, Instance: proof.Instance, Worktree: proof.Worktree, ExecutionHost: proof.ExecutionHost, Worker: self.Ref, Project: proof.Project, ContextDigest: proof.ContextDigest, HomeFilesystem: proof.HomeFilesystem, Revision: revision, Available: available, Expires: now.Add(time.Duration(seconds) * time.Second)}
		out.NativeQualified = validWorkNative(proof.Native)
		if available && !out.NativeQualified {
			out.NativeUnavailable = "An enrolled active Codex goal with native message access is required; this metadata-only offer cannot admit execution."
		}
		return put(bucket(tx, "work_offers"), self.Ref.Key(), out)
	})
	return out, err
}

func usableOffer(tx *bolt.Tx, node, owner, project string, worker Ref, revision uint64, context string, now time.Time) (WorkOffer, error) {
	offer, exists, err := get[WorkOffer](bucket(tx, "work_offers"), worker.Key())
	if err != nil {
		return offer, err
	}
	member, present, err := get[Member](bucket(tx, "members"), worker.Key())
	if err != nil {
		return offer, err
	}
	if !exists || !present || !validWorkNative(offer.Native) || !validHex(offer.Invocation, 16) || offer.Worker != worker || offer.Revision != revision || !offer.Available || !now.Before(offer.Expires) || offer.Project != project || offer.ContextDigest != context || member.Ref != worker || !member.Present || !member.Active || member.Revoked != nil || member.Ref.Owner != owner || member.Ref.Node != node || member.ExecutionHost != offer.ExecutionHost || member.Project == nil || member.Project.Source != "verified-git" || member.Project.Worktree != offer.Worktree || projectID(member) != project {
		return offer, ErrAssignmentConflict
	}
	return offer, nil
}

// WorkCandidates is a bounded owner/project view for the server reviewer. A
// candidate is observation only; AdmitWork repeats every check transactionally.
func (s *Service) WorkCandidates(node, owner, project string, inputs []MemberInput) ([]WorkAssignment, []WorkOffer, error) {
	assignments := []WorkAssignment{}
	offers := []WorkOffer{}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		if !validText(owner, 256) || !ValidProjectSelector(project) {
			return ErrInvalid
		}
		if err := checkTaskAuthority(tx, node, owner, project); err != nil {
			return err
		}
		rows, err := readAll[WorkAssignment](bucket(tx, "work_assignments"))
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Owner == owner && row.Project == project {
				assignments = append(assignments, row)
			}
		}
		rowsOffer, err := readAll[WorkOffer](bucket(tx, "work_offers"))
		if err != nil {
			return err
		}
		for _, row := range rowsOffer {
			if row.Worker.Owner != owner || row.Project != project {
				continue
			}
			if _, err := usableOffer(tx, node, owner, project, row.Worker, row.Revision, row.ContextDigest, now); err == nil {
				offers = append(offers, row)
			} else if !errors.Is(err, ErrAssignmentConflict) {
				return err
			}
		}
		return nil
	})
	return assignments, offers, err
}

// AdmitWork reserves one available worker and measured capacity in the same
// transaction. All outstanding assignments count across owners and projects.
// Hardware comes directly from this execution host's sampler, never model JSON.
func (s *Service) AdmitWork(node, owner, id string, worker Ref, offerRevision uint64, inputs []MemberInput, proof WorkerContext, hardware hostmetrics.Snapshot) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || !validRef(worker) || offerRevision == 0 {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		a, exists, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
		if err != nil {
			return err
		}
		if !exists || a.Owner != owner {
			return ErrUnauthorized
		}
		if err = checkTaskAuthority(tx, node, owner, a.Project); err != nil {
			return err
		}
		if a.PeerOrigin != nil || a.PeerExecution != nil {
			return ErrAssignmentConflict
		}
		if err = s.admitAssignmentMember(tx, owner, a.Project, worker, "work-admit"); err != nil {
			return err
		}
		if a.State != "proposed" {
			if a.Worker != nil && *a.Worker == worker && a.OfferRevision == offerRevision {
				out = a
				return nil
			}
			return ErrAssignmentConflict
		}
		out, err = reserveWorkAssignment(tx, node, a, worker, offerRevision, inputs, proof, hardware, now)
		return err
	})
	return out, err
}

// Reserve only local measured resources. Callers separately establish either
// local parent authority or authenticated immutable peer delegation.
func reserveWorkAssignment(tx *bolt.Tx, node string, a WorkAssignment, worker Ref, offerRevision uint64, inputs []MemberInput, proof WorkerContext, hardware hostmetrics.Snapshot, now time.Time) (WorkAssignment, error) {
	offer, err := usableOffer(tx, node, a.Owner, a.Project, worker, offerRevision, a.Spec.ContextDigest, now)
	if err != nil {
		return WorkAssignment{}, err
	}
	if !currentWorkSource(inputs, worker, proof, now) || proof.BrokerRun != offer.BrokerRun || proof.Instance != offer.Instance || proof.Invocation != offer.Invocation || !sameWorkNative(proof.Native, offer.Native) || !proof.Local || proof.Ref != worker || proof.Project != a.Project || proof.ContextDigest != a.Spec.ContextDigest || proof.ExecutionHost != offer.ExecutionHost || proof.Worktree != offer.Worktree || proof.HomeFilesystem != offer.HomeFilesystem {
		return WorkAssignment{}, ErrAssignmentConflict
	}
	if a.PeerOrigin == nil {
		if a.SourceWorktree == "" || a.SourceWorktree == proof.Worktree {
			return WorkAssignment{}, ErrCapacity
		}
		parent, present, err := get[CoordinatorTask](bucket(tx, "tasks"), a.Spec.Parent)
		if err != nil {
			return WorkAssignment{}, err
		}
		if !present || parent.Owner != a.Owner || parent.Handoff != nil || parent.Spec.NativeRevision != a.ParentNativeRevision || parent.Spec.Runtime == offer.Native.Runtime && parent.Spec.NativeSession == offer.Native.Session {
			return WorkAssignment{}, ErrAssignmentConflict
		}
	}
	all, err := readAll[WorkAssignment](bucket(tx, "work_assignments"))
	if err != nil {
		return WorkAssignment{}, err
	}
	for _, held := range all {
		if holdsCapacity(held) && held.Worker != nil && (*held.Worker == worker || held.Worktree == proof.Worktree || held.SourceWorktree == proof.Worktree) {
			return WorkAssignment{}, ErrCapacity
		}
	}
	gpus, err := assignmentCapacity(a.Spec.Needs, hardware, offer.HomeFilesystem, all, now)
	if err != nil {
		return WorkAssignment{}, err
	}
	if a.Fence == math.MaxUint64 {
		return WorkAssignment{}, ErrTaskLimit
	}
	a.WorkerInvocation = proof.Invocation
	a.WorkerInstance = proof.Instance
	a.Native = proof.Native
	a.Worktree = proof.Worktree
	a.Worker = &worker
	a.OfferRevision = offerRevision
	a.Fence++
	a.GPUs = gpus
	a.State = "admitted"
	a.Updated = now
	if err = put(bucket(tx, "work_assignments"), a.ID, a); err != nil {
		return WorkAssignment{}, err
	}
	return a, nil
}

// WorkFitsObservation is a conservative candidate filter, never an admission
// permit. Only the destination knows all outstanding reservations and repeats
// the same checks transactionally with fresh local worker/filesystem proof.
func WorkFitsObservation(needs WorkNeeds, h hostmetrics.Snapshot, homeFS bool, now time.Time) bool {
	if !validWorkNeeds(needs) {
		return false
	}
	_, err := assignmentCapacity(needs, h, homeFS, nil, now)
	return err == nil
}

func assignmentCapacity(needs WorkNeeds, h hostmetrics.Snapshot, homeFS bool, all []WorkAssignment, now time.Time) ([]string, error) {
	if !h.Fresh(now) || h.OS != needs.OS || h.Arch != needs.Arch || h.CPU.Utilization.Value == nil || h.Memory.Available.Value == nil || (needs.DiskBytes > 0 && (!homeFS || h.Disk.Available.Value == nil)) {
		return nil, ErrCapacity
	}
	cpu := float64(h.CPU.Logical) * 1000 * (1 - *h.CPU.Utilization.Value/100)
	memory := *h.Memory.Available.Value
	disk := float64(0)
	if h.Disk.Available.Value != nil {
		disk = *h.Disk.Available.Value
	}
	gpuFree := map[string]float64{}
	seenGPU := map[string]bool{}
	if needs.GPUCount > 0 && h.GPUStatus != "observed" {
		return nil, ErrCapacity
	}
	for _, gpu := range h.GPUs {
		if seenGPU[gpu.ID] {
			return nil, ErrCapacity
		}
		seenGPU[gpu.ID] = true
		if gpu.MemoryTotal.Value != nil && gpu.MemoryUsed.Value != nil && gpu.Utilization.Value != nil && *gpu.Utilization.Value < 90 {
			gpuFree[gpu.ID] = *gpu.MemoryTotal.Value - *gpu.MemoryUsed.Value
		}
	}
	for _, held := range all {
		if !holdsCapacity(held) || held.PeerExecution != nil {
			continue
		}
		cpu -= float64(held.Spec.Needs.CPUMillis)
		memory -= float64(held.Spec.Needs.MemoryBytes)
		disk -= float64(held.Spec.Needs.DiskBytes)
		for _, id := range held.GPUs {
			gpuFree[id] -= float64(held.Spec.Needs.GPUVRAMBytes)
		}
	}
	if cpu < float64(needs.CPUMillis) || memory < float64(needs.MemoryBytes) || disk < float64(needs.DiskBytes) {
		return nil, ErrCapacity
	}
	gpus := []string{}
	for _, gpu := range h.GPUs {
		if len(gpus) == needs.GPUCount {
			break
		}
		if free, ok := gpuFree[gpu.ID]; ok && free >= float64(needs.GPUVRAMBytes) {
			gpus = append(gpus, gpu.ID)
		}
	}
	if len(gpus) != needs.GPUCount {
		return nil, ErrCapacity
	}
	return gpus, nil
}

func (r WorkReport) Validate() error {
	if !validText(r.Request, 128) || len(r.Request) < 8 || !validHex(r.Assignment, 32) || r.Fence == 0 {
		return ErrInvalid
	}
	switch r.Action {
	case "acknowledge", "running":
		if r.Text != "" {
			return ErrInvalid
		}
	case "result", "failure":
		if !validWorkText(r.Text, 8192) {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

func (s *Service) ReportWork(node, token string, inputs []MemberInput, proof *WorkerContext, r WorkReport) (WorkReportResult, error) {
	var out WorkReportResult
	if err := r.Validate(); err != nil {
		return out, err
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		self, err := authenticate(tx, token)
		if err != nil {
			return err
		}
		a, exists, err := get[WorkAssignment](bucket(tx, "work_assignments"), r.Assignment)
		if err != nil {
			return err
		}
		if !exists || a.Owner != self.Ref.Owner || a.Worker == nil || *a.Worker != self.Ref || a.Project != projectID(self) {
			return ErrUnauthorized
		}
		if proof == nil || !currentWorkSource(inputs, self.Ref, *proof, now) || proof.Instance != a.WorkerInstance || !sameWorkNative(proof.Native, a.Native) {
			return ErrAssignmentConflict
		}
		if a.Fence != r.Fence {
			return ErrAssignmentConflict
		}
		key := digest([]byte(self.Ref.Key() + "\n" + r.Request))
		encoded, _ := json.Marshal(r)
		hash := digest(encoded)
		prior, exists, err := get[workReceipt](bucket(tx, "work_reports"), key)
		if err != nil {
			return err
		}
		if exists {
			if prior.Hash != hash {
				return ErrAssignmentConflict
			}
			out = WorkReportResult{Assignment: prior.Value, Disposition: "historical", Replayed: true}
			return nil
		}
		if bucket(tx, "work_reports").Stats().KeyN >= 8192 {
			return ErrTaskLimit
		}
		switch r.Action {
		case "acknowledge":
			if proof == nil || !freshWorkContext(*proof, now) || !proof.Local || proof.Ref != self.Ref || proof.Project != a.Project || proof.ContextDigest != a.Spec.ContextDigest || proof.Worktree != a.Worktree {
				return ErrAssignmentConflict
			}
			if a.State != "admitted" {
				return ErrAssignmentConflict
			}
			a.State = "acknowledged"
		case "running":
			if proof == nil || !freshWorkContext(*proof, now) || !proof.Local || proof.Ref != self.Ref || proof.Project != a.Project || proof.ContextDigest != a.Spec.ContextDigest || proof.Worktree != a.Worktree {
				return ErrAssignmentConflict
			}
			if a.State != "acknowledged" {
				return ErrAssignmentConflict
			}
			if err = s.admit(self.Ref.Owner, self.Project, "work-start"); err != nil {
				return err
			}
			a.State = "start-claimed"
		case "result", "failure":
			if (r.Action == "result" && a.State != "start-claimed") || (r.Action == "failure" && a.State != "acknowledged" && a.State != "start-claimed") {
				return ErrAssignmentConflict
			}
			a.State = "reported"
			a.Result = r.Text
			a.ReportedOutcome = r.Action
		}
		a.Updated = now
		if err = put(bucket(tx, "work_assignments"), a.ID, a); err != nil {
			return err
		}
		if err = put(bucket(tx, "work_reports"), key, workReceipt{hash, a}); err != nil {
			return err
		}
		disposition := "recorded"
		if r.Action == "running" {
			disposition = "start-once"
		}
		out = WorkReportResult{Assignment: a, Disposition: disposition}
		return nil
	})
	return out, err
}

// ConfirmWorkStopped is called only with independently authenticated native
// completion/stop evidence by the server adapter. No worker/API report invokes
// this operation. It is deliberately separate from accepting a result's claims.
func (s *Service) ConfirmWorkStopped(node, owner, id string, worker Ref, instance string, fence uint64, proof WorkNativeCompletion) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || !validRef(worker) || !validHex(instance, 32) || fence == 0 || !validHex(proof.EvidenceDigest, 32) {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, exists, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
		if err != nil {
			return err
		}
		if !exists || a.Owner != owner {
			return ErrUnauthorized
		}
		if err = workCompletionAuthority(tx, node, owner, a); err != nil {
			return err
		}
		if a.Worker == nil || *a.Worker != worker || a.WorkerInstance != instance || a.Fence != fence {
			return ErrAssignmentConflict
		}
		if !proof.Quiet || !sameWorkNative(a.Native, &proof.Native) || proof.Project != a.Project || proof.ExecutionHost != node || proof.Worktree != a.Worktree || !freshWorkContext(WorkerContext{ObservedAt: proof.ObservedAt, ExpiresAt: proof.ExpiresAt}, now) {
			return ErrAssignmentConflict
		}
		if a.StopEvidence != "" {
			if a.StopEvidence != proof.EvidenceDigest {
				return ErrAssignmentConflict
			}
			out = a
			return nil
		}
		if a.State != "reported" {
			return ErrAssignmentConflict
		}
		a.StopEvidence = proof.EvidenceDigest
		a.State = "completed"
		if a.ReportedOutcome == "failure" {
			a.State = "failed"
		}
		a.Updated = now
		if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
			return err
		}
		out = a
		return nil
	})
	return out, err
}

func localAssignments(tx *bolt.Tx, self Member) ([]WorkAssignment, *WorkOffer, bool, error) {
	rows := []WorkAssignment{}
	if len(bucket(tx, "meta").Get([]byte("assignment_schema"))) == 0 {
		anyHistory := false
		for _, name := range assignmentBuckets {
			anyHistory = anyHistory || bucket(tx, name) != nil
		}
		if !anyHistory {
			return rows, nil, false, nil
		}
	}
	if err := assignmentTables(tx); err != nil {
		return nil, nil, false, err
	}
	incomplete := false
	all, err := readAll[WorkAssignment](bucket(tx, "work_assignments"))
	if err != nil {
		return nil, nil, false, err
	}
	for _, a := range all {
		if a.Worker != nil && *a.Worker == self.Ref && a.Owner == self.Ref.Owner && a.Project == projectID(self) {
			if len(rows) == 100 {
				incomplete = true
			} else {
				rows = append(rows, a)
			}
		}
	}
	offer, exists, err := get[WorkOffer](bucket(tx, "work_offers"), self.Ref.Key())
	if err != nil {
		return nil, nil, false, err
	}
	if !exists {
		return rows, nil, incomplete, nil
	}
	if offer.Worker != self.Ref || offer.Project != projectID(self) {
		return rows, nil, incomplete, nil
	}
	return rows, &offer, incomplete, nil
}
