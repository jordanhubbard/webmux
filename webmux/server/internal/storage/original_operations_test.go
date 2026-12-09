package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func originalTestStore(t *testing.T) *Store {
	t.Helper()
	s := &Store{Home: t.TempDir()}
	if err := os.Mkdir(filepath.Join(s.Home, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InitializeOriginalOperations(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}
func originalTestInput() OriginalAdmission {
	return OriginalAdmission{Scope: strings.Repeat("a", 64), RequestID: "request:owned", Digest: strings.Repeat("b", 64), NativeID: "native:first", Context: `{"kind":"owned-fixture"}`}
}
func TestOriginalAdmissionPersistsNativeIdentityAndDoesNotReplayAcrossStores(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	calls := 0
	admitted, err := s.AdmitOriginal(context.Background(), input, func() error { calls++; return nil })
	if err != nil || admitted.Disposition != "admitted" || calls != 1 {
		t.Fatal("first admission failed", err)
	}
	replacement := &Store{Home: s.Home}
	input.NativeID = "native:unused"
	again, err := replacement.AdmitOriginal(context.Background(), input, func() error { calls++; return nil })
	if err != nil || again != admitted || calls != 1 {
		t.Fatal("original native identity was replaced", err)
	}
	observed, err := replacement.ReadOriginal(context.Background(), input.Scope, input.RequestID)
	if err != nil || observed != admitted {
		t.Fatal("original receipt unavailable", err)
	}
	input.Digest = strings.Repeat("c", 64)
	if _, err = replacement.AdmitOriginal(context.Background(), input, func() error { calls++; return nil }); !errors.Is(err, ErrOriginalConflict) || calls != 1 {
		t.Fatal("conflicting payload admitted", err)
	}
	input = originalTestInput()
	input.Context = `{"kind":"changed"}`
	if _, err = replacement.AdmitOriginal(context.Background(), input, func() error { calls++; return nil }); !errors.Is(err, ErrOriginalConflict) || calls != 1 {
		t.Fatal("changed original context admitted", err)
	}
}
func TestOriginalAdmissionScopesSameRequestIDAndDoesNotExposeOtherOwnerOriginal(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	if _, err := s.AdmitOriginal(context.Background(), input, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	input.Scope = strings.Repeat("c", 64)
	input.NativeID = "native:other"
	if _, err := s.ReadOriginal(context.Background(), input.Scope, input.RequestID); !errors.Is(err, ErrOriginalNotFound) {
		t.Fatal("cross-scope receipt escaped", err)
	}
	value, err := s.AdmitOriginal(context.Background(), input, func() error { return nil })
	if err != nil || value.NativeID != "native:other" {
		t.Fatal("independent owner operation conflated", err)
	}
}
func TestOriginalAdmissionUncertainEffectNeverRunsAgain(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	calls := 0
	value, err := s.AdmitOriginal(context.Background(), input, func() error { calls++; return errors.New("native outcome unknown") })
	if err != nil || value.Disposition != "uncertain" {
		t.Fatal("uncertainty lost", err)
	}
	for i := 0; i < 3; i++ {
		fresh := &Store{Home: s.Home}
		again, err := fresh.AdmitOriginal(context.Background(), input, func() error { calls++; return nil })
		if err != nil || again.Disposition != "uncertain" || calls != 1 {
			t.Fatal("uncertain original was repeated", err)
		}
	}
}
func TestOriginalAdmissionConcurrentStoresPerformExactlyOneNativeEffect(t *testing.T) {
	s := originalTestStore(t)
	var calls atomic.Int32
	var group sync.WaitGroup
	for i := 0; i < 12; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			store := &Store{Home: s.Home}
			input := originalTestInput()
			input.NativeID = fmt.Sprintf("native:%d", i)
			value, err := store.AdmitOriginal(context.Background(), input, func() error { calls.Add(1); time.Sleep(2 * time.Millisecond); return nil })
			if err != nil || value.Disposition != "admitted" {
				t.Error("concurrent original unavailable", err)
			}
		}(i)
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatal("concurrent admissions repeated native creation", calls.Load())
	}
}
func TestOriginalAdmissionLockWaitHonorsDeadlineAndCancellationAfterEffectSettlesOriginal(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	entered := make(chan struct{})
	finish := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.AdmitOriginal(context.Background(), input, func() error { close(entered); <-finish; return nil })
		done <- err
	}()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	other := input
	other.RequestID = "waiting"
	_, err := (&Store{Home: s.Home}).AdmitOriginal(ctx, other, func() error { t.Error("expired waiter started native effect"); return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error("lock wait ignored deadline", err)
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	input.RequestID = "cancelled-after-effect"
	value, err := s.AdmitOriginal(ctx2, input, func() error { cancel2(); return nil })
	if err != nil || value.Disposition != "admitted" {
		t.Fatal("request cancellation erased original admission", err)
	}
	observed, err := s.ReadOriginal(context.Background(), input.Scope, input.RequestID)
	if err != nil || observed.Disposition != "admitted" {
		t.Fatal("post-cancellation readback lost admission", err)
	}
}
func TestOriginalAdmissionCrashChild(t *testing.T) {
	home := os.Getenv("WEBMUX_ORIGINAL_ADMISSION_CHILD")
	if home == "" {
		return
	}
	s := &Store{Home: home}
	_, _ = s.AdmitOriginal(context.Background(), originalTestInput(), func() error { os.Exit(23); return nil })
	os.Exit(24)
}
func TestOriginalAdmissionProcessDeathRetainsUncertainOriginal(t *testing.T) {
	s := originalTestStore(t)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestOriginalAdmissionCrashChild$")
	child.Env = append(os.Environ(), "WEBMUX_ORIGINAL_ADMISSION_CHILD="+s.Home)
	err = child.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatal("fixture did not die after durable reservation", err)
	}
	value, err := s.ReadOriginal(context.Background(), originalTestInput().Scope, originalTestInput().RequestID)
	if err != nil || value.Disposition != "uncertain" {
		t.Fatal("crashed admission disappeared", err)
	}
	_, err = s.AdmitOriginal(context.Background(), originalTestInput(), func() error { t.Fatal("crashed original repeated"); return nil })
	if err != nil {
		t.Fatal(err)
	}
}
func TestOriginalAdmissionFailureSavingOutcomeCannotReplayNativeEffect(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	data := filepath.Join(s.Home, "data", "original-operations.yaml")
	held := data + ".retained"
	value, err := s.AdmitOriginal(context.Background(), input, func() error {
		if err := os.Rename(data, held); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(data, 0700); err != nil {
			t.Fatal(err)
		}
		return nil
	})
	if !errors.Is(err, ErrOriginalUnavailable) || value.Disposition != "uncertain" {
		t.Fatal("lost outcome became success", err)
	}
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(held, data); err != nil {
		t.Fatal(err)
	}
	_, err = (&Store{Home: s.Home}).AdmitOriginal(context.Background(), input, func() error { t.Fatal("native effect repeated after outcome save failure"); return nil })
	if err != nil {
		t.Fatal(err)
	}
}
func TestOriginalAdmissionRequiredMarkerSurvivesDataLossAndRefusesEmptyFallback(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	if _, err := s.AdmitOriginal(context.Background(), input, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	// Only this deliberately owned fixture's data directory is removed.
	if err := os.RemoveAll(filepath.Join(s.Home, "data")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(s.Home, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := (&Store{Home: s.Home}).AdmitOriginal(context.Background(), input, func() error { t.Fatal("missing journal was reinitialized"); return nil })
	if !errors.Is(err, ErrOriginalUnavailable) {
		t.Fatal("data loss did not close admission", err)
	}
}
func TestOriginalAdmissionRejectsMalformedMissingAndPublicJournal(t *testing.T) {
	for _, mode := range []string{"missing-marker", "duplicate-version", "unknown-field", "public-data", "linked-data"} {
		t.Run(mode, func(t *testing.T) {
			if runtime.GOOS == "windows" && (mode == "public-data" || mode == "linked-data") {
				t.Skip("requires native Windows ACL/symlink fixture")
			}
			s := originalTestStore(t)
			input := originalTestInput()
			if _, err := s.AdmitOriginal(context.Background(), input, func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(s.Home, "original-operations.required.yaml")
			data := filepath.Join(s.Home, "data", "original-operations.yaml")
			switch mode {
			case "missing-marker":
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
			case "duplicate-version", "unknown-field":
				raw, err := os.ReadFile(data)
				if err != nil {
					t.Fatal(err)
				}
				extra := "\nversion: 1\n"
				if mode == "unknown-field" {
					extra = "\nunknown: true\n"
				}
				if err := os.WriteFile(data, append(raw, []byte(extra)...), 0600); err != nil {
					t.Fatal(err)
				}
			case "public-data":
				if err := os.Chmod(data, 0644); err != nil {
					t.Fatal(err)
				}
			case "linked-data":
				held := data + ".retained"
				if err := os.Rename(data, held); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(held, data); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := (&Store{Home: s.Home}).ReadOriginal(context.Background(), input.Scope, input.RequestID); !errors.Is(err, ErrOriginalUnavailable) {
				t.Fatal("malformed authoritative state was accepted", err)
			}
		})
	}
}
func TestOriginalAdmissionBoundsCapacityWithoutForgettingOldOriginals(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	for i := 0; i < originalLimit; i++ {
		next := input
		next.RequestID = fmt.Sprintf("request:%d", i)
		if _, err := s.AdmitOriginal(context.Background(), next, func() error { return errors.New("unknown") }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AdmitOriginal(context.Background(), input, func() error { t.Fatal("full journal admitted an effect"); return nil }); !errors.Is(err, ErrOriginalCapacity) {
		t.Fatal("capacity was not bounded", err)
	}
	input.RequestID = "request:0"
	if _, err := s.AdmitOriginal(context.Background(), input, func() error { t.Fatal("old uncertainty was forgotten"); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestOriginalAdmissionNeverBootstrapsMissingAuthorityFromARequest(t *testing.T) {
	s := originalTestStore(t)
	for _, path := range []string{filepath.Join(s.Home, "original-operations.required.yaml"), filepath.Join(s.Home, "data", "original-operations.yaml")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AdmitOriginal(context.Background(), originalTestInput(), func() error { t.Fatal("missing authority started an effect"); return nil }); !errors.Is(err, ErrOriginalUnavailable) {
		t.Fatal("request initialized new authority", err)
	}
	if _, err := os.Lstat(filepath.Join(s.Home, "original-operations.required.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing required marker was recreated", err)
	}
}

func TestOriginalAdmissionKnownRejectionSurvivesRestartWithoutEffectOrReconciliation(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	calls := 0
	rejected, err := s.AdmitOriginal(context.Background(), input, func() error {
		calls++
		return errors.Join(ErrOriginalRejected, errors.New("fixture refused before native entry"))
	})
	if err != nil || rejected.Disposition != "rejected" || calls != 1 {
		t.Fatal("known denial not retained", err)
	}
	fresh := &Store{Home: s.Home}
	again, err := fresh.AdmitOriginal(context.Background(), input, func() error { calls++; return nil })
	if err != nil || again != rejected || calls != 1 {
		t.Fatal("known denial replayed", err)
	}
	observed, err := fresh.ReconcileOriginal(context.Background(), input.Scope, input.RequestID, func(OriginalAdmission) bool { t.Error("known rejection asked for admission proof"); return true })
	if err != nil || observed != rejected {
		t.Fatal("rejection disposition changed", err)
	}
	input.Digest = strings.Repeat("c", 64)
	if _, err = fresh.AdmitOriginal(context.Background(), input, func() error { calls++; return nil }); !errors.Is(err, ErrOriginalConflict) || calls != 1 {
		t.Fatal("rejected identity reused", err)
	}
}

func TestOriginalReturnedNativeIDIsDurableWithoutReplay(t *testing.T) {
	for _, kind := range []string{"acknowledged", "lost", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			s := originalTestStore(t)
			input := originalTestInput()
			calls := 0
			effect := func() (string, error) {
				calls++
				switch kind {
				case "lost":
					return "", errors.New("lost reply")
				case "invalid":
					return "", nil
				}
				return "native:allocated", nil
			}
			first, err := s.AdmitOriginalResult(context.Background(), input, effect)
			if err != nil {
				t.Fatal(err)
			}
			want := "uncertain"
			if kind == "acknowledged" {
				want = "admitted"
				if first.NativeID != "native:allocated" {
					t.Fatal("native result not retained")
				}
			}
			if first.Disposition != want {
				t.Fatal("wrong disposition", first.Disposition)
			}
			other := &Store{Home: s.Home}
			again, err := other.AdmitOriginalResult(context.Background(), input, effect)
			if err != nil || again != first || calls != 1 {
				t.Fatal("original replayed or result lost", err, calls)
			}
		})
	}
}

func TestReturnedNativeIDSurvivesFailedSettlementReadbackInProcess(t *testing.T) {
	s := originalTestStore(t)
	input := originalTestInput()
	data := filepath.Join(s.Home, "data", "original-operations.yaml")
	held := data + ".retained"
	first, err := s.AdmitOriginalResult(context.Background(), input, func() (string, error) {
		if e := os.Rename(data, held); e != nil {
			t.Fatal(e)
		}
		if e := os.Mkdir(data, 0700); e != nil {
			t.Fatal(e)
		}
		return "native:allocated", nil
	})
	if !errors.Is(err, ErrOriginalUnavailable) || first.NativeID != "native:allocated" || first.Disposition != "uncertain" {
		t.Fatal("ACK erased by settlement failure", err)
	}
	if e := os.Remove(data); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(held, data); e != nil {
		t.Fatal(e)
	}
	duplicate, err := s.AdmitOriginalResult(context.Background(), input, func() (string, error) { t.Fatal("replayed original"); return "", nil })
	if err != nil || duplicate != first {
		t.Fatal("known ACK regressed", err)
	}
	observed, err := s.ReadOriginal(context.Background(), input.Scope, input.RequestID)
	if err != nil || observed != first {
		t.Fatal("readback lost known ACK", err)
	}
	restarted, err := (&Store{Home: s.Home}).ReadOriginal(context.Background(), input.Scope, input.RequestID)
	if err != nil || restarted.Disposition != "uncertain" || restarted.NativeID == "native:allocated" {
		t.Fatal("restart invented durable ACK", err)
	}
	_, marker, _, err := s.originalPaths()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := loadOriginal(marker, data, false)
	if err != nil {
		t.Fatal(err)
	}
	key := originalKey(input.Scope, input.RequestID)
	changed := doc.Records[key]
	changed.NativeID = "native:contradictory"
	doc.Records[key] = changed
	if err := originalWrite(data, doc); err != nil {
		t.Fatal(err)
	}
	contradictory, err := s.ReadOriginal(context.Background(), input.Scope, input.RequestID)
	if !errors.Is(err, ErrOriginalUnavailable) || contradictory.NativeID != "" {
		t.Fatal("contradictory evidence became a positive ACK", err)
	}
	_, err = s.AdmitOriginalResult(context.Background(), input, func() (string, error) { t.Fatal("contradiction replayed effect"); return "", nil })
	if !errors.Is(err, ErrOriginalUnavailable) {
		t.Fatal("contradictory duplicate not closed", err)
	}

}
