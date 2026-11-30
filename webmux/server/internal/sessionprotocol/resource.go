package sessionprotocol

import (
	"bytes"
	"encoding/json"
)

// ResourceContract supplies the same owner/runtime fences to non-session
// resources. A descriptor is an observation, never a grant.
const ResourceContract = "cooperating-resource/v1"

type ResourceSelection struct {
	Contract            string    `json:"contract"`
	AuthorityID         string    `json:"authority_id"`
	AuthorityEpoch      string    `json:"authority_epoch"`
	HostID              string    `json:"host_id"`
	RuntimeID           string    `json:"runtime_id"`
	RuntimeIncarnation  string    `json:"runtime_incarnation"`
	Owner               Principal `json:"owner"`
	ResourceKind        string    `json:"resource_kind"`
	ResourceID          string    `json:"resource_id"`
	ResourceIncarnation string    `json:"resource_incarnation"`
	Revision            string    `json:"revision"`
	ExpiresAtMS         int64     `json:"expires_at_ms"`
}

func (s ResourceSelection) Validate() error {
	if s.Contract != ResourceContract || !ValidOpaqueID(s.ResourceKind) || s.Owner.AuthorityID != s.AuthorityID {
		return ErrInvalidSelection
	}
	return (Selection{Contract: Contract, AuthorityID: s.AuthorityID, AuthorityEpoch: s.AuthorityEpoch, HostID: s.HostID,
		RuntimeID: s.RuntimeID, RuntimeIncarnation: s.RuntimeIncarnation, Owner: s.Owner, SessionID: s.ResourceID,
		SessionIncarnation: s.ResourceIncarnation, Revision: s.Revision, ExpiresAtMS: s.ExpiresAtMS}).Validate()
}

func MatchResourceSelection(selected, current ResourceSelection, nowMS int64) error {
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

func DecodeResourceSelection(raw []byte) (ResourceSelection, error) {
	var result ResourceSelection
	fields, err := selectionObject(raw, 12)
	if err != nil || len(fields) != 12 {
		return result, ErrInvalidSelection
	}
	for _, key := range []string{"contract", "authority_id", "authority_epoch", "host_id", "runtime_id", "runtime_incarnation",
		"owner", "resource_kind", "resource_id", "resource_incarnation", "revision", "expires_at_ms"} {
		if fields[key] == nil {
			return result, ErrInvalidSelection
		}
	}
	if !decimalDeadline.Match(bytes.TrimSpace(fields["expires_at_ms"])) {
		return result, ErrInvalidSelection
	}
	owner, err := selectionObject(fields["owner"], 2)
	if err != nil || len(owner) != 2 || owner["authority_id"] == nil || owner["subject_id"] == nil {
		return result, ErrInvalidSelection
	}
	type plain ResourceSelection
	var value plain
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil {
		return result, ErrInvalidSelection
	}
	result = ResourceSelection(value)
	if result.Validate() != nil {
		return ResourceSelection{}, ErrInvalidSelection
	}
	return result, nil
}

func (s *ResourceSelection) UnmarshalJSON(raw []byte) error {
	value, err := DecodeResourceSelection(raw)
	if err != nil {
		return err
	}
	*s = value
	return nil
}

// DecodeObject rejects duplicate (including escaped-equivalent) keys, invalid
// UTF-8 and trailing data for bounded application protocol projections.
func DecodeObject(raw []byte, maxBytes, maxFields int) (map[string]json.RawMessage, error) {
	if maxBytes < 1 || maxBytes > 512*1024 || maxFields < 1 || maxFields > 128 {
		return nil, ErrInvalidSelection
	}
	return boundedObject(raw, maxBytes, maxFields)
}
