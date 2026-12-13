//go:build !linux && !darwin

package recovery

import (
	"context"
	"errors"
)

func ObserveLocalRebind(context.Context, string, string) (*Activity, error) {
	return nil, errors.New("local tmux inventory recovery is unavailable on this platform")
}
