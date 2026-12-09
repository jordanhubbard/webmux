//go:build !linux && !darwin

package recovery

import (
	"context"
	"errors"
)

func claimSharedCodexRecovery(context.Context, Activity, Event, *TaskCheckpoint) error {
	return errors.New("shared Codex automatic recovery is unavailable on this platform")
}
