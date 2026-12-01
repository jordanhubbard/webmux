package sessionprotocol

import (
	"encoding/json"
	"errors"
)

// PresentationContract is an effect on a specific enrolled UI document. It does
// not create a provider/SSH session, attach a transport, or authorize terminal input.
const PresentationContract = "cooperating-presentation/v1"
const PresentationWindowKind = "presentation.window"
const MaxViewOpenBytes = 12 * 1024

var ErrInvalidPresentation = errors.New("invalid_presentation_operation")

type ViewOpenOperation struct {
	Contract  string            `json:"contract"`
	RequestID string            `json:"request_id"`
	Operation string            `json:"operation"`
	Intent    string            `json:"intent"`
	Target    Selection         `json:"target"`
	Window    ResourceSelection `json:"window"`
}

func (op ViewOpenOperation) Validate() error {
	if op.Contract != PresentationContract || !ValidOpaqueID(op.RequestID) ||
		op.Operation != "view.open" || op.Intent != "additional-tab" ||
		op.Target.Validate() != nil || op.Window.Validate() != nil ||
		op.Window.ResourceKind != PresentationWindowKind {
		return ErrInvalidPresentation
	}
	// A descriptor is not authority. The receiving adapter must validate the
	// target owner and the receiving window owner independently, including any
	// explicitly enrolled cross-authority mapping. Never infer one from the other.
	return nil
}

func DecodeViewOpenOperation(raw []byte) (ViewOpenOperation, error) {
	var op ViewOpenOperation
	fields, err := DecodeObject(raw, MaxViewOpenBytes, 6)
	if err != nil || len(fields) != 6 {
		return op, ErrInvalidPresentation
	}
	for _, key := range []string{"contract", "request_id", "operation", "intent", "target", "window"} {
		if fields[key] == nil {
			return op, ErrInvalidPresentation
		}
	}
	// Decode both existing exact-selection contracts rather than accepting a
	// loosely typed projection which would lose duplicate-key/freshness fences.
	target, err := DecodeSelection(fields["target"])
	if err != nil {
		return op, ErrInvalidPresentation
	}
	window, err := DecodeResourceSelection(fields["window"])
	if err != nil {
		return op, ErrInvalidPresentation
	}
	for key, out := range map[string]*string{"contract": &op.Contract, "request_id": &op.RequestID, "operation": &op.Operation, "intent": &op.Intent} {
		if json.Unmarshal(fields[key], out) != nil {
			return ViewOpenOperation{}, ErrInvalidPresentation
		}
	}
	op.Target, op.Window = target, window
	if op.Validate() != nil {
		return ViewOpenOperation{}, ErrInvalidPresentation
	}
	return op, nil
}

func (op *ViewOpenOperation) UnmarshalJSON(raw []byte) error {
	value, err := DecodeViewOpenOperation(raw)
	if err != nil {
		return err
	}
	*op = value
	return nil
}
