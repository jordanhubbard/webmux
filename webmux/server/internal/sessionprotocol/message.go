package sessionprotocol

import (
	"encoding/json"
	"errors"
	"strings"
)

const MaxMessageOperationBytes = 32768

var ErrInvalidOperation = errors.New("invalid_operation")

type MessageOperation struct {
	RequestID string    `json:"request_id"`
	Selection Selection `json:"selection"`
	Message   string    `json:"message"`
}

func ValidOpaqueID(value string) bool { return opaqueID.MatchString(value) }
func DecodeMessageOperation(raw []byte) (MessageOperation, error) {
	var op MessageOperation
	fields, err := boundedObject(raw, MaxMessageOperationBytes, 3)
	if err != nil || len(fields) != 3 || fields["request_id"] == nil || fields["selection"] == nil || fields["message"] == nil ||
		!validJSONUnicode(raw) || json.Unmarshal(fields["request_id"], &op.RequestID) != nil ||
		json.Unmarshal(fields["message"], &op.Message) != nil || !ValidOpaqueID(op.RequestID) ||
		len(op.Message) > 16000 || strings.TrimSpace(op.Message) == "" {
		return MessageOperation{}, ErrInvalidOperation
	}
	op.Selection, err = DecodeSelection(fields["selection"])
	if err != nil {
		return MessageOperation{}, ErrInvalidOperation
	}
	return op, nil
}
