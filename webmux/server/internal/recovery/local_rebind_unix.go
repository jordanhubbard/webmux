//go:build linux || darwin

package recovery

import (
	"context"
	"errors"
)

// ObserveLocalRebind verifies a still-waiting local tmux worker without
// consuming an action. The original archive key is never sent to tmux.
func ObserveLocalRebind(ctx context.Context, id, key string) (*Activity, error) {
	state, err := withAuthenticatedHostState(id, key, false, nil)
	if err != nil {
		return nil, errors.New("could not authenticate the archived session against local recovery state")
	}
	if state.Control == nil || state.Control.Mode != "waiting" || state.Control.Endpoint == "" {
		return nil, errors.New("the original recovery worker is not waiting")
	}
	target, selection, err := liveRestartTarget(ctx, id)
	if err != nil || !waitingSocketOwnsPane(ctx, state.Control.Endpoint, target) {
		return nil, errors.New("the waiting worker does not belong to the original local tmux pane")
	}
	current, err := withAuthenticatedHostState(id, key, false, nil)
	if err != nil || current.Revision != state.Revision {
		return nil, errors.New("the recovery worker changed during verification")
	}
	if _, currentSelection, err := liveRestartTarget(ctx, id); err != nil || currentSelection != selection {
		return nil, errors.New("the tmux pane changed during verification")
	}
	if state.CLI == nil || state.CLI.Validate() != nil {
		return nil, nil
	}
	activity := cachedActivity(state)
	// Preserve the native identity for manual recovery, not a shell command or
	// permission to replay it from a stale archived browser session.
	activity.Command, activity.Replayable, activity.Running = "", false, false
	return &activity, nil
}
