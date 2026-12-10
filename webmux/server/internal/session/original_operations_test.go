package session

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func originalBrokerFixture(t *testing.T) (*Broker, *storage.Store, chan *fakeProcess) {
	t.Helper()
	broker, store, launched := fixture(t)
	if _, err := store.InitializeOriginalOperations(context.Background()); err != nil {
		t.Fatal(err)
	}
	return broker, store, launched
}
func originalCreateTestInput() OriginalCreate {
	return OriginalCreate{Namespace: "native-grant:owned", RequestID: "original:owned", Digest: strings.Repeat("a", 64), Context: `{"resource_kind":"connection"}`}
}
func originalCreateTestRequest() CreateRequest {
	return CreateRequest{Hostname: "owned.invalid", Port: 2222, Username: "owner", Transport: "ssh", AuthorizeFirstLaunch: func() error { return nil }}
}
func TestOriginalCreationRetainsReceiptWithoutReconnectingAfterRestart(t *testing.T) {
	b, store, launched := originalBrokerFixture(t)
	input := originalCreateTestInput()
	original, err := b.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil || original.Disposition != "admitted" {
		t.Fatal("original creation failed", err)
	}
	<-launched
	selected, err := b.NativeSelection("owner", original.NativeID)
	if err != nil || selected.Session.Persistent {
		t.Fatal("original was configured for automatic replay", err)
	}
	legacy, err := b.Create("owner", CreateRequest{Hostname: "legacy.invalid", Username: "owner", Transport: "ssh"})
	if err != nil || !legacy.Persistent {
		t.Fatal("legacy persistence changed", err)
	}
	<-launched
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	resumed := make(chan string, 4)
	next, err := newBroker(store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(request terminal.LaunchRequest, _ string) (process, error) {
		resumed <- request.SessionID
		return fake(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	if err = next.Restore(); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-resumed:
		if id != legacy.ID {
			t.Fatal("original creation auto-reconnected")
		}
	case <-time.After(time.Second):
		t.Fatal("legacy restore was lost")
	}
	select {
	case <-resumed:
		t.Fatal("another connection was started")
	default:
	}
	repeated, err := next.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil || repeated.NativeID != original.NativeID || repeated.Disposition != "admitted" {
		t.Fatal("original receipt lost", err)
	}
	select {
	case <-resumed:
		t.Fatal("receipt lookup repeated connection")
	default:
	}
}
func TestOriginalCreationOwnerAndGrantNamespacesRemainSeparate(t *testing.T) {
	b, _, launched := originalBrokerFixture(t)
	input := originalCreateTestInput()
	first, err := b.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	<-launched
	if _, err = b.OriginalCreation(context.Background(), "other", input.Namespace, input.RequestID); !errors.Is(err, storage.ErrOriginalNotFound) {
		t.Fatal("foreign owner learned original", err)
	}
	if _, err = b.OriginalCreation(context.Background(), "owner", "other-grant", input.RequestID); !errors.Is(err, storage.ErrOriginalNotFound) {
		t.Fatal("foreign grant learned original", err)
	}
	other, err := b.CreateOriginal(context.Background(), "other", input, originalCreateTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	<-launched
	if other.NativeID == first.NativeID {
		t.Fatal("native owner identities conflated")
	}
}
func TestOriginalCreationDeletionDoesNotForgetAdmissionOrCreateAnotherSession(t *testing.T) {
	b, _, launched := originalBrokerFixture(t)
	input := originalCreateTestInput()
	original, err := b.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil {
		t.Fatal(err)
	}
	<-launched
	if err = b.Delete("owner", original.NativeID); err != nil {
		t.Fatal(err)
	}
	repeated, err := b.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil || repeated.NativeID != original.NativeID || repeated.Disposition != "admitted" {
		t.Fatal("historical creation receipt disappeared", err)
	}
	if _, err = b.NativeSelection("owner", original.NativeID); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted session was recreated", err)
	}
	select {
	case <-launched:
		t.Fatal("deleted original repeated native launch")
	default:
	}
}
func TestOriginalCreationMissingAuthorityNeverReachesNativeLaunch(t *testing.T) {
	b, _, launched := originalBrokerFixture(t)
	input := originalCreateTestInput()
	for _, guard := range []func() error{nil, func() error { return errors.New("revoked") }} {
		request := originalCreateTestRequest()
		request.AuthorizeFirstLaunch = guard
		if _, err := b.CreateOriginal(context.Background(), "owner", input, request); err == nil {
			t.Fatal("missing authority accepted")
		}
	}
	select {
	case <-launched:
		t.Fatal("authority failure started native connection")
	default:
	}
	if _, err := b.OriginalCreation(context.Background(), "owner", input.Namespace, input.RequestID); !errors.Is(err, storage.ErrOriginalNotFound) {
		t.Fatal("preflight denial reserved native operation", err)
	}
}

type originalJournalWaitContext struct {
	context.Context
	onWait func()
}

func (ctx originalJournalWaitContext) Done() <-chan struct{} {
	ctx.onWait()
	return ctx.Context.Done()
}

func TestOriginalCreationConcurrentWaitDoesNotHoldBrokerLockAcrossLaunch(t *testing.T) {
	b, store, _ := originalBrokerFixture(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	launchReturning := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		close(entered)
		<-release
		process := fake()
		close(launchReturning)
		return process, nil
	}
	type result struct {
		receipt storage.OriginalAdmission
		err     error
	}
	original := originalCreateTestInput()
	done := make(chan result, 1)
	go func() {
		receipt, err := b.CreateOriginal(context.Background(), "owner", original, originalCreateTestRequest())
		done <- result{receipt, err}
	}()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var waited, brokerAvailable bool
	waiting := originalJournalWaitContext{ctx, sync.OnceFunc(func() {
		// The journal only selects on Done after finding its file lock busy.
		waited = true
		brokerAvailable = b.mu.TryLock()
		if brokerAvailable {
			b.mu.Unlock()
		}
	})}
	input := original
	input.RequestID = "other:waiting"
	_, err := b.CreateOriginal(waiting, "owner", input, originalCreateTestRequest())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error("waiting admission did not respect deadline", err)
	}
	if !waited {
		t.Error("competing admission did not reach the busy journal lock")
	} else if !brokerAvailable {
		t.Error("broker lock unavailable while the competing admission waited on the journal")
	}
	once.Do(func() { close(release) })
	failTimeout := func(phase string) {
		t.Helper()
		stack := make([]byte, 24<<10)
		n := runtime.Stack(stack, true)
		t.Fatalf("%s timed out (stack sample %d bytes)\n%s", phase, n, stack[:n])
	}
	select {
	case <-launchReturning:
	case <-time.After(time.Second):
		failTimeout("native launch return after fixture release")
	}
	// The lock assertion is made above while the journal is busy. Once the
	// launcher returns, waiting for an admitted receipt also includes storage
	// barriers such as CloseHandle on Windows before journal replacement.
	var receipt storage.OriginalAdmission
	select {
	case outcome := <-done:
		if outcome.err != nil || outcome.receipt.Disposition != "admitted" {
			t.Fatalf("original admission outcome = %q, error = %v", outcome.receipt.Disposition, outcome.err)
		}
		receipt = outcome.receipt
	case <-time.After(10 * time.Second):
		failTimeout("durable original receipt publication after launch returned")
	}
	reopened := &storage.Store{Home: store.Home}
	persisted, err := reopened.ReadOriginal(t.Context(), receipt.Scope, original.RequestID)
	if err != nil || persisted != receipt {
		t.Fatalf("original receipt did not survive a fresh store read: disposition = %q, error = %v", persisted.Disposition, err)
	}
	if _, err = reopened.ReadOriginal(t.Context(), receipt.Scope, input.RequestID); !errors.Is(err, storage.ErrOriginalNotFound) {
		t.Fatalf("timed-out competing admission left an original receipt: %v", err)
	}
}
func TestOriginalCreationLostOutcomeReconcilesOnlyExactDurableNativeIdentity(t *testing.T) {
	b, store, _ := originalBrokerFixture(t)
	data := filepath.Join(store.Home, "data", "original-operations.yaml")
	held := data + ".retained"
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		if err := os.Rename(data, held); err != nil {
			return nil, err
		}
		if err := os.Mkdir(data, 0700); err != nil {
			return nil, err
		}
		return fake(), nil
	}
	input := originalCreateTestInput()
	value, err := b.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if !errors.Is(err, storage.ErrOriginalUnavailable) || value.Disposition != "uncertain" {
		t.Fatal("lost outcome was reported confirmed", err)
	}
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(held, data); err != nil {
		t.Fatal(err)
	}
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		t.Fatal("recovery started another connection")
		return nil, errors.New("replay")
	}
	original, err := b.OriginalCreation(context.Background(), "owner", input.Namespace, input.RequestID)
	if err != nil || original.Disposition != "admitted" || original.NativeID != value.NativeID {
		t.Fatal("positive durable native admission was not reconciled", err)
	}
	repeated, err := b.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil || repeated.Disposition != "admitted" || repeated.NativeID != value.NativeID {
		t.Fatal("original outcome did not remain stable", err)
	}
}
func TestOriginalCreationMissingNativeSnapshotRemainsUnknown(t *testing.T) {
	b, store, _ := originalBrokerFixture(t)
	input := originalCreateTestInput()
	scope, err := originalCreateScope("owner", input.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.AdmitOriginal(context.Background(), storage.OriginalAdmission{Scope: scope, RequestID: input.RequestID,
		Digest: input.Digest, NativeID: "native:unobserved", Context: input.Context}, func() error { return errors.New("unknown") })
	if err != nil {
		t.Fatal(err)
	}
	// A forged in-memory row cannot supply durable native admission evidence.
	b.mu.Lock()
	b.entries[saved.NativeID] = &entry{value: Session{ID: saved.NativeID, Owner: "owner", State: "disconnected"}}
	b.order = append(b.order, saved.NativeID)
	b.mu.Unlock()
	observed, err := b.OriginalCreation(context.Background(), "owner", input.Namespace, input.RequestID)
	if err != nil || observed.Disposition != "uncertain" {
		t.Fatal("missing durable evidence became a positive receipt", err)
	}
}

func TestOriginalCreationCrashChild(t *testing.T) {
	home := os.Getenv("WEBMUX_ORIGINAL_CREATION_CRASH_HOME")
	if home == "" {
		return
	}
	broker, err := newBroker(&storage.Store{Home: home}, slog.New(slog.NewTextHandler(io.Discard, nil)), func(terminal.LaunchRequest, string) (process, error) { return fake(), nil })
	if err != nil {
		os.Exit(27)
	}
	original, err := broker.CreateOriginal(context.Background(), "owner", originalCreateTestInput(), originalCreateTestRequest())
	if err != nil || original.Disposition != "admitted" {
		os.Exit(28)
	}
	os.Exit(26)
}
func TestOriginalCreationProcessDeathDoesNotRestoreConnectionOrClaimConnectivity(t *testing.T) {
	parent, store, _ := originalBrokerFixture(t)
	if err := parent.Close(); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestOriginalCreationCrashChild$")
	child.Env = append(os.Environ(), "WEBMUX_ORIGINAL_CREATION_CRASH_HOME="+store.Home)
	err = child.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 26 {
		t.Fatal("fixture did not crash after original native admission", err)
	}
	calls := 0
	restored, err := newBroker(store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(terminal.LaunchRequest, string) (process, error) { calls++; return fake(), nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	if err = restored.Restore(); err != nil {
		t.Fatal(err)
	}
	input := originalCreateTestInput()
	original, err := restored.OriginalCreation(context.Background(), "owner", input.Namespace, input.RequestID)
	if err != nil || original.Disposition != "admitted" {
		t.Fatal("durable original was lost on process death", err)
	}
	session, err := restored.NativeSelection("owner", original.NativeID)
	if err != nil || session.Session.State != "disconnected" || session.Session.Persistent || calls != 0 {
		t.Fatal("restored original claimed a live connection or repeated launch", err)
	}
	repeated, err := restored.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil || repeated.NativeID != original.NativeID || calls != 0 {
		t.Fatal("original native admission was repeated after process death", err)
	}
}

func TestOriginalCreationClosedBrokerRetainsKnownRejectionWithoutLaunch(t *testing.T) {
	b, store, launched := originalBrokerFixture(t)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	input := originalCreateTestInput()
	rejected, err := b.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil || rejected.Disposition != "rejected" {
		t.Fatal("closed broker not a known rejection", err)
	}
	next, err := newBroker(store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(terminal.LaunchRequest, string) (process, error) {
		t.Error("rejected original launched after restart")
		return fake(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	again, err := next.CreateOriginal(context.Background(), "owner", input, originalCreateTestRequest())
	if err != nil || again != rejected {
		t.Fatal("restart lost original rejection", err)
	}
	observed, err := next.OriginalCreation(context.Background(), "owner", input.Namespace, input.RequestID)
	if err != nil || observed != rejected {
		t.Fatal("readback lost known rejection", err)
	}
	select {
	case <-launched:
		t.Fatal("closed broker launched")
	default:
	}
}
