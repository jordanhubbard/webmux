package coordinationclient

import (
	"encoding/hex"
	"errors"
	"strings"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
)

func WorkRequestReceiptError(input coordination.WorkRequest, receipt coordination.WorkRequestReceipt) error {
	_, err := hex.DecodeString(receipt.Assignment)
	if receipt.Contract != coordination.AssignmentContract || len(receipt.Assignment) != 64 || strings.ToLower(receipt.Assignment) != receipt.Assignment || err != nil || receipt.Key != input.Key || receipt.Scope != input.Scope || receipt.ExecutionAdmission {
		return errors.New("work request receipt does not match the proposed scope")
	}
	switch receipt.State {
	case "proposed", "admitted", "acknowledged", "start-claimed", "reported", "completed", "failed":
		return nil
	}
	return errors.New("work request receipt has unknown state")
}
