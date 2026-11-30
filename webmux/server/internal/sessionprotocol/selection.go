// Package sessionprotocol defines application-independent cooperating session identities.
// It validates descriptors; callers must still authenticate and authorize each operation.
package sessionprotocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"unicode/utf8"
)

const Contract = "cooperating-sessions/v1"
const MaxSafeInteger int64 = 9007199254740991

var decimalDeadline = regexp.MustCompile("^[1-9][0-9]*$")
var opaqueID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,191}$`)
var (
	ErrInvalidSelection = errors.New("invalid_selection")
	ErrSelectionExpired = errors.New("selection_expired")
	ErrSelectionChanged = errors.New("selection_changed")
)

type Principal struct {
	AuthorityID string `json:"authority_id" yaml:"authority_id"`
	SubjectID   string `json:"subject_id" yaml:"subject_id"`
}

type Selection struct {
	Contract           string    `json:"contract"`
	AuthorityID        string    `json:"authority_id"`
	AuthorityEpoch     string    `json:"authority_epoch"`
	HostID             string    `json:"host_id"`
	RuntimeID          string    `json:"runtime_id"`
	RuntimeIncarnation string    `json:"runtime_incarnation"`
	Owner              Principal `json:"owner"`
	SessionID          string    `json:"session_id"`
	SessionIncarnation string    `json:"session_incarnation"`
	Revision           string    `json:"revision"`
	ExpiresAtMS        int64     `json:"expires_at_ms"`
}

func (p Principal) Valid() bool {
	return opaqueID.MatchString(p.AuthorityID) && opaqueID.MatchString(p.SubjectID)
}

func (s Selection) Validate() error {
	if s.Contract != Contract || !s.Owner.Valid() || s.ExpiresAtMS <= 0 || s.ExpiresAtMS > MaxSafeInteger {
		return ErrInvalidSelection
	}
	for _, id := range []string{s.AuthorityID, s.AuthorityEpoch, s.HostID, s.RuntimeID, s.RuntimeIncarnation, s.SessionID, s.SessionIncarnation, s.Revision} {
		if !opaqueID.MatchString(id) {
			return ErrInvalidSelection
		}
	}
	return nil
}

// MatchSelection checks an observed selection against a freshly authorized native
// selection. Both must come from the same authority's authenticated adapter. A
// matching descriptor does not itself confer authority. Selection expiry may be
// refreshed without changing session identity; it cannot revive an expired choice.
func MatchSelection(selected, current Selection, nowMS int64) error {
	if selected.Validate() != nil || current.Validate() != nil || nowMS < 0 || nowMS > MaxSafeInteger {
		return ErrInvalidSelection
	}
	if selected.ExpiresAtMS <= nowMS || current.ExpiresAtMS <= nowMS {
		return ErrSelectionExpired
	}
	selected.ExpiresAtMS, current.ExpiresAtMS = 0, 0
	if selected != current {
		return ErrSelectionChanged
	}
	return nil
}

const MaxSelectionBytes = 4096

// DecodeSelection rejects ambiguous wire identities before descriptor validation.
func DecodeSelection(raw []byte) (Selection, error) {
	var s Selection
	fields, err := selectionObject(raw, 11)
	if err != nil || len(fields) != 11 {
		return s, ErrInvalidSelection
	}
	for _, key := range []string{"contract", "authority_id", "authority_epoch", "host_id", "runtime_id", "runtime_incarnation", "owner", "session_id", "session_incarnation", "revision", "expires_at_ms"} {
		if _, exists := fields[key]; !exists {
			return s, ErrInvalidSelection
		}
	}
	if !decimalDeadline.Match(bytes.TrimSpace(fields["expires_at_ms"])) {
		return s, ErrInvalidSelection
	}
	owner, err := selectionObject(fields["owner"], 2)
	if err != nil || len(owner) != 2 || owner["authority_id"] == nil || owner["subject_id"] == nil {
		return s, ErrInvalidSelection
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&s) != nil || s.Validate() != nil {
		return Selection{}, ErrInvalidSelection
	}
	return s, nil
}

func selectionObject(raw []byte, maxFields int) (map[string]json.RawMessage, error) {
	return boundedObject(raw, MaxSelectionBytes, maxFields)
}
func boundedObject(raw []byte, maxBytes, maxFields int) (map[string]json.RawMessage, error) {
	if len(raw) > maxBytes || !utf8.Valid(raw) {
		return nil, ErrInvalidSelection
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, ErrInvalidSelection
	}
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		token, err = decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || len(fields) >= maxFields {
			return nil, ErrInvalidSelection
		}
		if _, exists := fields[key]; exists {
			return nil, ErrInvalidSelection
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return nil, ErrInvalidSelection
		}
		fields[key] = value
	}
	if token, err = decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, ErrInvalidSelection
	}
	if _, err = decoder.Token(); err != io.EOF {
		return nil, ErrInvalidSelection
	}
	return fields, nil
}
