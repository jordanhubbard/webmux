//go:build linux

package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffadmission"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

func (s *Server) prepareMigrationAdmission(ctx context.Context, owner string, p plane.MigrationProposal, route plane.HandoffSourceRoute, assert func() error) (plane.MigrationAdmission, error) {
	var empty plane.MigrationAdmission
	policy, err := handoffpolicy.Load(s.store, owner)
	if err != nil || !policy.Allows(route.Peer, true) || policy.Worker == nil {
		return empty, handoffpolicy.ErrDenied
	}
	profile, key, err := s.codexRuntimeProfile(owner)
	if err != nil || profile.Version != 3 || !profile.ManagedExecutions || profile.NativeUID == nil || *profile.NativeUID != uint32(os.Geteuid()) || assert == nil || assert() != nil || !s.coordinatorEnabled() {
		// Do not expose local setup details to a revoked caller.
		if assert == nil || assert() != nil {
			return empty, plane.ErrUnauthorized
		}
		return empty, migrationPrerequisiteError{"native_worker_unavailable"}
	}
	if err := executiondomain.Preflight(ctx); err != nil {
		return empty, migrationPrerequisiteError{"execution_manager_unavailable"}
	}
	w := *policy.Worker
	configuration := migrationConfiguration(key, w)
	launch := handoffadmission.Paths(w, p.ID, route)
	node, err := s.coordinationNode()
	if err != nil {
		return empty, err
	}
	admission, err := s.sessionCoord.service.ReserveMigrationAdmission(node, owner, p, route, launch, configuration)
	if err != nil {
		if errors.Is(err, plane.ErrTaskAuthority) {
			return empty, migrationPrerequisiteError{"project_authority_required"}
		}
		if errors.Is(err, plane.ErrTaskConflict) {
			return empty, migrationPrerequisiteError{"retained_identity_conflict"}
		}
		return empty, err
	}
	// A profile or peer change during local file preparation invalidates it.
	current := func() error {
		if err := assert(); err != nil {
			return err
		}
		fresh, err := handoffpolicy.Load(s.store, owner)
		if err != nil || fresh.Revision != policy.Revision {
			return handoffpolicy.ErrDenied
		}
		_, freshKey, err := s.codexRuntimeProfile(owner)
		if err != nil || freshKey != key {
			return errCodexUnavailable
		}
		return nil
	}
	prepared, err := handoffadmission.Prepare(ctx, admission, w, current)
	if err != nil {
		if current() != nil {
			return empty, plane.ErrUnauthorized
		}
		if errors.Is(err, handoffadmission.ErrPrivatePaths) {
			return empty, migrationPrerequisiteError{"private_worker_paths_required"}
		}
		if errors.Is(err, plane.ErrTaskConflict) {
			return empty, migrationPrerequisiteError{"retained_identity_conflict"}
		}
		return empty, err
	}
	if current() != nil {
		return empty, plane.ErrUnauthorized
	}
	return s.sessionCoord.service.RecordMigrationAdmissionContext(node, owner, p.ID, configuration, prepared)
}
func (s *Server) advanceIncomingMigration(ctx context.Context, owner string, q migrationPeerRequest, route plane.HandoffSourceRoute, assert func() error) (migrationPeerView, error) {
	var out migrationPeerView
	p := q.Proposal
	// The ready context is retained before source pause. A new server must find
	// it; an advance cannot synthesize a different launch or credential template.
	admission, err := s.sessionCoord.service.MigrationAdmission(owner, p.ID)
	if q.Operation == "preflight" {
		admission, err = s.prepareMigrationAdmission(ctx, owner, p, route, assert)
		if err != nil {
			return out, err
		}
	}
	if err != nil || admission.Proposal.ID != p.ID || migrationConfiguration(admission.Proposal) != migrationConfiguration(p) || admission.SourceRoute != route || admission.Context == "" {
		return out, plane.ErrTaskConflict
	}
	out = migrationPeerView{Contract: "webmux-migration-intake/v1", ID: p.ID, Task: p.Task, Node: p.Route.Node, Owner: owner, State: "receiver-configured", Context: admission.Context}
	if q.Operation == "preflight" {
		return out, nil
	}
	if err = assert(); err != nil {
		return out, err
	}
	snapshot, err := s.fetchMigrationSource(ctx, owner, p, route)
	if err != nil {
		return out, err
	}
	if assert() != nil {
		return out, plane.ErrUnauthorized
	}
	// The immutable admission selects only local paths. Preserve the original
	// task authority and require its preconfigured receiver project pin.
	node, err := s.coordinationNode()
	if err != nil {
		return out, err
	}
	id := evaluatorDigest(snapshot.Task.Authority + "\n" + snapshot.Task.ID + "\n" + p.ID + "\n" + node)
	record, readErr := s.sessionCoord.service.DestinationHandoff(owner, id)
	if readErr != nil {
		if snapshot.Task.Handoff.State != "source-stopped" {
			return out, plane.ErrTaskConflict
		}
		fresh, err := s.prepareMigrationAdmission(ctx, owner, p, route, assert)
		if err != nil || fresh.Context != admission.Context {
			return out, plane.ErrTaskConflict
		}
		record, err = s.sessionCoord.service.ReserveHandoffDestination(node, owner, snapshot.Task, snapshot.Checkpoint, admission.Launch)
		if err != nil {
			return out, err
		}
	}
	if record.Source.ID != p.Task || record.Source.Handoff.ID != p.ID || record.Launch != admission.Launch {
		return out, plane.ErrTaskConflict
	}
	switch record.State {
	case "reserved", "prepare-pending":
		record, err = s.prepareManagedHandoffDestination(ctx, owner, record.ID, assert)
	case "prepared":
		record, err = s.startManagedHandoffDestination(ctx, owner, record.ID, assert)
	case "start-pending", "active":
		c, e := s.destinationController(ctx, owner, assert)
		if e != nil {
			return out, e
		}
		h, e := c.Observe(ctx, record.ID)
		if e != nil {
			return out, e
		}
		complete := h.Snapshot.CompletedManagedWork()
		h.Close()
		if complete {
			record, err = s.finalizeManagedHandoffDestination(ctx, owner, record.ID, assert)
		} else {
			record, err = s.startManagedHandoffDestination(ctx, owner, record.ID, assert)
		}
	case "finalize-pending", "finalize-capture-pending":
		record, err = s.finalizeManagedHandoffDestination(ctx, owner, record.ID, assert)
	case "result-sealed", "closed":
		if snapshot.Task.Handoff.State == "result-ready" || snapshot.Task.Handoff.State == "complete" {
			record, err = s.sessionCoord.service.ObserveDestinationAuthority(node, owner, record.ID, record.Revision, snapshot.Task)
		}
	default:
		return out, plane.ErrTaskConflict
	}
	if err != nil {
		return out, err
	}
	out.State = record.State
	return out, nil
}

// Each result store and validation run is receiver-allocated under the local
// WebMux home; neither path is selected by a peer.
func (s *Server) migrationResultPaths(owner, id string) (string, string, error) {
	home, err := filepath.EvalSymlinks(s.store.Home)
	if err != nil {
		return "", "", err
	}
	root := filepath.Join(home, "data", "migrations", evaluatorDigest(owner), id)
	for _, dir := range []string{filepath.Dir(filepath.Dir(root)), filepath.Dir(root), root, filepath.Join(root, "results"), filepath.Join(root, "validation")} {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", "", err
		}
	}
	return filepath.Join(root, "results"), filepath.Join(root, "validation"), nil
}
