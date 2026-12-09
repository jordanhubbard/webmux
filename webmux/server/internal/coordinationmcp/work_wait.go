package coordinationmcp

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

type sourceWaitInput struct {
	Key         string `json:"work_key"`
	WaitSeconds int    `json:"wait_seconds,omitempty" jsonschema:"Wait within this tool for independent native completion, avoiding shell keepalives and repeated model turns. Range 0-900; default 0 reads immediately. Timeout returns the latest result and grants no acceptance or execution."`
}

// Waits live in the session-scoped MCP process, not a coding model's goal loop.
// Every read reloads current private access and reauthenticates with the server.
// Authorization failures, restarts and uncertainty return immediately; they do
// not cause hidden retries, native input, availability renewal or goal changes.
func waitSourceResult(ctx context.Context, input sourceWaitInput) (coordination.WorkSourceResult, error) {
	var result coordination.WorkSourceResult
	query := coordination.WorkResultQuery{Key: input.Key}
	if query.Validate() != nil || input.WaitSeconds < 0 || input.WaitSeconds > 900 {
		return result, errors.New("supply a valid work_key and wait_seconds between 0 and 900")
	}
	deadline := time.Now().Add(time.Duration(input.WaitSeconds) * time.Second)
	var original coordination.WorkSourceResult
	for {
		if err := request(ctx, "POST", "/work/result", query, &result); err != nil {
			return coordination.WorkSourceResult{}, err
		}
		if err := coordinationclient.SourceResultError(input.Key, result); err != nil {
			return coordination.WorkSourceResult{}, err
		}
		if original.Assignment == "" {
			original = result
		} else if result.Assignment != original.Assignment || result.InputDigest != original.InputDigest || result.Scope != original.Scope {
			return coordination.WorkSourceResult{}, errors.New("original work identity or committed context changed while waiting")
		}
		if result.NativeStopped || result.Acceptance != nil || !time.Now().Before(deadline) {
			return result, nil
		}
		if err := waitWorkRead(ctx, deadline); err != nil {
			return coordination.WorkSourceResult{}, err
		}
	}
}

func waitLocalWork(ctx context.Context, input workInput) (coordination.WorkerView, error) {
	var view coordination.WorkerView
	if input.WaitSeconds < 0 || input.WaitSeconds > 90 {
		return view, errors.New("wait_seconds must be between 0 and 90; waiting does not renew an availability offer")
	}
	deadline := time.Now().Add(time.Duration(input.WaitSeconds) * time.Second)
	var epoch string
	for {
		if err := request(ctx, "GET", "/work?after="+strconv.FormatUint(input.After, 10), nil, &view); err != nil {
			return coordination.WorkerView{}, err
		}
		if view.Contract != coordination.WorkerContract || view.ExecutionAdmission {
			return coordination.WorkerView{}, errors.New("invalid local work read; waiting grants no execution permission")
		}
		assigned := false
		for _, a := range view.Assignments {
			if a.State != "completed" && a.State != "failed" {
				assigned = true
				break
			}
		}
		if assigned || len(view.Inbox) > 0 || epoch != "" && view.HistoryEpoch != epoch || !time.Now().Before(deadline) {
			return view, nil
		}
		epoch = view.HistoryEpoch
		if err := waitWorkRead(ctx, deadline); err != nil {
			return coordination.WorkerView{}, err
		}
	}
}

func waitWorkRead(ctx context.Context, deadline time.Time) error {
	timer := time.NewTimer(min(2*time.Second, max(0, time.Until(deadline))))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
