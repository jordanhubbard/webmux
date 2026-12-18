//go:build linux

package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

func (s *Server) replaceIdleManagedWorker(ctx context.Context, old plane.ManagedExecution, profileRevision string, current, recoverDiscard func() error) (plane.ManagedExecution, error) {
	var empty plane.ManagedExecution
	verifiedProject := ""
	if old.Project == "" {
		// Bind an otherwise unscoped original admission to the repository when
		// available. Review without a repository may still be tried once, but
		// cannot later prove that the repository is unchanged for Recover.
		if repository, err := plane.InspectRepository(ctx, old.Directory); err == nil {
			verifiedProject = repository.ID
		}
	}
	if err := s.sessionCoord.service.IdleManagedReplacementAllowed(old, verifiedProject); err != nil {
		return empty, err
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
		return s.sessionCoord.service.IdleManagedReplacementAllowed(old, verifiedProject)
	}
	// Keep authorization live for every RPC but verify host loss separately
	// at the launch, native-open and publication boundaries. Repeating manager
	// censuses at every RPC can exhaust the native request's short deadline.
	boundary := func() error {
		if sameBoot {
			if _, err := verifyExit(); err != nil {
				return err
			}
		}
		return guard()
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
	// The profile key used by the live guard is sealed with a per-server
	// secret. Bind the durable intent to the normalized profile itself so an
	// unchanged configuration still matches after a process restart.
	digest := migrationConfiguration("managed-review-profile/v1", old, profile, policy.Revision, verifiedProject)
	intent := storage.OriginalAdmission{
		Scope: migrationConfiguration("managed-idle-review", old.Owner), RequestID: old.Revision(),
		Digest:   digest,
		NativeID: "pending:" + old.Revision(), Context: old.Revision(),
	}
	var result plane.ManagedExecution
	attempt := func(intent storage.OriginalAdmission, directory, project string, check func() error) (storage.OriginalAdmission, error) {
		var failure error
		admitted, err := s.store.AdmitOriginalResult(ctx, intent, func() (string, error) {
			result, failure = s.openIdleManagedReplacement(ctx, old, launch, *profile.NativeUID, profile, directory, project, exit, check, boundary)
			if failure != nil {
				return "", failure
			}
			return result.Revision(), nil
		})
		if err != nil {
			return admitted, err
		}
		return admitted, failure
	}
	parent, suffix := filepath.Dir(old.SupervisorDirectory), old.Revision()[:24]
	directory := filepath.Join(parent, "review-"+suffix)
	admitted, err := attempt(intent, directory, verifiedProject, guard)
	if err != nil {
		return empty, err
	}
	if recoverDiscard != nil && admitted.Disposition == "uncertain" && admitted.NativeID == intent.NativeID {
		// This is a duplicate of the original, never a replay. Its journal
		// reservation already matched the current claim, policy and profile.
		project := verifiedProject
		if old.Project != "" {
			project = old.Project
		}
		ready := func() error {
			repository, err := plane.InspectRepository(ctx, old.Directory)
			if err != nil || repository.ID != project || recoverDiscard() != nil || !recovery.ManagedCodexJournalAvailable(ctx, launch.NativeHome, old.Thread, old.Directory) {
				return workersupervisor.ErrRetained
			}
			return nil
		}
		if err := ready(); err != nil {
			return empty, err
		}
		provisional := spec
		provisional.Command = []string{launch.Binary, "app-server", "--listen", "unix://" + filepath.Join(directory, "native.sock")}
		discarded, err := workersupervisor.VerifyDiscardedNativeReview(directory, provisional, launch.BinarySHA256)
		if err != nil {
			return empty, err
		}
		// A deterministic, separate once-only slot and directory. In particular,
		// a failed or ambiguous Recover cannot consume the discard proof twice.
		intent.Scope = migrationConfiguration("managed-idle-review-recover", old.Owner)
		intent.Digest = migrationConfiguration(intent.Digest, discarded.ID)
		// Recheck after waiting for admission, before starting the worker.
		prelaunch := sync.OnceValue(ready)
		admitted, err = attempt(intent, filepath.Join(parent, "retry-"+suffix), project, func() error {
			if err := prelaunch(); err != nil {
				return err
			}
			if err := recoverDiscard(); err != nil {
				return err
			}
			return guard()
		})
		if err != nil {
			return empty, err
		}
	}
	if admitted.Disposition != "admitted" || result.Thread == "" {
		return empty, workersupervisor.ErrRetained
	}
	return result, nil
}

func (s *Server) openIdleManagedReplacement(ctx context.Context, old plane.ManagedExecution, launch native.ManagedLaunch, uid uint32, profile codexRuntimeProfile, directory, verifiedProject string, exit workersupervisor.WorkerExit, current, boundary func() error) (plane.ManagedExecution, error) {
	var empty plane.ManagedExecution
	if err := boundary(); err != nil {
		return empty, err
	}
	if err := current(); err != nil {
		return empty, err
	}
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
	if err := boundary(); err != nil {
		return empty, err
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
	if err := boundary(); err != nil {
		return empty, err
	}
	if verifiedProject != "" {
		repository, err := plane.InspectRepository(ctx, old.Directory)
		if err != nil || repository.ID != verifiedProject {
			return empty, errCodexUnavailable
		}
	}
	if err := guard(); err != nil {
		return empty, err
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
