package sessionprotocol

import "encoding/json"

// RuntimeTarget pins a destination before any session exists. Authentication is
// still supplied by the receiving grant, never by these descriptor fields.
type RuntimeTarget struct {
	AuthorityID        string    `json:"authority_id"`
	HostID             string    `json:"host_id"`
	RuntimeID          string    `json:"runtime_id"`
	RuntimeIncarnation string    `json:"runtime_incarnation"`
	Owner              Principal `json:"owner"`
}

func (t RuntimeTarget) Valid() bool {
	return ValidOpaqueID(t.AuthorityID) && ValidOpaqueID(t.HostID) && ValidOpaqueID(t.RuntimeID) && ValidOpaqueID(t.RuntimeIncarnation) && t.Owner.Valid() && t.Owner.AuthorityID == t.AuthorityID
}

type CreateOperation struct {
	RequestID string        `json:"request_id"`
	Target    RuntimeTarget `json:"target"`
}

func DecodeCreateOperation(raw []byte) (CreateOperation, error) {
	var op CreateOperation
	fields, err := boundedObject(raw, 4096, 2)
	if err != nil || len(fields) != 2 || fields["request_id"] == nil || fields["target"] == nil || !validJSONUnicode(raw) {
		return op, ErrInvalidOperation
	}
	target, e := boundedObject(fields["target"], 3072, 5)
	if e != nil || len(target) != 5 {
		return op, ErrInvalidOperation
	}
	for _, key := range []string{"authority_id", "host_id", "runtime_id", "runtime_incarnation", "owner"} {
		if target[key] == nil {
			return op, ErrInvalidOperation
		}
	}
	owner, e := boundedObject(target["owner"], 1024, 2)
	if e != nil || len(owner) != 2 || owner["authority_id"] == nil || owner["subject_id"] == nil || json.Unmarshal(raw, &op) != nil || !ValidOpaqueID(op.RequestID) || !op.Target.Valid() {
		return CreateOperation{}, ErrInvalidOperation
	}
	return op, nil
}
