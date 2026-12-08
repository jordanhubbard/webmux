package httpapi

import (
	"context"
	"errors"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

// Native message/goal control does not require a Git working directory. Preserve
// repository authority when available; otherwise bind only the enrolled local
// native conversation under its existing owner-approved message policy.
func (s *Server) nativeSteeringProject(ctx context.Context, owner, node, runtime, id, directory string, allow bool, assert func() error) (*plane.Binding, error) {
	project, err := plane.InspectRepository(ctx, directory)
	if ctx.Err() != nil || assert == nil || assert() != nil || !s.coordinatorEnabled() {
		return nil, errors.New("native authority changed")
	}
	if err != nil {
		project = nil
	}
	return s.sessionCoord.service.ResolveNativeSteeringBinding(node, owner, runtime, id, directory, project, allow)
}
