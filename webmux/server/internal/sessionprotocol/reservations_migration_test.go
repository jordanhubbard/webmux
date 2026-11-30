package sessionprotocol

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestMigratedReservationsDenyRetiredNamespacesBeforeResolution(t *testing.T) {
	raw := []byte(`{"contract":"cooperating-session-reservations/v2","application_id":"omni-codex","catalog":"codex","complete":true,"excluded_session_ids":[],"private_roots":[],"excluded_path_prefixes":["/retired/private"]}`)
	r, err := DecodeReservations(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{"/retired/private", "/retired/private/thread", "/retired/private/../private/thread"} {
		excluded, e := r.Excludes("old", "user", cwd, func(string) (string, error) {
			t.Fatal("retired namespace required filesystem access")
			return "", errors.New("missing")
		})
		if e != nil || !excluded {
			t.Fatal("retired namespace became visible")
		}
	}
	for _, cwd := range []string{"/retired/private-neighbor", "/work/project"} {
		excluded, e := r.Excludes("public", "user", cwd, func(p string) (string, error) { return p, nil })
		if e != nil || excluded {
			t.Fatal("component-boundary neighbor excluded")
		}
	}
	excluded, e := r.Excludes("alias", "user", "/alias", func(string) (string, error) { return "/retired/private/thread", nil })
	if e != nil || !excluded {
		t.Fatal("resolved alias bypassed retired exclusion")
	}
	if _, e = r.Excludes("missing", "user", "/missing", func(string) (string, error) { return "", errors.New("missing") }); e == nil {
		t.Fatal("unresolved cwd classified public")
	}
	if _, e = r.Excludes("missing", "user", "/work/project", nil); e == nil {
		t.Fatal("omitted cwd resolution")
	}
	wire, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = DecodeReservations(wire); e != nil {
		t.Fatal("v2 did not roundtrip")
	}
}

func TestMigratedReservationsRefuseAmbiguousOrUnsupportedExclusions(t *testing.T) {
	_, v1 := reservationsFixture(t)
	base := strings.Replace(string(v1), ReservationsContract, MigratedReservationsContract, 1)
	add := func(value string) []byte {
		return []byte(strings.TrimSuffix(base, "}") + `,"excluded_path_prefixes":` + value + `}`)
	}
	for name, raw := range map[string][]byte{
		"missing": []byte(base), "null": add(`null`), "empty": add(`[]`), "relative": add(`["relative"]`),
		"root": add(`["/"]`), "unclean": add(`["/private/../other"]`), "control": add(`["/private\n"]`),
		"unicode": add(`["/private\ud800"]`), "not-array": add(`"/private"`),
		"v1-extra":  []byte(strings.TrimSuffix(string(v1), "}") + `,"excluded_path_prefixes":[]}`),
		"future":    []byte(strings.Replace(string(add(`["/retired"]`)), MigratedReservationsContract, "cooperating-session-reservations/v3", 1)),
		"duplicate": []byte(strings.TrimSuffix(string(add(`["/retired"]`)), "}") + `,"excluded_path_prefixes":["/other"]}`),
		"too-many":  add(`["/a","/b","/c","/d","/e","/f","/g","/h","/i","/j","/k","/l","/m","/n","/o","/p","/q"]`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, e := DecodeReservations(raw); e == nil {
				t.Fatal("unsafe migrated reservation accepted")
			}
		})
	}
}
