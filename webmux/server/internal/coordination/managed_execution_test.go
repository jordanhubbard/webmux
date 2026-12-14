package coordination

import (
	"errors"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	bolt "go.etcd.io/bbolt"
)

func managedFixture() ManagedExecution {
	return ManagedExecution{Owner: "owner", Thread: "thread-one", ThreadCreated: 100, NativeInstance: strings.Repeat("a", 64), Socket: "/private/worker/native.sock", Directory: "/workspace", NativeHome: "/private/native-home", PID: 123, StartTicks: "456", BinarySHA256: strings.Repeat("b", 64), Domain: executiondomain.Identity{Unit: "webmux-work-" + strings.Repeat("c", 32) + ".service", Invocation: strings.Repeat("d", 32), Boot: "boot-one", Group: "/private/domain", Device: 30, Inode: 900}}
}

func TestManagedExecutionClaimRetainedAcrossRestartAndModeChanges(t *testing.T) {
	home := t.TempDir()
	s := New(home)
	m := managedFixture()
	if err := s.RegisterManagedExecution(m); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterManagedExecution(m); err != nil {
		t.Fatal("identical claim could not reconcile", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = New(home)
	defer s.Close()
	s.Policy = func() bool { return false }
	rows, err := s.ManagedExecutions("owner")
	if err != nil || len(rows) != 1 || rows[0] != m || rows[0].Revision() != m.Revision() {
		t.Fatal("ownership lost on restart/terminal mode", rows, err)
	}
	if other, err := s.ManagedExecutions("another-owner"); err != nil || len(other) != 0 {
		t.Fatal("private ownership leaked", other, err)
	}
	if err := s.RegisterManagedExecution(m); !errors.Is(err, ErrDisabled) {
		t.Fatal("terminal mode admitted managed launch claim", err)
	}
}

func TestManagedExecutionClaimRejectsRebindingAndCrossOwnerDuplication(t *testing.T) {
	for _, kind := range []string{"peer", "boot", "native-instance", "another-thread", "another-owner", "another-socket", "invalid-unit", "invalid-path", "invalid-digest"} {
		t.Run(kind, func(t *testing.T) {
			s := New(t.TempDir())
			defer s.Close()
			m := managedFixture()
			if err := s.RegisterManagedExecution(m); err != nil {
				t.Fatal(err)
			}
			changed := m
			switch kind {
			case "peer":
				changed.PID++
			case "boot":
				changed.Domain.Boot = "new-boot"
			case "native-instance":
				changed.NativeInstance = strings.Repeat("e", 64)
			case "another-thread":
				changed.Thread = "thread-two"
			case "another-owner":
				changed.Owner = "other-owner"
			case "another-socket":
				changed.Socket = "/another/native.sock"
			case "invalid-unit":
				changed.Domain.Unit = "shared-tmux.service"
			case "invalid-path":
				changed.Directory = "/workspace/../elsewhere"
			case "invalid-digest":
				changed.BinarySHA256 = "unknown"
			}
			if err := s.RegisterManagedExecution(changed); !errors.Is(err, ErrManagedExecutionConflict) {
				t.Fatal("changed/duplicate claim admitted", kind, err)
			}
			rows, err := s.ManagedExecutions(m.Owner)
			if err != nil || len(rows) != 1 || rows[0] != m {
				t.Fatal("failed registration changed original claim", rows, err)
			}
		})
	}
}

func TestManagedExecutionCorruptionIsNotAnEmptyRegistry(t *testing.T) {
	s := New(t.TempDir())
	defer s.Close()
	if err := s.RegisterManagedExecution(managedFixture()); err != nil {
		t.Fatal(err)
	}
	db, err := s.openDatabase()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("managed_executions_v1")).Put([]byte("corrupt"), []byte(`{}`))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ManagedExecutions("owner"); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("corrupt claim silently discarded", err)
	}
}

func TestManagedExecutionInputFenceSurvivesRestartAndTerminalMode(t *testing.T) {
	h, proof, task := nativeRestartFixture(t)
	in := handoffInput(task)
	m := managedFixture()
	m.Domain = in.Domain
	if err := h.s.RegisterManagedExecution(m); err != nil {
		t.Fatal(err)
	}
	if err := h.s.ManagedExecutionWritable(m); err != nil {
		t.Fatal("ordinary owned input refused before handoff", err)
	}
	if _, err := h.s.BeginNativeHandoff(testNode, "owner", proof, in); err != nil {
		t.Fatal(err)
	}
	if err := h.s.ManagedExecutionWritable(m); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("ordinary input crossed durable handoff freeze", err)
	}
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Policy = func() bool { return false }
	if err := h.s.ManagedExecutionWritable(m); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("restart/mode change removed ordinary-input freeze", err)
	}
	if rows, err := h.s.ManagedExecutions("owner"); err != nil || len(rows) != 1 || rows[0] != m {
		t.Fatal("read-only routing metadata unavailable during handoff", rows, err)
	}
}

func TestManagedPeerReappearsAfterAnUnavailableObservation(t *testing.T) {
	h := fixture(t)
	managed := h.inputs[0]
	managed.Ref.Session = "codex:managed-claim"
	managed.Transport = ManagedCodexTransport
	inputs := append(append([]MemberInput(nil), h.inputs...), managed)
	assertPresence := func(rows []MemberInput, present bool) {
		t.Helper()
		view, err := h.s.AgentView(testNode, h.tokens[0], rows, 0)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, member := range view.Members {
			if member.Ref == managed.Ref && member.Active {
				found = true
			}
		}
		if found != present {
			t.Fatalf("managed member presence = %t, want %t", found, present)
		}
	}
	assertPresence(inputs, true)
	if _, err := h.s.Provision(testNode, managed); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("broker capability issued for a managed peer: %v", err)
	}
	assertPresence(h.inputs, false)
	assertPresence(inputs, true)
}
