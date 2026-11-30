package session

import (
	"encoding/json"
	"errors"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
	"strings"
	"testing"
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
