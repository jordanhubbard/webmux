//go:build windows

package session

import "context"

func evaluatorPane(context.Context, Session, externalTmuxSnapshot) (string, string, error) {
	return "", "", ErrExternalTmuxReview
}
func sendEvaluatorPane(context.Context, Session, externalTmuxSnapshot, string, string) (string, error) {
	return "", ErrExternalTmuxReview
}
