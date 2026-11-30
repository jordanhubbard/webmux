//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func producer(t *testing.T, app string, ids, roots []string) ReservationSource {
	t.Helper()
	root, err := os.MkdirTemp("", "webmux-private-")
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	p := filepath.Join(root, "reservations.json")
	raw, err := json.Marshal(protocol.Reservations{Contract: protocol.ReservationsContract, ApplicationID: app, Catalog: "codex", Complete: true, ExcludedSessionIDs: ids, PrivateRoots: roots})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return ReservationSource{Path: p, ApplicationID: app}
}
func enrolled(t *testing.T, f *fixture, sources ...ReservationSource) *AuthorizedCatalog {
	t.Helper()
	value, err := NewAuthorizedCatalog(dial(t, f), Enrollment{WebMuxOwner: "owner", NativeUID: uint32(os.Geteuid()), Reservations: sources})
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func nativeThread(id, source, cwd string, ephemeral bool) map[string]any {
	return map[string]any{"id": id, "cwd": cwd, "threadSource": source, "createdAt": 42, "ephemeral": ephemeral, "name": "Fixture"}
}
func inventoryReply(rows ...map[string]any) string {
	raw, _ := json.Marshal(map[string]any{"id": 2, "result": map[string]any{"data": rows, "nextCursor": "continuation"}})
	return string(raw)
}
func allow() error { return nil }

func TestAuthorizedCatalogExcludesAllPrivateEvidence(t *testing.T) {
	workspace, err := os.MkdirTemp("", "webmux-roots-")
	if err != nil {
		t.Fatal(err)
	}
	workspace, err = filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(workspace) })
	private := filepath.Join(workspace, "private")
	public := filepath.Join(workspace, "public")
	alias := filepath.Join(workspace, "alias")
	for _, p := range []string{private, public} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Symlink(private, alias); e != nil {
		t.Fatal(e)
	}
	source := producer(t, "omni-codex", []string{"legacy"}, []string{private})
	other := producer(t, "another-app", []string{"another-private"}, []string{})
	reply := inventoryReply(
		nativeThread("visible", "user", public, false),
		nativeThread("legacy", "user", public, false),
		nativeThread("another-private", "user", public, false),
		nativeThread("atomic", "cooperating.private.v999:new-kind", public, false),
		nativeThread("lexical", "user", private, false),
		nativeThread("real-root", "user", alias, false),
		nativeThread("temporary", "user", public, true),
	)
	f := daemon(t, func(string, map[string]json.RawMessage) string { return reply })
	c := enrolled(t, f, source, other)
	page, e := c.List(context.Background(), "owner", "", allow)
	if e != nil {
		t.Fatal(e)
	}
	if len(page.Data) != 1 || page.Data[0].ID != "visible" {
		t.Fatalf("private data exposed: %d rows", len(page.Data))
	}
	if page.NextCursor == nil || *page.NextCursor != "continuation" || page.ObservedAtMS <= 0 || page.ReservationRevision == "" {
		t.Fatal("lost native continuation or freshness")
	}
}

func TestOwnerDenialNeverReadsNativeCatalog(t *testing.T) {
	f := daemon(t, func(string, map[string]json.RawMessage) string {
		t.Error("native request after denied owner")
		return ""
	})
	c := enrolled(t, f, producer(t, "omni-codex", []string{}, []string{}))
	for _, owner := range []string{"", "another-owner"} {
		if _, e := c.List(context.Background(), owner, "", allow); !errors.Is(e, ErrNotAuthorized) {
			t.Fatal(e)
		}
		if _, _, e := c.ReadThread(context.Background(), owner, "target", allow); !errors.Is(e, ErrNotAuthorized) {
			t.Fatal(e)
		}
	}
	if _, e := c.List(context.Background(), "owner", "", nil); !errors.Is(e, ErrNotAuthorized) {
		t.Fatal("missing grant assertion accepted")
	}
	if _, e := c.List(context.Background(), "owner", "", func() error { return ErrNotAuthorized }); !errors.Is(e, ErrNotAuthorized) {
		t.Fatal("revoked grant accepted")
	}
	for _, m := range f.methods() {
		if m != "initialize" && m != "initialized" {
			t.Fatal("denied catalog reached daemon")
		}
	}
}

func TestMissingOrUntrustedProducerNeverFallsBack(t *testing.T) {
	for _, kind := range []string{"missing", "mode", "symlink", "wrong-app", "wrong-catalog", "incomplete", "duplicate-json", "oversize"} {
		t.Run(kind, func(t *testing.T) {
			source := producer(t, "omni-codex", []string{}, []string{})
			raw, _ := os.ReadFile(source.Path)
			switch kind {
			case "missing":
				os.Remove(source.Path)
			case "mode":
				os.Chmod(source.Path, 0644)
			case "symlink":
				original := source.Path + ".original"
				os.Rename(source.Path, original)
				os.Symlink(original, source.Path)
			case "wrong-app":
				source.ApplicationID = "other-app"
			case "wrong-catalog":
				os.WriteFile(source.Path, []byte(strings.Replace(string(raw), `"catalog":"codex"`, `"catalog":"other"`, 1)), 0600)
			case "incomplete":
				os.WriteFile(source.Path, []byte(strings.Replace(string(raw), `"complete":true`, `"complete":false`, 1)), 0600)
			case "duplicate-json":
				os.WriteFile(source.Path, []byte(`{"contract":"x","contract":"y"}`), 0600)
			case "oversize":
				os.WriteFile(source.Path, []byte(strings.Repeat("x", protocol.MaxReservationsBytes+1)), 0600)
			}
			f := daemon(t, func(string, map[string]json.RawMessage) string {
				t.Error("untrusted producer reached daemon")
				return ""
			})
			c := enrolled(t, f, source)
			if _, e := c.List(context.Background(), "owner", "", allow); !errors.Is(e, ErrUnavailable) {
				t.Fatal("producer failure did not make catalog unavailable", e)
			}
		})
	}
}

func TestGrantAndProducerChangesWithholdLateReplies(t *testing.T) {
	for _, kind := range []string{"revoked", "producer-updated", "producer-missing"} {
		t.Run(kind, func(t *testing.T) {
			source := producer(t, "omni-codex", []string{}, []string{})
			var revoked atomic.Bool
			f := daemon(t, func(string, map[string]json.RawMessage) string {
				switch kind {
				case "revoked":
					revoked.Store(true)
				case "producer-updated":
					raw, _ := os.ReadFile(source.Path)
					os.WriteFile(source.Path, []byte(strings.Replace(string(raw), `"excluded_session_ids":[]`, `"excluded_session_ids":["late-private"]`, 1)), 0600)
				case "producer-missing":
					os.Remove(source.Path)
				}
				return inventoryReply(nativeThread("late-private", "user", "/owned", false))
			})
			c := enrolled(t, f, source)
			page, e := c.List(context.Background(), "owner", "", func() error {
				if revoked.Load() {
					return ErrNotAuthorized
				}
				return nil
			})
			if e == nil || len(page.Data) != 0 {
				t.Fatal("returned data across changed authority")
			}
		})
	}
}

func TestPrivateReadDoesNotDiscloseTarget(t *testing.T) {
	for _, kind := range []string{"legacy", "marker", "ephemeral"} {
		t.Run(kind, func(t *testing.T) {
			source := producer(t, "omni-codex", []string{}, []string{})
			marker := "user"
			ephemeral := false
			if kind == "legacy" {
				source = producer(t, "omni-codex", []string{"hidden"}, []string{})
			}
			if kind == "marker" {
				marker = "cooperating.private.future"
			}
			if kind == "ephemeral" {
				ephemeral = true
			}
			f := daemon(t, func(string, map[string]json.RawMessage) string {
				raw, _ := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"thread": nativeThread("hidden", marker, "/owned", ephemeral)}})
				return string(raw)
			})
			c := enrolled(t, f, source)
			thread, revision, e := c.ReadThread(context.Background(), "owner", "hidden", allow)
			if !errors.Is(e, ErrNotAuthorized) || thread.ID != "" || revision != "" {
				t.Fatal("private status disclosed")
			}
		})
	}
}

func TestEnrollmentRequiresExplicitOwnerUIDAndProducers(t *testing.T) {
	f := daemon(t, func(string, map[string]json.RawMessage) string { return "" })
	client := dial(t, f)
	good := Enrollment{WebMuxOwner: "owner", NativeUID: uint32(os.Geteuid()), Reservations: []ReservationSource{producer(t, "omni-codex", []string{}, []string{})}}
	for _, change := range []func(*Enrollment){
		func(e *Enrollment) { e.WebMuxOwner = "" },
		func(e *Enrollment) { e.NativeUID++ },
		func(e *Enrollment) { e.Reservations = nil },
		func(e *Enrollment) { e.Reservations = append(e.Reservations, e.Reservations[0]) },
		func(e *Enrollment) { e.Reservations[0].Path = "relative" },
	} {
		e := good
		e.Reservations = append([]ReservationSource{}, good.Reservations...)
		change(&e)
		if _, err := NewAuthorizedCatalog(client, e); err == nil {
			t.Fatal("invalid enrollment accepted")
		}
	}
	c, e := NewAuthorizedCatalog(client, good)
	if e != nil {
		t.Fatal(e)
	}
	good.Reservations[0].Path = "changed-by-caller"
	if reflect.DeepEqual(c.enrollment.Reservations, good.Reservations) {
		t.Fatal("caller mutated enrolled sources")
	}
}

func TestLegacyNullSourceStillAppliesPrivateIDs(t *testing.T) {
	source := producer(t, "omni-codex", []string{"legacy"}, []string{})
	public := nativeThread("public", "user", "/owned", false)
	public["threadSource"] = nil
	private := nativeThread("legacy", "user", "/owned", false)
	private["threadSource"] = nil
	f := daemon(t, func(string, map[string]json.RawMessage) string { return inventoryReply(public, private) })
	c := enrolled(t, f, source)
	page, err := c.List(context.Background(), "owner", "", allow)
	if err != nil || len(page.Data) != 1 || page.Data[0].ID != "public" {
		t.Fatal("legacy private exclusion failed", err)
	}
}

func TestCatalogRootReplacementWithholdsPendingMetadata(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(root, "private")
	public := filepath.Join(root, "public")
	for _, p := range []string{private, public} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	started, release := make(chan struct{}), make(chan struct{})
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		if method != "thread/read" {
			t.Error("unexpected native RPC")
			return ""
		}
		close(started)
		<-release
		raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(r["id"]), "result": map[string]any{"thread": nativeThread("public", "user", public, false)}})
		return string(raw)
	})
	c := enrolled(t, f, producer(t, "omni-codex", []string{}, []string{private}))
	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		thread, _, err := c.ReadThread(ctx, "owner", "public", allow)
		if thread.ID != "" {
			result <- errors.New("metadata escaped replaced private authority")
			return
		}
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("native metadata not started")
	}
	if err := os.Rename(private, private+"-retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-result; !errors.Is(err, ErrUnavailable) {
		t.Fatal("root replacement failed to fence pending metadata", err)
	}
}
