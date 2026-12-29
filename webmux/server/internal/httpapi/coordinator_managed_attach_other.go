//go:build !linux

package httpapi

import (
	"context"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func (*Server) openManagedThreadPane(context.Context, string, string, *session.Session) (session.Session, error) {
	return session.Session{}, errCodexUnavailable
}
