//go:build !linux

package httpapi

import (
	"context"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

func (*Server) launchManagedSource(context.Context, string, string, managedSourceRequest) (storage.OriginalAdmission, error) {
	return storage.OriginalAdmission{}, errCodexUnavailable
}
func (s *Server) observeManagedSource(_ context.Context, owner string, record storage.OriginalAdmission) (managedSourceView, error) {
	scope, e := s.managedSourceScope(owner)
	if e != nil {
		return managedSourceView{}, e
	}
	if _, e = decodeManagedSource(owner, scope, record); e != nil {
		return managedSourceView{}, e
	}
	return managedSourceView{Request: record.RequestID, Disposition: record.Disposition, State: "unsupported-platform"}, nil
}
