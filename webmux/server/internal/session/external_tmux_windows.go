//go:build windows

package session

import "context"

func inspectExternalTmux(context.Context, Session) (externalTmuxSnapshot, error) {
	return externalTmuxSnapshot{}, ErrExternalTmuxReview
}
func awaitExternalTmux(context.Context, Session, externalTmuxSnapshot, process) error {
	return ErrExternalTmuxReview
}
