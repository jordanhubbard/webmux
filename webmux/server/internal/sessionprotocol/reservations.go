package sessionprotocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const ReservationsContract = "cooperating-session-reservations/v1"
const MigratedReservationsContract = "cooperating-session-reservations/v2"

func IsReservationsContract(value string) bool {
	return value == ReservationsContract || value == MigratedReservationsContract
}

const PrivateThreadSourcePrefix = "cooperating.private."
const MaxReservationsBytes = 256 * 1024

var ErrReservationsUnavailable = errors.New("session_reservations_unavailable")

// Reservations excludes application-private native contexts. It never grants
// ownership, access or reachability. Consumers must require configured producers,
// authenticate the native catalog and recheck authorization independently.
type Reservations struct {
	Contract             string   `json:"contract"`
	ApplicationID        string   `json:"application_id"`
	Catalog              string   `json:"catalog"`
	Complete             bool     `json:"complete"`
	ExcludedSessionIDs   []string `json:"excluded_session_ids"`
	PrivateRoots         []string `json:"private_roots"`
	ExcludedPathPrefixes []string `json:"excluded_path_prefixes,omitempty"`
}

func privateLabel(s string) bool {
	if len(s) < 1 || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for _, c := range s {
		if c != '-' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}
func boundedPrivateText(s string, limit int) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}
func IsPrivateThreadSource(source string) bool {
	return strings.HasPrefix(source, PrivateThreadSourcePrefix)
}

// DecodeReservations refuses incomplete, duplicate, ambiguous and unbounded
// evidence. File ownership/mode and catalog binding belong to the native adapter.
func DecodeReservations(raw []byte) (Reservations, error) {
	var result Reservations
	fail := func() (Reservations, error) { return Reservations{}, ErrReservationsUnavailable }
	if len(raw) > MaxReservationsBytes || !utf8.Valid(raw) {
		return fail()
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return fail()
	}
	values := map[string]json.RawMessage{}
	for dec.More() {
		token, err = dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || len(values) >= 7 {
			return fail()
		}
		if _, exists := values[key]; exists {
			return fail()
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return fail()
		}
		values[key] = value
	}
	if token, err = dec.Token(); err != nil || token != json.Delim('}') {
		return fail()
	}
	if dec.Decode(&struct{}{}) != io.EOF || (len(values) != 6 && len(values) != 7) {
		return fail()
	}
	for _, key := range []string{"contract", "application_id", "catalog", "complete", "excluded_session_ids", "private_roots"} {
		if values[key] == nil || bytes.Equal(bytes.TrimSpace(values[key]), []byte("null")) {
			return fail()
		}
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if strict.Decode(&result) != nil || !validJSONUnicode(raw) || !IsReservationsContract(result.Contract) || !result.Complete ||
		!privateLabel(result.ApplicationID) || !privateLabel(result.Catalog) ||
		len(result.ExcludedSessionIDs) > 1024 || len(result.PrivateRoots) > 16 {
		return fail()
	}
	// v2 adds denial-only historical namespaces. Requiring a nonempty list
	// keeps v1 marshaling and the two exact wire shapes unambiguous.
	if result.Contract == MigratedReservationsContract {
		if len(values) != 7 || values["excluded_path_prefixes"] == nil ||
			bytes.Equal(bytes.TrimSpace(values["excluded_path_prefixes"]), []byte("null")) ||
			len(result.ExcludedPathPrefixes) < 1 || len(result.ExcludedPathPrefixes) > 16 {
			return fail()
		}
	} else if len(values) != 6 || values["excluded_path_prefixes"] != nil {
		return fail()
	}
	for _, prefix := range result.ExcludedPathPrefixes {
		if !boundedPrivateText(prefix, 4096) || !filepath.IsAbs(prefix) || filepath.Clean(prefix) != prefix || filepath.Dir(prefix) == prefix {
			return fail()
		}
	}
	for _, id := range result.ExcludedSessionIDs {
		if !boundedPrivateText(id, 200) {
			return fail()
		}
	}
	for _, root := range result.PrivateRoots {
		if !boundedPrivateText(root, 4096) || !filepath.IsAbs(root) || filepath.Clean(root) != root || filepath.Dir(root) == root {
			return fail()
		}
	}
	return result, nil
}

// encoding/json replaces lone UTF-16 surrogates. Native paths and IDs must
// retain their exact Unicode identity rather than accept that replacement.
func validJSONUnicode(raw []byte) bool {
	inString := false
	for i := 0; i < len(raw); i++ {
		if raw[i] == '"' {
			inString = !inString
			continue
		}
		if !inString || raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		unit, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if unit >= 0xdc00 && unit <= 0xdfff {
			return false
		}
		if unit >= 0xd800 && unit <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return !inString
}

func pathWithin(path, root string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// Excludes checks native metadata plus authoritative legacy IDs and private
// workspace roots. Unknown cwd or resolution failures are unavailable, never a
// reason to classify a possibly private native context as public.
func (r Reservations) Excludes(id, source, cwd string, resolve func(string) (string, error)) (bool, error) {
	if !r.Complete || !IsReservationsContract(r.Contract) {
		return false, ErrReservationsUnavailable
	}
	if IsPrivateThreadSource(source) {
		return true, nil
	}
	for _, known := range r.ExcludedSessionIDs {
		if known == id {
			return true, nil
		}
	}
	if !boundedPrivateText(cwd, 4096) || !filepath.IsAbs(cwd) {
		return false, ErrReservationsUnavailable
	}
	cwd = filepath.Clean(cwd)
	// Historical namespaces are checked before resolution: the original path
	// may no longer exist on this host after migration.
	for _, prefix := range r.ExcludedPathPrefixes {
		if pathWithin(cwd, prefix) {
			return true, nil
		}
	}
	for _, root := range r.PrivateRoots {
		if pathWithin(cwd, root) {
			return true, nil
		}
	}
	if len(r.PrivateRoots) == 0 && len(r.ExcludedPathPrefixes) == 0 {
		return false, nil
	}
	if resolve == nil {
		return false, ErrReservationsUnavailable
	}
	realCwd, err := resolve(cwd)
	if err != nil || !filepath.IsAbs(realCwd) {
		return false, ErrReservationsUnavailable
	}
	for _, prefix := range r.ExcludedPathPrefixes {
		if pathWithin(filepath.Clean(realCwd), prefix) {
			return true, nil
		}
	}
	for _, root := range r.PrivateRoots {
		realRoot, err := resolve(root)
		if err != nil || !filepath.IsAbs(realRoot) {
			return false, ErrReservationsUnavailable
		}
		if pathWithin(filepath.Clean(realCwd), filepath.Clean(realRoot)) {
			return true, nil
		}
	}
	return false, nil
}
