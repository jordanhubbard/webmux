//go:build !linux && !darwin && !windows

package session

import "context"

func externalTmuxScope(context.Context) (string, error) { return "", ErrExternalTmuxReview }
