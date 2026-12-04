package sessionprotocol

import (
	"bytes"
	"encoding/json"
)

const MaxConnectionOpenBytes = 32768

type CredentialChoice struct {
	Mode      string             `json:"mode"`
	Selection *ResourceSelection `json:"selection,omitempty"`
}
type TerminalDimensions struct {
	Columns int `json:"columns"`
	Rows    int `json:"rows"`
}
type ConnectionOpenOptions struct {
	Terminal *TerminalDimensions `json:"terminal"`
}
type ConnectionOpenOperation struct {
	RequestID  string                `json:"request_id"`
	Selection  ResourceSelection     `json:"selection"`
	Credential CredentialChoice      `json:"credential"`
	Options    ConnectionOpenOptions `json:"options"`
}

func sameResourceSource(a, b ResourceSelection) bool {
	return a.AuthorityID == b.AuthorityID && a.AuthorityEpoch == b.AuthorityEpoch && a.HostID == b.HostID &&
		a.RuntimeID == b.RuntimeID && a.RuntimeIncarnation == b.RuntimeIncarnation && a.Owner == b.Owner
}
func (op ConnectionOpenOperation) Validate() error {
	if !ValidOpaqueID(op.RequestID) || op.Selection.Validate() != nil || op.Selection.ResourceKind != "connection" {
		return ErrInvalidOperation
	}
	switch op.Credential.Mode {
	case "default", "native-defaults":
		if op.Credential.Selection != nil {
			return ErrInvalidOperation
		}
	case "reference":
		if op.Credential.Selection == nil || op.Credential.Selection.Validate() != nil ||
			op.Credential.Selection.ResourceKind != "credential" || !sameResourceSource(op.Selection, *op.Credential.Selection) {
			return ErrInvalidOperation
		}
	default:
		return ErrInvalidOperation
	}
	if size := op.Options.Terminal; size != nil && (size.Columns < 1 || size.Columns > 500 || size.Rows < 1 || size.Rows > 200) {
		return ErrInvalidOperation
	}
	return nil
}
func DecodeConnectionOpenOperation(raw []byte) (ConnectionOpenOperation, error) {
	var op ConnectionOpenOperation
	fields, err := boundedObject(raw, MaxConnectionOpenBytes, 4)
	if err != nil || len(fields) != 4 || fields["request_id"] == nil || fields["selection"] == nil || fields["credential"] == nil || fields["options"] == nil ||
		!validJSONUnicode(raw) || json.Unmarshal(fields["request_id"], &op.RequestID) != nil {
		return op, ErrInvalidOperation
	}
	op.Selection, err = DecodeResourceSelection(fields["selection"])
	if err != nil {
		return ConnectionOpenOperation{}, ErrInvalidOperation
	}
	credential, err := boundedObject(fields["credential"], 8192, 2)
	if err != nil || credential["mode"] == nil || json.Unmarshal(credential["mode"], &op.Credential.Mode) != nil {
		return ConnectionOpenOperation{}, ErrInvalidOperation
	}
	switch op.Credential.Mode {
	case "default", "native-defaults":
		if len(credential) != 1 {
			return ConnectionOpenOperation{}, ErrInvalidOperation
		}
	case "reference":
		if len(credential) != 2 || credential["selection"] == nil {
			return ConnectionOpenOperation{}, ErrInvalidOperation
		}
		selected, err := DecodeResourceSelection(credential["selection"])
		if err != nil {
			return ConnectionOpenOperation{}, ErrInvalidOperation
		}
		op.Credential.Selection = &selected
	default:
		return ConnectionOpenOperation{}, ErrInvalidOperation
	}
	options, err := boundedObject(fields["options"], 512, 1)
	if err != nil || len(options) != 1 || options["terminal"] == nil {
		return ConnectionOpenOperation{}, ErrInvalidOperation
	}
	if !bytes.Equal(bytes.TrimSpace(options["terminal"]), []byte("null")) {
		dimensions, err := boundedObject(options["terminal"], 128, 2)
		if err != nil || len(dimensions) != 2 || dimensions["columns"] == nil || dimensions["rows"] == nil {
			return ConnectionOpenOperation{}, ErrInvalidOperation
		}
		var size TerminalDimensions
		if json.Unmarshal(dimensions["columns"], &size.Columns) != nil || json.Unmarshal(dimensions["rows"], &size.Rows) != nil {
			return ConnectionOpenOperation{}, ErrInvalidOperation
		}
		op.Options.Terminal = &size
	}
	if op.Validate() != nil {
		return ConnectionOpenOperation{}, ErrInvalidOperation
	}
	return op, nil
}

type ConnectionOpenContext struct {
	Operation  string                `json:"operation"`
	Selection  ResourceSelection     `json:"selection"`
	Credential CredentialChoice      `json:"credential"`
	Options    ConnectionOpenOptions `json:"options"`
}

func (op ConnectionOpenOperation) ReceiptContext() ConnectionOpenContext {
	return ConnectionOpenContext{Operation: "connection.open", Selection: op.Selection, Credential: op.Credential, Options: op.Options}
}
func DecodeConnectionOpenContext(raw []byte) (ConnectionOpenContext, error) {
	var result ConnectionOpenContext
	fields, err := boundedObject(raw, 8192, 4)
	if err != nil || len(fields) != 4 || fields["operation"] == nil || fields["selection"] == nil || fields["credential"] == nil || fields["options"] == nil {
		return result, ErrInvalidOperation
	}
	var kind string
	if json.Unmarshal(fields["operation"], &kind) != nil || kind != "connection.open" {
		return result, ErrInvalidOperation
	}
	wire, err := json.Marshal(map[string]json.RawMessage{"request_id": json.RawMessage(`"receipt"`), "selection": fields["selection"], "credential": fields["credential"], "options": fields["options"]})
	if err != nil {
		return result, ErrInvalidOperation
	}
	op, err := DecodeConnectionOpenOperation(wire)
	if err != nil {
		return result, err
	}
	return op.ReceiptContext(), nil
}
