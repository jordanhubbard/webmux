package sessionprotocol

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func reservationsFixture(t *testing.T) (Reservations, []byte) {
	t.Helper()
	raw := []byte(`{"contract":"cooperating-session-reservations/v1","application_id":"omni-codex","catalog":"codex","complete":true,"excluded_session_ids":["legacy-private"],"private_roots":["/private/personal","/private/voice"]}`)
	value, err := DecodeReservations(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value, raw
}
func TestReservationsRejectIncompleteAmbiguousOrUnboundedEvidence(t *testing.T) {
	_, raw := reservationsFixture(t)
	var base map[string]any
	_ = json.Unmarshal(raw, &base)
	for name, patch := range map[string]map[string]any{
		"incomplete": {"complete": false}, "null": {"private_roots": nil},
		"root": {"private_roots": []string{"/"}}, "relative": {"private_roots": []string{"private"}},
		"unclean": {"private_roots": []string{"/private/../other"}}, "control": {"excluded_session_ids": []string{"x\n"}},
		"oversized-id":  {"excluded_session_ids": []string{string(make([]byte, 201))}},
		"wrong-catalog": {"catalog": "codex/remote"}, "actor": {"owner": "claimed"},
	} {
		t.Run(name, func(t *testing.T) {
			input := map[string]any{}
			for k, v := range base {
				input[k] = v
			}
			for k, v := range patch {
				input[k] = v
			}
			wire, _ := json.Marshal(input)
			if _, err := DecodeReservations(wire); err == nil {
				t.Fatal("accepted invalid evidence")
			}
		})
	}
	for _, bad := range [][]byte{
		append(append([]byte{}, raw...), raw...),
		append([]byte(`{"complete":false,`), raw[1:]...),
		append([]byte(`{"complete":false,`), raw[1:]...),
		append([]byte{0xff}, raw...),
		make([]byte, MaxReservationsBytes+1),
		[]byte(strings.Replace(string(raw), "legacy-private", `\ud800`, 1)),
		[]byte(strings.Replace(string(raw), "legacy-private", `\udc00`, 1)),
	} {
		if _, err := DecodeReservations(bad); err == nil {
			t.Fatal("accepted ambiguous wire evidence")
		}
	}
}
func TestReservationsExcludeNativeMarkersLegacyIDsAndSymlinkedPrivateWorkspaces(t *testing.T) {
	r, _ := reservationsFixture(t)
	resolver := func(path string) (string, error) {
		if path == "/alias/private" {
			return "/private/personal/thread", nil
		}
		if path == "/unavailable" {
			return "", errors.New("unavailable")
		}
		return path, nil
	}
	for _, item := range []struct {
		id, source, cwd string
		private         bool
		unavailable     bool
	}{
		{"new", "cooperating.private.v1:omni-codex:personal:opaque", "", true, false},
		{"new", "cooperating.private.v99:unknown", "", true, false},
		{"new", "cooperating.private.malformed", "", true, false},
		{"legacy-private", "", "", true, false},
		{"legacy-unknown", "", "/private/voice", true, false},
		{"legacy-unknown", "", "/private/personal/thread", true, false},
		{"legacy-unknown", "", "/alias/private", true, false},
		{"ordinary", "", "/private/personal-neighbor", false, false},
		{"ordinary", "codex-tui", "/work/project", false, false},
		{"unknown", "", "", false, true},
		{"unknown", "", "/unavailable", false, true},
	} {
		private, err := r.Excludes(item.id, item.source, item.cwd, resolver)
		if private != item.private || (err != nil) != item.unavailable {
			t.Fatalf("%+v: private=%v err=%v", item, private, err)
		}
	}
	if _, err := r.Excludes("ordinary", "", "/work/project", nil); err == nil {
		t.Fatal("skipped real path classification")
	}
	r.Complete = false
	if _, err := r.Excludes("legacy-private", "", "", resolver); err == nil {
		t.Fatal("incomplete evidence accepted")
	}
}
