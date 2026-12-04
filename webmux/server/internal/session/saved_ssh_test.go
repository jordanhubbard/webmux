package session

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func TestSavedSSHInitialLaunchCapturesKeyAndKeepsItOutOfSessionJSON(t *testing.T) {
	b, _, _ := fixture(t)
	path := "/private/owned-key-fixture"
	called := 0
	b.launch = func(request terminal.LaunchRequest, password string) (process, error) {
		called++
		if request.ResolvedKeyPath == nil || *request.ResolvedKeyPath != path || request.Hostname != "owned.example" || request.KeyID != "stored-key" || password != "" {
			t.Fatal("saved launch selection changed")
		}
		return fake(), nil
	}
	checks := 0
	result, err := b.Create("owner", CreateRequest{Hostname: "owned.example", Username: "worker", Transport: "ssh", KeyID: "stored-key", ResolvedKeyPath: &path, AuthorizeFirstLaunch: func() error { checks++; return nil }})
	if err != nil || called != 1 || checks != 1 {
		t.Fatal("saved launch failed", err, called, checks)
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), path) || strings.Contains(string(raw), "ResolvedKeyPath") || strings.Contains(string(raw), "AuthorizeFirstLaunch") {
		t.Fatal("private launch selection was persisted")
	}
}
func TestSavedSSHAuthorityMustRemainValidAfterProviderPreparation(t *testing.T) {
	b, _, _ := fixture(t)
	called := 0
	b.launch = func(terminal.LaunchRequest, string) (process, error) { called++; return fake(), nil }
	value, err := b.Create("owner", CreateRequest{Hostname: "owned.example", Username: "worker", Transport: "ssh", AuthorizeFirstLaunch: func() error { return errors.New("fixture revoked") }})
	if err != nil {
		t.Fatal(err)
	}
	if called != 0 || value.State != "error" {
		t.Fatal("revoked saved launch started a process", called, value.State)
	}
}

func TestDeniedSavedSSHFirstLaunchCannotReplayAfterControllerRestart(t *testing.T) {
	b, store, initialLaunches := fixture(t)
	denied, err := b.Create("owner", CreateRequest{
		Hostname: "denied.invalid", Username: "owner", Transport: "ssh",
		AuthorizeFirstLaunch: func() error { return errors.New("fixture selection revoked") },
	})
	if err != nil || denied.State != "error" {
		t.Fatal("fixture first launch was not denied", err, denied.State)
	}
	select {
	case <-initialLaunches:
		t.Fatal("denied first launch created a process")
	default:
	}
	legacy, err := b.Create("owner", CreateRequest{Hostname: "legacy.invalid", Username: "owner", Transport: "ssh"})
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	restored := make(chan string, 4)
	next, err := newBroker(store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(request terminal.LaunchRequest, _ string) (process, error) {
		restored <- request.SessionID
		return fake(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	if err = next.Restore(); err != nil {
		t.Fatal(err)
	}
	legacyRestored := false
	for {
		select {
		case id := <-restored:
			if id == denied.ID {
				t.Fatal("denied saved SSH first launch replayed after controller restart")
			}
			if id != legacy.ID || legacyRestored {
				t.Fatal("unexpected restored session", id)
			}
			legacyRestored = true
		default:
			if !legacyRestored {
				t.Fatal("ordinary authorized SSH restoration was lost")
			}
			return
		}
	}
}

func TestPendingSavedSSHFirstLaunchCheckpointCannotReplayBeforeAuthorization(t *testing.T) {
	b, store, _ := fixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	type outcome struct {
		value Session
		err   error
	}
	created := make(chan outcome, 1)
	go func() {
		value, err := b.Create("owner", CreateRequest{
			Hostname: "authorized.invalid", Username: "owner", Transport: "ssh",
			AuthorizeFirstLaunch: func() error { close(entered); <-release; return nil },
		})
		created <- outcome{value, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first-launch authorization was not reached")
	}
	// Model the normal checkpoint while provider/authorization work is outside
	// the broker lock. A crash must not turn this pending request into a replay.
	b.mu.Lock()
	err := b.persistLocked()
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint document
	if err = store.ReadSessions(&checkpoint); err != nil {
		t.Fatal(err)
	}
	if len(checkpoint.Sessions) != 1 || checkpoint.Sessions[0].Persistent {
		t.Fatal("pending saved SSH authorization checkpoint permits automatic replay")
	}
	unblock()
	select {
	case result := <-created:
		if result.err != nil || !result.value.Persistent {
			t.Fatal("authorized ordinary SSH persistence was lost", result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("authorized first launch did not complete")
	}
}
