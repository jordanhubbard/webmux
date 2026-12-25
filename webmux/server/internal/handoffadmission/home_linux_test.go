//go:build linux

package handoffadmission

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

func homeFixture(t *testing.T) (plane.MigrationAdmission, handoffpolicy.Worker) {
	t.Helper()
	// MkdirTemp creates a mode-0700 root even with a group-writable umask.
	allocated, err := os.MkdirTemp("", "webmux-admission-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(allocated) })
	base, err := filepath.EvalSymlinks(allocated)
	if err != nil {
		t.Fatal(err)
	}
	w := handoffpolicy.Worker{Binary: "/usr/bin/true", AccountHome: base, TemplateHome: filepath.Join(base, "template"), WorkRoot: filepath.Join(base, "work"), RuntimeRoot: filepath.Join(base, "run")}
	for _, dir := range []string{w.TemplateHome, w.WorkRoot, w.RuntimeRoot} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(w.Binary)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	w.BinarySHA256 = hex.EncodeToString(sum[:])
	if err = os.WriteFile(filepath.Join(w.TemplateHome, "config.toml"), []byte("# local native template\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(w.TemplateHome, "auth.json"), []byte("local-fixture-auth-only"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(w.TemplateHome, "history.jsonl"), []byte("unrelated local native history"), 0600); err != nil {
		t.Fatal(err)
	}
	source := plane.Ref{Node: strings.Repeat("a", 32), Owner: "owner", Session: "codex:original-thread", Incarnation: strings.Repeat("c", 32)}
	p := plane.MigrationProposal{Contract: plane.MigrationProposalContract, Task: strings.Repeat("1", 64), Project: "repository:original", Owner: "owner", Source: source, Spec: plane.TaskSpec{Key: "original", Scope: "Retain original task", Original: source, ExecutionHost: source.Node, Transport: "native-codex", Runtime: "codex", NativeSession: "original-thread", NativeTask: "goal:100", NativeRevision: strings.Repeat("d", 64), NativeIncarnation: strings.Repeat("c", 64)}, Route: plane.HandoffSourceRoute{Peer: "destination", Node: strings.Repeat("b", 32), Owner: "owner", TLSKey: strings.Repeat("e", 64)}, Policy: strings.Repeat("f", 64)}
	raw, _ = json.Marshal([]any{p.Task, p.Project, p.Owner, p.Source, p.Spec, p.Route, p.Policy, p.Automatic})
	sum = sha256.Sum256(raw)
	p.ID = hex.EncodeToString(sum[:])
	p.Destination = plane.Ref{Node: p.Route.Node, Owner: p.Owner, Session: "handoff:" + p.ID, Incarnation: p.ID[:32]}
	route := plane.HandoffSourceRoute{Peer: "source", Node: source.Node, Owner: p.Owner, TLSKey: strings.Repeat("9", 64)}
	r := plane.MigrationAdmission{Proposal: p, SourceRoute: route, Launch: Paths(w, p.ID, route), Configuration: strings.Repeat("8", 64), Created: time.Now().UTC()}
	if !r.Valid() {
		t.Fatal("invalid admission fixture")
	}
	return r, w
}
func TestPrivateNativeHomeCopiesOnlyLocalConfigurationAndReconciles(t *testing.T) {
	r, w := homeFixture(t)
	allow := func() error { return nil }
	ctx := context.Background()
	first, err := Prepare(ctx, r, w, allow)
	if err != nil || len(first) != 64 {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(r.Launch.NativeHome, "auth.json"))
	if err != nil || string(raw) != "local-fixture-auth-only" {
		t.Fatal("local auth not provisioned", err)
	}
	if _, err = os.Stat(filepath.Join(r.Launch.NativeHome, "history.jsonl")); !os.IsNotExist(err) {
		t.Fatal("copied unrelated history")
	}
	record, err := os.ReadFile(filepath.Join(r.Launch.NativeHome, "handoff-context.json"))
	if err != nil || bytes.Contains(record, raw) {
		t.Fatal("context disclosed auth bytes", err)
	}
	if err = os.WriteFile(filepath.Join(w.TemplateHome, "auth.json"), []byte("changed-template"), 0600); err != nil {
		t.Fatal(err)
	}
	again, err := Prepare(ctx, r, w, allow)
	if err != nil || first != again {
		t.Fatal("retained prepared context changed", err)
	}
	if err = os.WriteFile(filepath.Join(r.Launch.NativeHome, "auth.json"), []byte("tampered-private-context"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Prepare(ctx, r, w, allow); err == nil {
		t.Fatal("changed prepared context overwritten")
	}
}
func TestPrivateNativeHomeRejectsRevocationLinksHistoryAndWrongPin(t *testing.T) {
	for _, kind := range []string{"revoked", "auth-link", "wrong-pin", "foreign-history", "unsafe-template"} {
		t.Run(kind, func(t *testing.T) {
			r, w := homeFixture(t)
			allow := func() error { return nil }
			switch kind {
			case "revoked":
				allow = func() error { return plane.ErrUnauthorized }
			case "auth-link":
				if err := os.Remove(filepath.Join(w.TemplateHome, "auth.json")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(w.TemplateHome, "config.toml"), filepath.Join(w.TemplateHome, "auth.json")); err != nil {
					t.Fatal(err)
				}
			case "wrong-pin":
				w.BinarySHA256 = strings.Repeat("0", 64)
				r.Launch.BinarySHA256 = w.BinarySHA256
			case "foreign-history":
				if err := os.MkdirAll(r.Launch.NativeHome, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(r.Launch.NativeHome, "history.jsonl"), []byte("existing native work"), 0600); err != nil {
					t.Fatal(err)
				}
			case "unsafe-template":
				if err := os.Chmod(w.TemplateHome, 0777); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Prepare(context.Background(), r, w, allow); err == nil {
				t.Fatal("unsafe native home prepared", kind)
			} else if kind == "unsafe-template" && !errors.Is(err, ErrPrivatePaths) {
				t.Fatal("private path prerequisite not classified", err)
			}
		})
	}
}
