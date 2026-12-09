package coordinationclient

import (
	"encoding/hex"
	"errors"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
)

func SourceResultError(key string, r coordination.WorkSourceResult) error {
	if (coordination.WorkResultQuery{Key: key}).Validate() != nil {
		return errors.New("invalid source work key")
	}
	id, err := hex.DecodeString(r.Assignment)
	if err != nil || len(id) != 32 || r.Contract != coordination.AssignmentContract || r.Key != key || r.ExecutionAdmission {
		return errors.New("source result does not match this work key")
	}
	switch r.State {
	case "proposed", "peer-pending", "admitted", "acknowledged", "start-claimed", "reported", "completed", "failed":
	default:
		return errors.New("invalid source work state")
	}
	context, contextErr := hex.DecodeString(r.InputDigest)
	if contextErr != nil || len(context) != 32 || r.Scope == "" {
		return errors.New("invalid original input context")
	}
	if r.Digest != "" {
		digest, digestErr := hex.DecodeString(r.Digest)
		if digestErr != nil || len(digest) != 32 || r.Result == "" {
			return errors.New("invalid reported result digest")
		}
	}
	if a := r.Acceptance; a != nil {
		if (coordination.WorkResultDecision{Request: a.Request, Key: r.Key, Digest: a.Digest, Decision: a.Decision, Evidence: a.Evidence}).Validate() != nil || a.Digest != r.Digest || a.At.IsZero() {
			return errors.New("invalid source validation claim")
		}
	}
	if r.NativeStopped && (r.State != "completed" && r.State != "failed" || r.Digest == "") {
		return errors.New("source result lacks independent native stop evidence")
	}
	return nil
}
func SourceDecisionError(d coordination.WorkResultDecision, r coordination.WorkSourceResult) error {
	if d.Validate() != nil || SourceResultError(d.Key, r) != nil || r.Digest != d.Digest || !r.NativeStopped || r.Acceptance == nil || r.Acceptance.Request != d.Request || r.Acceptance.Digest != d.Digest || r.Acceptance.Decision != d.Decision || r.Acceptance.Evidence != d.Evidence || d.Decision == "accept" && (r.State != "completed" || r.Outcome != "result") {
		return errors.New("source decision receipt does not match the original result and validation claim")
	}
	return nil
}
