//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

type templateFixture struct {
	mu                       sync.Mutex
	home, socket             string
	table                    json.RawMessage
	version, writes, reloads int
	lostReply, refuseWrite   bool
	lostReload               bool
	projectPolicy            bool
	afterRead                func()
	afterWrite               func()
}

func newTemplateFixture(t *testing.T) *templateFixture {
	t.Helper()
	s := &templateFixture{version: 1}
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		s.mu.Lock()
		defer s.mu.Unlock()
		var result any
		switch method {
		case "config/read":
			servers := map[string]json.RawMessage{}
			if s.table != nil {
				servers[workerbinding.SharedServer] = s.table
			}
			layers := []any{map[string]any{"name": map[string]any{"type": "user", "file": filepath.Join(s.home, "config.toml")}, "config": map[string]any{"mcp_servers": servers, "model": "owner-model"}, "version": fmt.Sprint(s.version)}}
			if s.projectPolicy {
				layers = append(layers, map[string]any{"name": map[string]any{"type": "project"}, "config": map[string]any{"mcp_servers": map[string]any{workerbinding.SharedServer: map[string]bool{"enabled": false}}}, "version": "project"})
			}
			result = map[string]any{"layers": layers}
			if s.afterRead != nil {
				s.afterRead()
			}
		case "config/batchWrite":
			s.writes++
			var p templateWriteParams
			if json.Unmarshal(r["params"], &p) != nil || p.ExpectedVersion != fmt.Sprint(s.version) || s.refuseWrite {
				return fmt.Sprintf(`{"id":%s,"error":{"code":-32000,"message":"version changed"}}`, r["id"])
			}
			if p.FilePath != filepath.Join(s.home, "config.toml") || p.ReloadUserConfig || len(p.Edits) != 1 || p.Edits[0].KeyPath != "mcp_servers."+workerbinding.SharedServer {
				t.Error("write escaped its template")
			}
			s.table, _ = json.Marshal(p.Edits[0].Value)
			s.version++
			if s.afterWrite != nil {
				s.afterWrite()
			}
			if s.lostReply {
				s.lostReply = false
				return fmt.Sprintf(`{"id":%s,"result":null}`, r["id"])
			}
			result = map[string]any{}
		case "config/mcpServer/reload":
			s.reloads++
			if s.lostReload {
				s.lostReload = false
				return fmt.Sprintf(`{"id":%s,"result":null}`, r["id"])
			}
			result = map[string]any{}
		default:
			t.Errorf("unexpected native call: %s", method)
		}
		raw, _ := json.Marshal(result)
		return fmt.Sprintf(`{"id":%s,"result":%s}`, r["id"], raw)
	})
	s.home = filepath.Dir(f.path)
	if err := os.WriteFile(filepath.Join(s.home, "config.toml"), []byte("# owner configuration\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.home, "app-server-control")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s.socket = filepath.Join(dir, "app-server-control.sock")
	if err := os.Symlink(f.path, s.socket); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *templateFixture) ensure(helper string, upgrade bool, permit func() error) error {
	helper = filepath.Join(s.home, strings.TrimPrefix(helper, "/"))
	if err := os.MkdirAll(filepath.Dir(helper), 0700); err != nil {
		return err
	}
	if _, err := os.Stat(helper); os.IsNotExist(err) {
		if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			return err
		}
	}
	return EnsureCoordinationTemplate(context.Background(), s.socket, s.home, s.home, helper, upgrade, permit)
}

func TestCoordinationTemplateManagedLifecycleDoesNotDowngradeOrAdoptOwnerEdits(t *testing.T) {
	s := newTemplateFixture(t)
	permit := func() error { return nil }
	if err := s.ensure("/release/old/webmux", false, permit); err != nil {
		t.Fatal(err)
	}
	if err := s.ensure("/release/new/webmux", true, permit); err != nil {
		t.Fatal(err)
	}
	if err := s.ensure("/release/old/webmux", false, permit); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	if s.writes != 2 || s.reloads != 1 || !strings.Contains(string(s.table), "/release/new/webmux") {
		t.Fatal("wrong lifecycle", s.writes, s.reloads, string(s.table))
	}
	s.table = []byte(`{"command":"/release/new/webmux","args":["coordinate","mcp"],"enabled":true}`)
	s.mu.Unlock()
	if err := s.ensure("/release/next/webmux", true, permit); err == nil {
		t.Fatal("owner edit overwritten")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writes != 2 {
		t.Fatal("mutated opted-out template")
	}
}

func TestCoordinationTemplateLostWriteReplyUsesReadbackWithoutReplay(t *testing.T) {
	s := newTemplateFixture(t)
	s.lostReply = true
	if err := s.ensure("/release/webmux", false, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writes != 1 || s.reloads != 0 {
		t.Fatal("mutation replayed", s.writes, s.reloads)
	}
	r, err := readTemplateRecord(s.home)
	if err != nil || r.Current == nil || r.Pending != nil {
		t.Fatal("intent not reconciled", r, err)
	}
}

func TestCoordinationTemplateInterruptedReloadRetainsIntentAcrossOldWrapper(t *testing.T) {
	s := newTemplateFixture(t)
	permit := func() error { return nil }
	if err := s.ensure("/release/old/webmux", false, permit); err != nil {
		t.Fatal(err)
	}
	s.lostReload = true
	if err := s.ensure("/release/new/webmux", true, permit); err == nil {
		t.Fatal("uncertain reload reported success")
	}
	if err := s.ensure("/release/old/webmux", false, permit); err != nil {
		t.Fatal(err)
	}
	r, err := readTemplateRecord(s.home)
	if err != nil || !r.Reload || r.Pending == nil {
		t.Fatal("launch erased interrupted upgrade", r, err)
	}
	if err := s.ensure("/release/new/webmux", true, permit); err != nil {
		t.Fatal(err)
	}
	r, err = readTemplateRecord(s.home)
	if err != nil || r.Reload || r.Pending != nil {
		t.Fatal("upgrade not reconciled", r, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writes != 2 || s.reloads != 2 {
		t.Fatal("configuration replayed or reload lost", s.writes, s.reloads)
	}
}

func TestCoordinationTemplateRevokedLostWriteDoesNotReconnectOrPanic(t *testing.T) {
	s := newTemplateFixture(t)
	var revoked atomic.Bool
	s.lostReply = true
	s.afterWrite = func() { revoked.Store(true) }
	err := s.ensure("/release/webmux", false, func() error {
		if revoked.Load() {
			return ErrNotAuthorized
		}
		return nil
	})
	if err == nil {
		t.Fatal("revoked configuration operation accepted")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writes != 1 || s.reloads != 0 {
		t.Fatal("revoked mutation replayed")
	}
}

func TestCoordinationTemplateRefusalsMakeNoMutation(t *testing.T) {
	for _, scenario := range []string{"unowned-collision", "deleted-owned", "project-policy", "revoked", "record-symlink"} {
		t.Run(scenario, func(t *testing.T) {
			s := newTemplateFixture(t)
			var revoked atomic.Bool
			permit := func() error {
				if revoked.Load() {
					return ErrNotAuthorized
				}
				return nil
			}
			want := templateSpec{"/release/webmux", []string{"coordinate", "mcp"}, false}
			switch scenario {
			case "unowned-collision":
				s.table, _ = json.Marshal(want)
			case "deleted-owned":
				if err := writeTemplateRecord(s.home, templateRecord{Contract: templateContract, Current: &want}); err != nil {
					t.Fatal(err)
				}
			case "project-policy":
				s.projectPolicy = true
			case "revoked":
				s.afterRead = func() { revoked.Store(true) }
			case "record-symlink":
				if err := os.Symlink(filepath.Join(s.home, "config.toml"), filepath.Join(s.home, templateRecordName)); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.ensure("/release/webmux", false, permit); err == nil {
				t.Fatal("unsafe registration accepted")
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.writes != 0 || s.reloads != 0 {
				t.Fatal("refusal mutated native config")
			}
		})
	}
}

func TestCoordinationTemplateStaleWriteDoesNotRetry(t *testing.T) {
	s := newTemplateFixture(t)
	s.refuseWrite = true
	if err := s.ensure("/release/webmux", false, func() error { return nil }); err == nil {
		t.Fatal("refused write accepted")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writes != 1 || s.table != nil {
		t.Fatal("stale write replayed")
	}
}

func TestCoordinationTemplateDifferentLaunchDoesNotErasePendingFirstInstall(t *testing.T) {
	s := newTemplateFixture(t)
	pending := templateSpec{"/previous/helper", []string{"coordinate", "mcp"}, false}
	if err := writeTemplateRecord(s.home, templateRecord{Contract: templateContract, Pending: &pending}); err != nil {
		t.Fatal(err)
	}
	if err := s.ensure("/new/helper", false, func() error { return nil }); err == nil {
		t.Fatal("unresolved first install replaced")
	}
	r, err := readTemplateRecord(s.home)
	if err != nil || r.Pending == nil || r.Pending.Command != pending.Command {
		t.Fatal("lost original write intent", r, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writes != 0 {
		t.Fatal("competing helper dispatched")
	}
}

func TestCoordinationTemplateRoleRejectsArbitraryConfigAndOrdinaryConnections(t *testing.T) {
	c := &Client{templateHome: "/private/codex", templateDir: "/work", templateHelper: "/release/webmux"}
	p := templateWriteParams{FilePath: "/private/codex/config.toml", ExpectedVersion: "version", Edits: []templateEdit{{"mcp_servers." + workerbinding.SharedServer, "replace", templateSpec{"/release/webmux", []string{"coordinate", "mcp"}, false}}}}
	if !c.validTemplateRPC("config/batchWrite", p) {
		t.Fatal("bounded write refused")
	}
	bad := p
	bad.Edits = append([]templateEdit(nil), p.Edits...)
	bad.Edits[0].KeyPath = "approval_policy"
	if c.validTemplateRPC("config/batchWrite", bad) {
		t.Fatal("arbitrary owner config allowed")
	}
	bad = p
	bad.FilePath = "/elsewhere/config.toml"
	if c.validTemplateRPC("config/batchWrite", bad) {
		t.Fatal("arbitrary path allowed")
	}
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		t.Error("ordinary metadata dispatched config RPC")
		return ""
	})
	ordinary := dial(t, f)
	var result json.RawMessage
	if err := ordinary.call(context.Background(), 32, "config/batchWrite", p, &result, func() error { return nil }); err != ErrProtocol {
		t.Fatal("metadata acquired config authority", err)
	}
}
