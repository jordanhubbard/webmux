//go:build linux

package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

func (s *Server) replaceIdleManagedWorker(ctx context.Context, old plane.ManagedExecution, profileRevision string, current func() error) (plane.ManagedExecution, error) {
	var empty plane.ManagedExecution
	verifiedProject := ""
	if err := s.sessionCoord.service.IdleManagedReplacementAllowed(old, verifiedProject); err != nil {
		if old.Project != "" || !errors.Is(err, plane.ErrManagedExecutionConflict) {
			return empty, err
		}
		repository, proofErr := plane.InspectRepository(ctx, old.Directory)
		if proofErr != nil {
			return empty, err
		}
		verifiedProject = repository.ID
		if err := s.sessionCoord.service.IdleManagedReplacementAllowed(old, verifiedProject); err != nil {
			return empty, err
		}
	}
	policy, err := handoffpolicy.Load(s.store, old.Owner)
	if err != nil || policy.Worker == nil || policy.Worker.BinarySHA256 != old.BinarySHA256 {
		return empty, errCodexUnavailable
	}
	w := *policy.Worker
	for _, path := range []string{old.NativeHome, old.SupervisorDirectory, old.Directory} {
		rel, err := filepath.Rel(w.WorkRoot, path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return empty, errCodexUnavailable
		}
	}
	launch := native.ManagedLaunch{Binary: w.Binary, BinarySHA256: old.BinarySHA256, AccountHome: w.AccountHome,
		NativeHome: old.NativeHome, Directory: old.Directory, RuntimeBase: w.RuntimeRoot}
	ticket := workersupervisor.Ticket{ID: old.SupervisorID, Directory: old.SupervisorDirectory}
	spec := executiondomain.Spec{
		Command: []string{launch.Binary, "app-server", "--listen", "unix://" + old.Socket},
		Dir:     launch.Directory, Environment: map[string]string{"HOME": launch.AccountHome, "CODEX_HOME": launch.NativeHome},
	}
	var exit workersupervisor.WorkerExit
	sameBoot := workersupervisor.PreviousBoot(ticket, spec, old.BinarySHA256, old.Domain) != nil
	// A live original supervisor must attest the exit. Only when it no longer
	// answers may host evidence establish that it and its worker are both gone.
	verifyExit := func() (workersupervisor.WorkerExit, error) {
		exit, err := workersupervisor.VerifyWorkerExit(ctx, ticket, spec, old.BinarySHA256, old.Domain)
		if err == nil {
			return exit, nil
		}
		return workersupervisor.VerifyLostWorker(ctx, ticket, spec, old.BinarySHA256, old.Domain, old.PID, old.StartTicks)
	}
	if sameBoot {
		exit, err = verifyExit()
		if err != nil {
			return empty, err
		}
	}
	if err := native.QualifyManagedLaunch(launch); err != nil {
		return empty, err
	}
	profile, revision, err := s.codexRuntimeProfile(old.Owner)
	if err != nil || revision != profileRevision || profile.NativeUID == nil {
		return empty, errCodexUnavailable
	}
	guard := func() error {
		fresh, err := handoffpolicy.Load(s.store, old.Owner)
		if ctx.Err() != nil || err != nil || fresh.Revision != policy.Revision || current() != nil {
			return errCodexUnavailable
		}
		if sameBoot {
			if _, err := verifyExit(); err != nil {
				return err
			}
		}
		return s.sessionCoord.service.IdleManagedReplacementAllowed(old, verifiedProject)
	}
	if err := guard(); err != nil {
		return empty, err
	}
	if recovery.CodexManagedGoalPreventsReopen(ctx, launch.Binary, launch.Directory, launch.NativeHome, old.Thread) {
		return empty, errManagedReviewNotIdle
	}
	if _, err := s.store.InitializeOriginalOperations(ctx); err != nil {
		return empty, err
	}
	digest := migrationConfiguration(old, profileRevision, policy.Revision)
	if verifiedProject != "" {
		digest = migrationConfiguration(old, profileRevision, policy.Revision, verifiedProject)
	}
	intent := storage.OriginalAdmission{
		Scope: migrationConfiguration("managed-idle-review", old.Owner), RequestID: old.Revision(),
		Digest:   digest,
		NativeID: "pending:" + old.Revision(), Context: old.Revision(),
	}
	var result plane.ManagedExecution
	var failure error
	admitted, err := s.store.AdmitOriginalResult(ctx, intent, func() (string, error) {
		result, failure = s.openIdleManagedReplacement(ctx, old, launch, *profile.NativeUID, profile, verifiedProject, exit, guard)
		if failure != nil {
			return "", failure
		}
		return result.Revision(), nil
	})
	if err != nil {
		return empty, err
	}
	if failure != nil {
		return empty, failure
	}
	if admitted.Disposition != "admitted" || result.Thread == "" {
		return empty, workersupervisor.ErrRetained
	}
	return result, nil
}

func (s *Server) openIdleManagedReplacement(ctx context.Context, old plane.ManagedExecution, launch native.ManagedLaunch, uid uint32, profile codexRuntimeProfile, verifiedProject string, exit workersupervisor.WorkerExit, current func() error) (plane.ManagedExecution, error) {
	var empty plane.ManagedExecution
	if err := current(); err != nil {
		return empty, err
	}
	directory := filepath.Join(filepath.Dir(old.SupervisorDirectory), "review-"+old.Revision()[:24])
	discardKey, err := recovery.NewInstance()
	if err != nil {
		return empty, err
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		return empty, err
	}
	lifetime, err := workersupervisor.HoldReviewLifetime(directory)
	if err != nil {
		return empty, err
	}
	defer lifetime.Close()
	worker, ticket, err := native.StartSupervisedReviewWorker(ctx, launch, directory, discardKey)
	if worker != nil {
		defer worker.Close()
	}
	publishing := false
	defer func() {
		if publishing || ticket.ID == "" {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := workersupervisor.DiscardNativeReview(cleanup, ticket, discardKey); err != nil {
			s.logger.Warn("unpublished managed review worker cleanup is unconfirmed", "error", err)
		}
	}()
	if err != nil {
		return empty, err
	}
	sources := make([]native.ReservationSource, 0, len(profile.Reservations))
	for _, source := range profile.Reservations {
		sources = append(sources, native.ReservationSource{Path: source.Path, ApplicationID: source.ApplicationID, Contract: source.Contract})
	}
	catalog, err := native.NewAuthorizedCatalog(worker.NativeClient(), native.Enrollment{
		WebMuxOwner: old.Owner, NativeUID: uid, Reservations: sources,
	})
	if err != nil {
		return empty, err
	}
	guard := func() error {
		if err := current(); err != nil {
			return err
		}
		return worker.Check()
	}
	snapshot, err := catalog.ReopenIdleManagedThread(ctx, old.Owner, native.Thread{
		ID: old.Thread, CreatedAt: old.ThreadCreated, Cwd: old.Directory,
	}, guard)
	if errors.Is(err, native.ErrManagedReviewNotIdle) {
		return empty, errManagedReviewNotIdle
	}
	if err != nil {
		return empty, err
	}
	peer, remote := worker.Peer(), worker.RemoteArguments()
	if len(remote) != 2 || !strings.HasPrefix(remote[1], "unix://") || guard() != nil {
		return empty, errCodexUnavailable
	}
	if _, err := worker.InteractiveArguments(ctx); err != nil || guard() != nil {
		return empty, errCodexUnavailable
	}
	result := old
	result.PID, result.StartTicks, result.Domain = peer.PID, peer.StartTicks, peer.Domain
	result.Socket = strings.TrimPrefix(remote[1], "unix://")
	result.NativeInstance = snapshot.NativeInstance
	result.SupervisorID, result.SupervisorDirectory = worker.Supervision().ID, worker.Supervision().Directory
	if verifiedProject != "" {
		repository, err := plane.InspectRepository(ctx, old.Directory)
		if err != nil || repository.ID != verifiedProject || guard() != nil {
			return empty, errCodexUnavailable
		}
	}
	// After attempting the ledger write, registration may have committed even
	// if the operation returns an error. Leave its worker for reconciliation.
	if err := lifetime.BeginPublication(); err != nil {
		return empty, err
	}
	publishing = true
	if err := s.sessionCoord.service.ReplaceIdleManagedExecution(old, result, verifiedProject, snapshot.TaskID, snapshot.Revision, exit); err != nil {
		return empty, err
	}
	return result, nil
}
