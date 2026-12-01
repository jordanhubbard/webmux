//go:build !windows

package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/session"
)

func TestSessionAPIIncludesProgramStatusForOwnerOnly(t *testing.T) {
	s, handler := fixture(t, "local")
	owner := responseToken(t, request(handler, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	requireStatus(t, request(handler, "POST", "/api/auth/register", `{"username":"other","password":"other-password"}`, owner), 201)
	other := responseToken(t, request(handler, "POST", "/api/auth/login", `{"username":"other","password":"other-password"}`, ""))
	created, err := s.sessions.Create("owner", session.CreateRequest{Hostname: "localhost", Username: "owner", Transport: "exec", ExecCommand: `printf '\033]7501;state=working:progress=40:app=rex\007'; sleep 30`})
	if err != nil {
		t.Fatal(err)
	}
	var one struct {
		ProgramStatus map[string]any `json:"program_status"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for one.ProgramStatus == nil {
		if time.Now().After(deadline) {
			t.Fatal("program_status never appeared")
		}
		time.Sleep(10 * time.Millisecond)
		w := request(handler, "GET", "/api/sessions/"+created.ID, "", owner)
		requireStatus(t, w, 200)
		_ = json.Unmarshal(w.Body.Bytes(), &one)
	}
	if one.ProgramStatus["state"] != "working" || one.ProgramStatus["progress"] != float64(40) || one.ProgramStatus["app"] != "rex" || one.ProgramStatus["source"] != "reported" || one.ProgramStatus["stale"] != false {
		t.Fatalf("status %v", one.ProgramStatus)
	}
	var list []struct {
		ID            string         `json:"id"`
		ProgramStatus map[string]any `json:"program_status"`
	}
	w := request(handler, "GET", "/api/sessions", "", owner)
	requireStatus(t, w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].ProgramStatus["state"] != "working" {
		t.Fatalf("list %s (%v)", w.Body.String(), err)
	}
	requireStatus(t, request(handler, "GET", "/api/sessions/"+created.ID, "", other), 404)
	w = request(handler, "GET", "/api/sessions", "", other)
	requireStatus(t, w, 200)
	if w.Body.String() != "[]\n" && w.Body.String() != "[]" {
		t.Fatalf("other owner sees %s", w.Body.String())
	}
}
