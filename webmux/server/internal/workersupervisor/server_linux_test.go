//go:build linux

package workersupervisor

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

type fakeLifetime struct {
	id             executiondomain.Identity
	frozen         bool
	freezes, stops int
	stopErr        error
	events         *[]string
}

func (f *fakeLifetime) Identity() executiondomain.Identity { return f.id }
func (f *fakeLifetime) Freeze(context.Context) error {
	f.freezes++
	f.frozen = true
	*f.events = append(*f.events, "freeze")
	return nil
}
func (f *fakeLifetime) CheckFrozen() error {
	if !f.frozen {
		return ErrRetained
	}
	return nil
}
func (f *fakeLifetime) Stop(context.Context) (executiondomain.StopReceipt, error) {
	f.stops++
	*f.events = append(*f.events, "stop")
	if f.stopErr != nil {
		return executiondomain.StopReceipt{}, f.stopErr
	}
	return executiondomain.StopReceipt{Source: f.id, VerifiedAt: time.Now().UTC(), Verification: "pinned-cgroup-removed-after-manager-stop", Frozen: f.frozen}, nil
}
func (*fakeLifetime) Close() error { return nil }

func digest(raw []byte) string { value := sha256.Sum256(raw); return hex.EncodeToString(value[:]) }

func TestDiscardUnpublishedReviewRequiresItsLaunchCapability(t *testing.T) {
	s, domain, binding, events := supervisorFixture(t)
	key := strings.Repeat("a", 32)
	if _, err := s.discardReview(key); !errors.Is(err, ErrInvalid) {
		t.Fatal("an ordinary worker accepted review discard", err)
	}
	s.reviewDiscardSHA = digest([]byte(key))
	bindReviewLifetime(t, s)
	if _, err := s.discardReview(strings.Repeat("b", 32)); !errors.Is(err, ErrInvalid) {
		t.Fatal("a foreign capability accepted review discard", err)
	}
	s.state.Binding = &binding.Binding
	if _, err := s.discardReview(key); !errors.Is(err, ErrRetained) {
		t.Fatal("a worker bound to a handoff accepted review discard", err)
	}
	s.state.Binding = nil
	state, err := s.discardReview(key)
	if err != nil || state.Phase != "review-discarded" || state.Receipt == nil || state.Receipt.Source != domain.id {
		t.Fatal("unpublished worker was not retired", state, err)
	}
	if _, err := s.discardReview(key); err != nil || domain.stops != 1 {
		t.Fatal("discard replay dispatched another stop", err)
	}
	want := []string{"persist:review-discard-pending", "stop", "persist:review-discarded"}
	if !reflect.DeepEqual(*events, want) {
		t.Fatalf("discard order: %v, want %v", *events, want)
	}
}

func TestDiscardUnpublishedReviewRetainsUncertainStop(t *testing.T) {
	s, domain, _, _ := supervisorFixture(t)
	key := strings.Repeat("a", 32)
	s.reviewDiscardSHA = digest([]byte(key))
	bindReviewLifetime(t, s)
	domain.stopErr = executiondomain.ErrUncertain
	for range 2 {
		if _, err := s.discardReview(key); !errors.Is(err, ErrRetained) {
			t.Fatal("discard did not retain an uncertain stop", err)
		}
	}
	if domain.stops != 1 || s.state.Phase != "review-discard-uncertain" || s.state.Receipt != nil {
		t.Fatal("uncertain discard was retried or recorded as successful")
	}
}

func TestVerifyDiscardedNativeReview(t *testing.T) {
	s, _, binding, _ := supervisorFixture(t)
	key := strings.Repeat("a", 32)
	s.reviewDiscardSHA = digest([]byte(key))
	s.state.InputProxy = true
	owner := bindReviewLifetime(t, s)
	binary := strings.Repeat("a", 64)
	spec := executiondomain.Spec{Command: []string{"/bin/codex", "app-server", "--listen", "unix://" + filepath.Join(s.directory, "native.sock")}, Dir: s.directory}
	config := launch{Contract: Contract, ID: s.state.ID, SHA256: binary, Spec: spec, Token: strings.Repeat("b", 64), InputSocket: "/tmp/native.sock", ReviewDiscardSHA: s.reviewDiscardSHA}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := exclusive(s.directory, "launch.json", raw); err != nil {
		t.Fatal(err)
	}
	state, err := s.discardReview(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeState(s.directory, state); err != nil {
		t.Fatal(err)
	}
	verify := func() (Ticket, error) { return VerifyDiscardedNativeReview(s.directory, spec, binary) }
	if _, err := verify(); !errors.Is(err, ErrRetained) {
		t.Fatal("a held controller lock qualified", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if proof, err := verify(); err != nil || proof.ID != config.ID {
		t.Fatal("could not read exact discarded launch after controller exit", proof, err)
	}
	if _, err := VerifyDiscardedNativeReview(s.directory, spec, strings.Repeat("c", 64)); !errors.Is(err, ErrRetained) {
		t.Fatal("a different binary qualified", err)
	}
	for name, change := range map[string]func(*State){
		"pending":       func(s *State) { s.Phase = "review-discard-pending" },
		"uncertain":     func(s *State) { s.Phase = "review-discard-uncertain" },
		"wrong ticket":  func(s *State) { s.ID = strings.Repeat("f", 32) },
		"wrong domain":  func(s *State) { s.Receipt.Source.Inode++ },
		"empty receipt": func(s *State) { s.Receipt = nil },
		"unverified":    func(s *State) { s.Receipt.Verification = "pid-missing" },
		"handoff":       func(s *State) { s.Binding = &binding.Binding },
		"fenced":        func(s *State) { s.InputFenced = true },
	} {
		t.Run(name, func(t *testing.T) {
			changed, receipt := state, *state.Receipt
			changed.Receipt = &receipt
			change(&changed)
			if err := writeState(s.directory, changed); err != nil {
				t.Fatal(err)
			}
			if _, err := verify(); !errors.Is(err, ErrRetained) {
				t.Fatal("an invalid stop qualified", err)
			}
		})
	}
	if err := writeState(s.directory, state); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(s.directory, reviewLifetimeFile)
	if err := os.WriteFile(marker, []byte{1}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verify(); !errors.Is(err, ErrRetained) {
		t.Fatal("publication qualified despite an otherwise valid discard", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if _, err := verify(); !errors.Is(err, ErrRetained) {
		t.Fatal("missing publication marker was treated as empty", err)
	}
}

func bindReviewLifetime(t *testing.T, s *supervisor) *ReviewLifetime {
	t.Helper()
	lifetime, err := HoldReviewLifetime(s.directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lifetime.Close() })
	owner, err := observeReviewLifetime(s.root)
	if err != nil {
		t.Fatal(err)
	}
	s.reviewOwner = owner
	t.Cleanup(func() { _ = owner.Close() })
	return lifetime
}

func TestReviewControllerExitRespectsPublication(t *testing.T) {
	for _, test := range []struct {
		name       string
		publishing bool
		stops      int
	}{{"unpublished", false, 1}, {"publishing", true, 0}} {
		t.Run(test.name, func(t *testing.T) {
			s, domain, _, _ := supervisorFixture(t)
			owner := bindReviewLifetime(t, s)
			if s.checkReviewOwner() || domain.stops != 0 {
				t.Fatal("a live review controller was mistaken for a dead owner")
			}
			if test.publishing {
				if err := owner.BeginPublication(); err != nil {
					t.Fatal(err)
				}
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
			if !s.checkReviewOwner() || domain.stops != test.stops {
				t.Fatalf("after controller exit: phase %q, stops %d", s.state.Phase, domain.stops)
			}
		})
	}
}

func supervisorFixture(t *testing.T) (*supervisor, *fakeLifetime, request, *[]string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "capsules"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	events := []string{}
	unit := "webmux-work-" + strings.Repeat("a", 32) + ".service"
	domain := &fakeLifetime{id: executiondomain.Identity{Unit: unit, Invocation: strings.Repeat("b", 32), Boot: "boot-one", Group: "/private/" + unit, Device: 30, Inode: 400}, events: &events}
	binding := Binding{Handoff: "checkpoint-handoff", Task: strings.Repeat("c", 64), Scope: strings.Repeat("d", 64), NativeInstance: strings.Repeat("e", 64), Fence: 4}
	accounting := []byte(`{"fixture":"goal/accounting bytes"}`)
	manifest := handoffcheckpoint.Manifest{Contract: handoffcheckpoint.Contract, Binding: handoffcheckpoint.Binding{Task: binding.Task, ScopeSHA256: binding.Scope, NativeIncarnation: binding.NativeInstance}, AccountingSHA256: digest(accounting)}
	metadata, _ := json.Marshal(manifest)
	var capsule bytes.Buffer
	writer := tar.NewWriter(&capsule)
	for _, file := range []struct {
		name string
		raw  []byte
	}{{"manifest.json", metadata}, {"context/accounting.json", accounting}} {
		if err := writer.WriteHeader(&tar.Header{Name: file.name, Mode: 0600, Size: int64(len(file.raw)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(file.raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	in := request{Binding: binding, Checkpoint: digest(capsule.Bytes()), Accounting: digest(accounting)}
	if err := os.WriteFile(filepath.Join(dir, "capsules", in.Checkpoint+".tar"), capsule.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	s := &supervisor{ctx: context.Background(), directory: dir, root: root, token: strings.Repeat("f", 64), domain: domain, state: State{Contract: Contract, ID: strings.Repeat("1", 32), Phase: "running", Domain: domain.id}, done: make(chan struct{})}
	s.save = func(state State) error {
		events = append(events, "persist:"+state.Phase)
		return writeState(dir, state)
	}
	return s, domain, in, &events
}

func freezeAndSeal(t *testing.T, s *supervisor, in request) {
	t.Helper()
	if _, err := s.operation("freeze", request{Binding: in.Binding}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.operation("seal", in); err != nil {
		t.Fatal(err)
	}
}

func TestSupervisorPersistsBeforeEffectsAndDoesNotReplayStop(t *testing.T) {
	s, domain, in, events := supervisorFixture(t)
	if _, err := s.operation("stop", in); err == nil || domain.stops != 0 {
		t.Fatal("stop preceded frozen sealed checkpoint", err)
	}
	freezeAndSeal(t, s, in)
	state, err := s.operation("stop", in)
	if err != nil || !state.stopped(Ticket{ID: s.state.ID}) || domain.stops != 1 {
		t.Fatal(state, err, domain.stops)
	}
	first := state
	state, err = s.operation("stop", in)
	if err != nil || !reflect.DeepEqual(first, state) || domain.stops != 1 {
		t.Fatal("lost response replayed native stop", state, err, domain.stops)
	}
	want := []string{"persist:freeze-pending", "freeze", "persist:frozen", "persist:sealed", "persist:stop-pending", "stop", "persist:stopped"}
	if !reflect.DeepEqual(*events, want) {
		t.Fatal("effect/journal ordering", *events)
	}
	client := &Client{ticket: Ticket{ID: state.ID, Directory: s.directory}}
	root, err := os.OpenRoot(client.ticket.Directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var durable State
	if readPrivate(root, "state.json", &durable) != nil || !reflect.DeepEqual(durable, first) {
		t.Fatal("acknowledged stop was not retained", durable)
	}
}

func TestSupervisorFailedIntentWritesAndAmbiguousStopNeverAdmitCompletion(t *testing.T) {
	for _, kind := range []string{"freeze-intent", "stop-intent", "stop-unknown", "receipt-write"} {
		t.Run(kind, func(t *testing.T) {
			s, domain, in, _ := supervisorFixture(t)
			original := s.save
			if kind == "freeze-intent" {
				s.save = func(State) error { return errors.New("disk full") }
				if _, err := s.operation("freeze", request{Binding: in.Binding}); err == nil || domain.freezes != 0 {
					t.Fatal("freeze crossed failed journal", err)
				}
				return
			}
			freezeAndSeal(t, s, in)
			switch kind {
			case "stop-intent":
				s.save = func(State) error { return errors.New("disk full") }
			case "stop-unknown":
				domain.stopErr = context.DeadlineExceeded
			case "receipt-write":
				s.save = func(state State) error {
					if state.Phase == "stopped" {
						return errors.New("disk full")
					}
					return original(state)
				}
			}
			if _, err := s.operation("stop", in); err == nil {
				t.Fatal("uncertain operation returned verified receipt")
			}
			if kind == "stop-intent" && domain.stops != 0 {
				t.Fatal("native stop preceded its durable intent")
			}
			if state, err := s.snapshot(); err == nil && state.stopped(Ticket{ID: state.ID}) {
				t.Fatal("unpersisted/unknown stop became usable", state)
			}
			if kind == "stop-unknown" {
				if _, err := s.operation("stop", in); err == nil || domain.stops != 1 {
					t.Fatal("ambiguous native stop was resent", err, domain.stops)
				}
			}
			if kind == "receipt-write" {
				s.save = original
				state, err := s.snapshot()
				if err != nil || !state.stopped(Ticket{ID: state.ID}) || domain.stops != 1 {
					t.Fatal("receipt persistence reconciliation resent stop", state, err, domain.stops)
				}
			}
		})
	}
}

func TestSupervisorRejectsDifferentBindingMissingAndChangedCheckpoint(t *testing.T) {
	for _, kind := range []string{"task", "scope", "fence", "native", "missing", "changed", "accounting", "thawed"} {
		t.Run(kind, func(t *testing.T) {
			s, domain, in, _ := supervisorFixture(t)
			if _, err := s.operation("freeze", request{Binding: in.Binding}); err != nil {
				t.Fatal(err)
			}
			changed := in
			switch kind {
			case "task":
				changed.Binding.Task = strings.Repeat("2", 64)
			case "scope":
				changed.Binding.Scope = strings.Repeat("2", 64)
			case "fence":
				changed.Binding.Fence++
			case "native":
				changed.Binding.NativeInstance = strings.Repeat("2", 64)
			case "missing":
				os.Remove(filepath.Join(s.directory, "capsules", in.Checkpoint+".tar"))
			case "changed":
				os.WriteFile(filepath.Join(s.directory, "capsules", in.Checkpoint+".tar"), []byte("changed"), 0600)
			case "accounting":
				changed.Accounting = strings.Repeat("2", 64)
			case "thawed":
				domain.frozen = false
			}
			if _, err := s.operation("seal", changed); err == nil || domain.stops != 0 {
				t.Fatal("invalid seal admitted", kind, err)
			}
		})
	}
}

func TestSupervisorRechecksCapsuleBeforeStopping(t *testing.T) {
	s, domain, in, _ := supervisorFixture(t)
	freezeAndSeal(t, s, in)
	file := filepath.Join(s.directory, "capsules", in.Checkpoint+".tar")
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("storage changed after seal"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.operation("stop", in); err == nil || domain.stops != 0 {
		t.Fatal("source stopped with a damaged checkpoint", err)
	}
}

func TestSupervisorRequiresLocalUIDAndCapability(t *testing.T) {
	s, domain, _, _ := supervisorFixture(t)
	for _, kind := range []string{"missing", "wrong", "foreign-uid", "duplicate", "valid"} {
		r := httptest.NewRequest("GET", "http://local-supervisor/v1/state", nil)
		r = r.WithContext(context.WithValue(r.Context(), peerKey{}, kind != "foreign-uid"))
		if kind != "missing" {
			r.Header.Set("Authorization", "Bearer "+s.token)
		}
		if kind == "wrong" {
			r.Header.Set("Authorization", "Bearer wrong")
		}
		if kind == "duplicate" {
			r.Header.Add("Authorization", "Bearer "+s.token)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		want := 401
		if kind == "valid" {
			want = 200
		}
		if w.Code != want || strings.Contains(w.Body.String(), s.token) || domain.freezes != 0 || domain.stops != 0 {
			t.Fatal("local capability boundary", kind, w.Code, w.Body.String())
		}
	}
}
