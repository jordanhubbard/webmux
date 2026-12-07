package coordination

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
	bolt "go.etcd.io/bbolt"
)

func workMetric(v float64) hostmetrics.Metric {
	return hostmetrics.Metric{Value: &v, Source: "fixture"}
}
func workHardware(now time.Time) hostmetrics.Snapshot {
	m := workMetric
	return hostmetrics.Snapshot{Contract: hostmetrics.Contract, OS: "linux", Arch: "amd64", ObservedAt: now, ExpiresAt: now.Add(hostmetrics.MaxAge), CPU: hostmetrics.CPU{Logical: 4, Utilization: m(0), Load1: m(0)}, Memory: hostmetrics.Memory{Total: m(8 << 30), Available: m(8 << 30), Pressure: m(0)}, Swap: hostmetrics.Swap{Total: m(0), Used: m(0), In: m(0), Out: m(0)}, Disk: hostmetrics.Disk{Scope: "webmux-home", Total: m(100 << 30), Available: m(100 << 30)}, GPUs: []hostmetrics.GPU{}, GPUStatus: "observed"}
}
func workFixture(t *testing.T) (*harness, CoordinatorTask) {
	h := fixture(t)
	for i := 0; i < 2; i++ {
		h.inputs[i].ExecutionHost = testNode
		h.inputs[i].BrokerRun = 1
	}
	source := h.inputs[0]
	source.Ref.Session = "source-parent"
	source.Ref.Incarnation = strings.Repeat("5", 32)
	project := *source.Project
	project.Worktree = "/work/parent"
	source.Project = &project
	h.inputs = append(h.inputs, source)
	if err := h.s.Sync(testNode, h.inputs); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.PinTaskAuthority(testNode, "owner", project.ID, testNode); err != nil {
		t.Fatal(err)
	}
	registered, err := h.s.ExecuteTask(testNode, "owner", h.inputs, TaskCommand{ID: "register-original-parent", Action: "register", Project: project.ID, Spec: &TaskSpec{Key: "original-parent", Scope: "Preserve the original goal and mandatory validation.", Original: source.Ref, Runtime: "codex", ExecutionHost: testNode, Transport: source.Transport, NativeIncarnation: strings.Repeat("d", 64), NativeSession: "parent-native-session", NativeTask: "parent-native-goal", NativeRevision: "original-parent-revision"}})
	if err != nil {
		t.Fatal(err)
	}
	parent := registered.Task
	return h, parent
}
func proposeFixture(t *testing.T, h *harness, parent CoordinatorTask, key string, needs WorkNeeds) WorkAssignment {
	t.Helper()
	a, err := h.s.ProposeWork(testNode, "owner", WorkSpec{Key: key, Parent: parent.ID, Scope: "Inspect the explicitly assigned case and preserve mandatory tests.", ContextDigest: strings.Repeat("e", 64), Needs: needs})
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func workNeeds() WorkNeeds {
	return WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1000, MemoryBytes: 1 << 30, DiskBytes: 1 << 20}
}
func fixtureWorkNative(ref Ref) *WorkNativeIdentity {
	return &WorkNativeIdentity{Runtime: "codex", Session: "worker-" + ref.Session, Task: "goal:100", Revision: strings.Repeat("e", 64), Instance: strings.Repeat("f", 64)}
}
func fixtureWorkCompletion(h *harness, a WorkAssignment) WorkNativeCompletion {
	return WorkNativeCompletion{Native: *a.Native, Project: a.Project, Worktree: a.Worktree, ExecutionHost: testNode, ObservedAt: h.now, ExpiresAt: h.now.Add(10 * time.Second), Quiet: true, EvidenceDigest: strings.Repeat("d", 64)}
}
func offerFixture(t *testing.T, h *harness, who int) WorkOffer {
	t.Helper()
	input := h.inputs[who]
	offer, err := h.s.OfferWork(testNode, h.tokens[who], h.inputs, WorkerContext{Invocation: strings.Repeat("a", 32), Native: fixtureWorkNative(input.Ref), Instance: strings.Repeat("d", 64), BrokerRun: 1, ObservedAt: h.now, ExpiresAt: h.now.Add(10 * time.Second), Local: true, ExecutionHost: input.ExecutionHost, Worktree: input.Project.Worktree, Ref: input.Ref, Project: input.Project.ID, ContextDigest: strings.Repeat("e", 64), HomeFilesystem: true}, true, 120)
	if err != nil {
		t.Fatal(err)
	}
	return offer
}
func fixtureWorkerProof(h *harness, o WorkOffer) WorkerContext {
	return WorkerContext{Invocation: o.Invocation, Native: o.Native, Instance: strings.Repeat("d", 64), BrokerRun: 1, ObservedAt: h.now, ExpiresAt: h.now.Add(10 * time.Second), Local: true, ExecutionHost: o.ExecutionHost, Ref: o.Worker, Project: o.Project, Worktree: o.Worktree, ContextDigest: o.ContextDigest, HomeFilesystem: o.HomeFilesystem}
}
func admitFixture(t *testing.T, h *harness, a WorkAssignment, o WorkOffer) WorkAssignment {
	t.Helper()
	out, err := h.s.AdmitWork(testNode, "owner", a.ID, o.Worker, o.Revision, h.inputs, fixtureWorkerProof(h, o), workHardware(h.now))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWorkAssignmentAdmissionReceiptsAndNativeStop(t *testing.T) {
	h, parent := workFixture(t)
	needs := workNeeds()
	a := proposeFixture(t, h, parent, "independent-case-one", needs)
	offer := offerFixture(t, h, 1)
	if a.State != "proposed" || a.Worker != nil || a.ParentScope != parent.Spec.Scope {
		t.Fatal("proposal changed custody", a)
	}
	repeated, err := h.s.ProposeWork(testNode, "owner", a.Spec)
	if err != nil || !reflect.DeepEqual(repeated, a) {
		t.Fatal(repeated, err)
	}
	changed := a.Spec
	changed.Scope = "A different assignment"
	if _, err = h.s.ProposeWork(testNode, "owner", changed); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal(err)
	}
	a = admitFixture(t, h, a, offer)
	if a.State != "admitted" || a.Fence != 1 || a.Worker == nil || *a.Worker != offer.Worker {
		t.Fatal(a)
	}
	// Retrying admission returns the original reservation, never another send.
	replay, err := h.s.AdmitWork(testNode, "owner", a.ID, offer.Worker, offer.Revision, h.inputs, fixtureWorkerProof(h, offer), hostmetrics.Snapshot{})
	if err != nil || !reflect.DeepEqual(replay, a) {
		t.Fatal(replay, err)
	}
	local, err := h.s.LocalWork(testNode, h.tokens[1], h.inputs, 0)
	if err != nil || len(local.Assignments) != 1 || local.Assignments[0].ID != a.ID || local.ExecutionAdmission {
		t.Fatal("local queue grants no blanket execution authority", local, err)
	}
	other, _ := h.s.LocalWork(testNode, h.tokens[0], h.inputs, 0)
	if len(other.Assignments) != 0 {
		t.Fatal("source stole worker queue", other)
	}
	original, err := h.s.TaskInventory(testNode, "owner", parent.Project, "", 100)
	if err != nil || len(original.Tasks) != 1 || !reflect.DeepEqual(original.Tasks[0], parent) {
		t.Fatal("delegation changed parent", original, err)
	}
	report := WorkReport{Request: "worker-acknowledgement", Assignment: a.ID, Fence: a.Fence, Action: "acknowledge"}
	ack, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, func() *WorkerContext { p := fixtureWorkerProof(h, offer); return &p }(), report)
	if err != nil || ack.Assignment.State != "acknowledged" {
		t.Fatal(ack, err)
	}
	report.Action = "running"
	report.Request = "worker-start-one"
	proof := fixtureWorkerProof(h, offer)
	started, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report)
	if err != nil || started.Disposition != "start-once" || started.Assignment.State != "start-claimed" {
		t.Fatal(started, err)
	}
	replayStart, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report)
	if err != nil || replayStart.Disposition != "historical" || !replayStart.Replayed {
		t.Fatal("retry granted a second start", replayStart, err)
	}
	report.Action = "result"
	report.Request = "worker-result-one"
	report.Text = "Candidate diff and test output; source review still required"
	result, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, func() *WorkerContext { p := fixtureWorkerProof(h, offer); return &p }(), report)
	if err != nil || result.Assignment.State != "reported" || result.Assignment.StopEvidence != "" {
		t.Fatal(result, err)
	}
	repeat, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, func() *WorkerContext { p := fixtureWorkerProof(h, offer); return &p }(), report)
	if err != nil || !reflect.DeepEqual(repeat.Assignment, result.Assignment) || repeat.Disposition != "historical" || !repeat.Replayed {
		t.Fatal(repeat, err)
	}
	report.Text = "Changed result under the same idempotency key"
	if _, err = h.s.ReportWork(testNode, h.tokens[1], h.inputs, func() *WorkerContext { p := fixtureWorkerProof(h, offer); return &p }(), report); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal(err)
	}
	// Offer expiry, restart and a result report cannot free the worker.
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	t.Cleanup(func() { _ = h.s.Close() })
	h.now = h.now.Add(time.Hour)
	offer = offerFixture(t, h, 1)
	another := proposeFixture(t, h, parent, "independent-case-two", needs)
	if _, err = h.s.AdmitWork(testNode, "owner", another.ID, offer.Worker, offer.Revision, h.inputs, fixtureWorkerProof(h, offer), workHardware(h.now)); !errors.Is(err, ErrCapacity) {
		t.Fatal("report/timeout/restart released execution", err)
	}
	stopped, err := h.s.ConfirmWorkStopped(testNode, "owner", a.ID, offer.Worker, offer.Instance, a.Fence, fixtureWorkCompletion(h, a))
	if err != nil || stopped.State != "completed" {
		t.Fatal(stopped, err)
	}
	admitFixture(t, h, another, offer)
}

func TestWorkCapacityAdmissionIsAtomicAcrossWorkers(t *testing.T) {
	h, parent := workFixture(t)
	n := workNeeds()
	n.MemoryBytes = 5 << 30
	jobs := []WorkAssignment{proposeFixture(t, h, parent, "large-one", n), proposeFixture(t, h, parent, "large-two", n)}
	offers := []WorkOffer{offerFixture(t, h, 0), offerFixture(t, h, 1)}
	var group sync.WaitGroup
	results := make(chan error, 2)
	for i := range jobs {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			_, err := h.s.AdmitWork(testNode, "owner", jobs[i].ID, offers[i].Worker, offers[i].Revision, h.inputs, fixtureWorkerProof(h, offers[i]), workHardware(h.now))
			results <- err
		}(i)
	}
	group.Wait()
	close(results)
	success, refused := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrCapacity) {
			refused++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || refused != 1 {
		t.Fatalf("overbooked memory: %d admitted %d refused", success, refused)
	}
}

func TestWorkAdmissionRefusesStaleUnknownChangedContextAndIncarnation(t *testing.T) {
	cases := map[string]func(*harness, *WorkOffer, *hostmetrics.Snapshot){
		"stale metrics": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			s.ObservedAt = h.now.Add(-time.Minute)
			s.ExpiresAt = h.now.Add(-15 * time.Second)
		},
		"future metrics": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			s.ObservedAt = h.now.Add(6 * time.Second)
			s.ExpiresAt = s.ObservedAt.Add(hostmetrics.MaxAge)
		},
		"unknown cpu": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			s.CPU.Utilization = hostmetrics.Metric{Source: "unavailable", Reason: "unsupported"}
		},
		"unknown memory": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			s.Memory.Available = hostmetrics.Metric{Source: "unavailable", Reason: "unsupported"}
		},
		"wrong os":   func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) { s.OS = "darwin" },
		"wrong arch": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) { s.Arch = "arm64" },
		"stale offer": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			h.now = h.now.Add(121 * time.Second)
			*s = workHardware(h.now)
		},
		"changed offer": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) { _ = offerFixture(t, h, 1) },
		"different context": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			_, err := h.s.OfferWork(testNode, h.tokens[1], h.inputs, WorkerContext{Invocation: strings.Repeat("a", 32), Native: fixtureWorkNative(o.Worker), Instance: strings.Repeat("d", 64), BrokerRun: 1, ObservedAt: h.now, ExpiresAt: h.now.Add(10 * time.Second), Local: true, ExecutionHost: testNode, Worktree: h.inputs[1].Project.Worktree, Ref: o.Worker, Project: o.Project, ContextDigest: strings.Repeat("f", 64), HomeFilesystem: true}, true, 120)
			if err != nil {
				t.Fatal(err)
			}
			o.Revision++
		},
		"new process incarnation": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			h.inputs[1].Ref.Incarnation = strings.Repeat("f", 32)
		},
		"different project": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			p := *h.inputs[1].Project
			p.ID = "different-project"
			h.inputs[1].Project = &p
		},
		"withdrawn": func(h *harness, o *WorkOffer, s *hostmetrics.Snapshot) {
			_, err := h.s.OfferWork(testNode, h.tokens[1], h.inputs, WorkerContext{Invocation: strings.Repeat("a", 32), Native: fixtureWorkNative(o.Worker), Instance: strings.Repeat("d", 64), BrokerRun: 1, ObservedAt: h.now, ExpiresAt: h.now.Add(10 * time.Second), Local: true, ExecutionHost: testNode, Worktree: h.inputs[1].Project.Worktree, Ref: o.Worker, Project: o.Project, ContextDigest: o.ContextDigest, HomeFilesystem: true}, false, 120)
			if err != nil {
				t.Fatal(err)
			}
			o.Revision++
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			h, parent := workFixture(t)
			a := proposeFixture(t, h, parent, "candidate", workNeeds())
			offer := offerFixture(t, h, 1)
			hardware := workHardware(h.now)
			change(h, &offer, &hardware)
			if _, err := h.s.AdmitWork(testNode, "owner", a.ID, offer.Worker, offer.Revision, h.inputs, fixtureWorkerProof(h, offer), hardware); err == nil {
				t.Fatal("invalid placement admitted")
			}
		})
	}
}

func TestWorkDiskAndGPUCapacityAreBoundToObservedResource(t *testing.T) {
	now := time.Now().UTC()
	n := workNeeds()
	hw := workHardware(now)
	if _, err := assignmentCapacity(n, hw, false, nil, now); !errors.Is(err, ErrCapacity) {
		t.Fatal("home disk substituted for another filesystem", err)
	}
	n.GPUCount = 1
	n.GPUVRAMBytes = 6 << 30
	hw.GPUs = []hostmetrics.GPU{{ID: "GPU-one", Vendor: "nvidia", Model: "fixture", Utilization: workMetric(0), MemoryTotal: workMetric(8 << 30), MemoryUsed: workMetric(0)}}
	gpus, err := assignmentCapacity(n, hw, true, nil, now)
	if err != nil || !reflect.DeepEqual(gpus, []string{"GPU-one"}) {
		t.Fatal(gpus, err)
	}
	held := WorkAssignment{State: "reported", Spec: WorkSpec{Needs: n}, GPUs: gpus}
	if _, err = assignmentCapacity(n, hw, true, []WorkAssignment{held}, now); !errors.Is(err, ErrCapacity) {
		t.Fatal("overbooked reserved GPU memory", err)
	}
	hw.GPUs = append(hw.GPUs, hw.GPUs[0])
	if _, err = assignmentCapacity(n, hw, true, nil, now); !errors.Is(err, ErrCapacity) {
		t.Fatal("ambiguous duplicate GPU identity", err)
	}
}

func TestWorkReportsCannotBorrowAuthorityOrCompleteExecution(t *testing.T) {
	h, parent := workFixture(t)
	offer := offerFixture(t, h, 1)
	a := admitFixture(t, h, proposeFixture(t, h, parent, "owned", workNeeds()), offer)
	r := WorkReport{Request: "report-ownership", Assignment: a.ID, Fence: a.Fence, Action: "acknowledge"}
	for _, who := range []int{0, 2, 3} {
		if _, err := h.s.ReportWork(testNode, h.tokens[who], h.inputs, nil, r); !errors.Is(err, ErrUnauthorized) {
			t.Fatal(who, err)
		}
	}
	for _, action := range []string{"complete", "completed", "release", "transfer", "cancel"} {
		r.Action = action
		if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, nil, r); !errors.Is(err, ErrInvalid) {
			t.Fatal(action, err)
		}
	}
	r.Action = "running"
	if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, func() *WorkerContext { p := fixtureWorkerProof(h, offer); return &p }(), r); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal("running before explicit ACK", err)
	}
	r.Action = "acknowledge"
	r.Fence++
	if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, func() *WorkerContext { p := fixtureWorkerProof(h, offer); return &p }(), r); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal("stale fence authorized", err)
	}
	if _, err := h.s.ConfirmWorkStopped(testNode, "foreign", a.ID, offer.Worker, offer.Instance, a.Fence, fixtureWorkCompletion(h, a)); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, err := h.s.ConfirmWorkStopped(testNode, "owner", a.ID, offer.Worker, offer.Instance, a.Fence, fixtureWorkCompletion(h, a)); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal("stop before a result bypassed lifecycle", err)
	}
	if err := h.s.SetEnabled(testNode, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.s.WorkCandidates(testNode, "owner", parent.Project, h.inputs); !errors.Is(err, ErrDisabled) {
		t.Fatal(err)
	}
}

func TestMissingAssignmentHistoryCannotLookLikeAnEmptyQueue(t *testing.T) {
	h, parent := workFixture(t)
	_ = proposeFixture(t, h, parent, "history", workNeeds())
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Update(func(tx *bolt.Tx) error { return tx.DeleteBucket([]byte("work_assignments")) }); err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.LocalWork(testNode, h.tokens[1], h.inputs, 0); err == nil {
		t.Fatal("missing obligations silently became an empty queue")
	}
}

func TestWorkAssignmentReservesWorkspaceAcrossWorkerIdentities(t *testing.T) {
	h, parent := workFixture(t)
	shared := *h.inputs[1].Project
	shared.Worktree = h.inputs[0].Project.Worktree
	h.inputs[1].Project = &shared
	a := proposeFixture(t, h, parent, "same-worktree-one", workNeeds())
	b := proposeFixture(t, h, parent, "same-worktree-two", workNeeds())
	first := offerFixture(t, h, 0)
	second := offerFixture(t, h, 1)
	admitFixture(t, h, a, first)
	if _, err := h.s.AdmitWork(testNode, "owner", b.ID, second.Worker, second.Revision, h.inputs, fixtureWorkerProof(h, second), workHardware(h.now)); !errors.Is(err, ErrCapacity) {
		t.Fatal("different worker reused an occupied source worktree", err)
	}
}
func TestWorkAdmissionRechecksServerSourceProofAndClock(t *testing.T) {
	h, parent := workFixture(t)
	a := proposeFixture(t, h, parent, "recheck-proof", workNeeds())
	offer := offerFixture(t, h, 1)
	proof := fixtureWorkerProof(h, offer)
	proof.ContextDigest = strings.Repeat("f", 64)
	if _, err := h.s.AdmitWork(testNode, "owner", a.ID, offer.Worker, offer.Revision, h.inputs, proof, workHardware(h.now)); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal("changed source accepted with old offer", err)
	}
	proof = fixtureWorkerProof(h, offer)
	proof.Local = false
	if _, err := h.s.AdmitWork(testNode, "owner", a.ID, offer.Worker, offer.Revision, h.inputs, proof, workHardware(h.now)); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal("SSH proxy used local hardware", err)
	}
	h.now = h.now.Add(-time.Hour)
	if _, err := h.s.AdmitWork(testNode, "owner", a.ID, offer.Worker, offer.Revision, h.inputs, fixtureWorkerProof(h, offer), workHardware(h.now)); !errors.Is(err, ErrClock) {
		t.Fatal("clock rollback granted execution", err)
	}
}

func TestWorkAssignmentRejectsChangedNativeInvocationAndBrokerRun(t *testing.T) {
	for _, change := range []string{"native-instance", "broker-run"} {
		t.Run(change, func(t *testing.T) {
			h, parent := workFixture(t)
			a := proposeFixture(t, h, parent, "incarnation-fence", workNeeds())
			o := offerFixture(t, h, 1)
			proof := fixtureWorkerProof(h, o)
			changed := proof
			if change == "native-instance" {
				changed.Instance = strings.Repeat("f", 64)
			} else {
				changed.BrokerRun++
			}
			if _, err := h.s.AdmitWork(testNode, "owner", a.ID, o.Worker, o.Revision, h.inputs, changed, workHardware(h.now)); !errors.Is(err, ErrAssignmentConflict) {
				t.Fatalf("changed source admitted: %v", err)
			}
			a = admitFixture(t, h, a, o)
			report := WorkReport{Request: "incarnation-acknowledge", Assignment: a.ID, Fence: a.Fence, Action: "acknowledge"}
			if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report); err != nil {
				t.Fatal(err)
			}
			// Even an exact retained receipt cannot authenticate a replacement CLI/run.
			if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &changed, report); !errors.Is(err, ErrAssignmentConflict) {
				t.Fatalf("changed source replayed receipt: %v", err)
			}
			h.inputs[1].BrokerRun++
			if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report); !errors.Is(err, ErrAssignmentConflict) {
				t.Fatalf("old proof crossed current broker run: %v", err)
			}
		})
	}
}

func TestWorkAssignmentCannotUseOriginalParentsWorktree(t *testing.T) {
	h, parent := workFixture(t)
	a := proposeFixture(t, h, parent, "isolated-destination", workNeeds())
	if a.SourceWorktree != "/work/parent" {
		t.Fatal("lost source workspace", a)
	}
	project := *h.inputs[1].Project
	project.Worktree = a.SourceWorktree
	h.inputs[1].Project = &project
	offer := offerFixture(t, h, 1)
	if _, err := h.s.AdmitWork(testNode, "owner", a.ID, offer.Worker, offer.Revision, h.inputs, fixtureWorkerProof(h, offer), workHardware(h.now)); !errors.Is(err, ErrCapacity) {
		t.Fatal("worker could edit original parent's workspace", err)
	}
}
