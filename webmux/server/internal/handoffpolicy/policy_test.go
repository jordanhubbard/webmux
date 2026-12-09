package handoffpolicy

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

func policyFixture(t *testing.T) (*storage.Store, Policy) {
	t.Helper()
	s, err := storage.OpenFS(t.TempDir(), fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	return s, Policy{Source: true, Receive: true, Automatic: true, Peers: []string{"approved-peer"}, Validation: []handoffresult.Policy{{Contract: handoffresult.PolicyContract, Scope: strings.Repeat("a", 64), Seconds: 60, Checks: []handoffresult.Check{{Command: []string{"/usr/bin/python3", "-c", "assert True"}, BinarySHA256: strings.Repeat("b", 64)}}}}}
}
func TestPolicyRetainsExactValidationAcrossEditsAndRestart(t *testing.T) {
	s, p := policyFixture(t)
	initial, err := Load(s, "owner")
	if err != nil || initial.Source || initial.Receive || initial.Automatic {
		t.Fatal("unsafe default", err)
	}
	first, err := Update(s, "owner", initial.Revision, p)
	if err != nil || !first.Allows("approved-peer", true) || first.Allows("unknown-peer", false) {
		t.Fatal("policy", err)
	}
	if _, err = Update(s, "owner", initial.Revision, empty()); !errors.Is(err, ErrChanged) {
		t.Fatal("stale save", err)
	}
	original := p.Validation[0]
	p.Validation[0].Seconds = 120
	second, err := Update(s, "owner", first.Revision, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Update(s, "owner", second.Revision, empty()); err != nil {
		t.Fatal(err)
	}
	restarted, err := storage.OpenFS(s.Home, fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	current, err := Load(restarted, "owner")
	if err != nil || current.Source || current.Receive {
		t.Fatal("disabled policy not retained", err)
	}
	old, err := Validation(restarted, "owner", original.Digest())
	if err != nil || old.Digest() != original.Digest() || old.Seconds != 60 {
		t.Fatal("in-flight validation changed", err)
	}
	if _, err = Validation(restarted, "other", original.Digest()); !errors.Is(err, ErrDenied) {
		t.Fatal("foreign validation exposed", err)
	}
	if _, err = current.ForScope(original.Scope); !errors.Is(err, ErrDenied) {
		t.Fatal("disabled policy granted new work", err)
	}
	var d document
	if err = restarted.ReadConfig(File, &d); err != nil {
		t.Fatal(err)
	}
	r := d.Owners["owner"]
	v := r.Validation[original.Digest()]
	v.Seconds++
	r.Validation[original.Digest()] = v
	d.Owners["owner"] = r
	if err = restarted.WriteConfig(File, d); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(restarted, "owner"); !errors.Is(err, ErrPolicy) {
		t.Fatal("changed retained policy trusted", err)
	}
}
func TestPolicyConcurrentCASAndInvalidGrants(t *testing.T) {
	s, p := policyFixture(t)
	v, err := Load(s, "owner")
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := Update(s, "owner", v.Revision, p); results <- err }()
	}
	wg.Wait()
	close(results)
	success, changed := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrChanged) {
			changed++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || changed != 1 {
		t.Fatal("concurrent writers lost update", success, changed)
	}
	for _, kind := range []string{"automatic", "peers", "validation", "duplicate-peer", "duplicate-scope", "relative-command", "huge-command"} {
		t.Run(kind, func(t *testing.T) {
			_, bad := policyFixture(t)
			switch kind {
			case "automatic":
				bad.Source = false
			case "peers":
				bad.Peers = nil
			case "validation":
				bad.Validation = nil
			case "duplicate-peer":
				bad.Peers = append(bad.Peers, bad.Peers[0])
			case "duplicate-scope":
				bad.Validation = append(bad.Validation, bad.Validation[0])
			case "relative-command":
				bad.Validation[0].Checks[0].Command[0] = "python3"
			case "huge-command":
				bad.Validation[0].Checks[0].Command = append(bad.Validation[0].Checks[0].Command, strings.Repeat("x", 65537))
			}
			if bad.valid() {
				t.Fatal("invalid permissions/validation accepted")
			}
		})
	}
}
