//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffadmission"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

type managedGitOutput struct {
	writer    io.Writer
	remaining int
}

func (w *managedGitOutput) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, checkpoint.ErrLimit
	}
	n, e := w.writer.Write(p)
	w.remaining -= n
	return n, e
}
func sourceGit(ctx context.Context, directory string, args ...string) (string, error) {
	command := []string{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", "core.hooksPath=/dev/null", "-c", "submodule.recurse=false", "-C", directory}
	command = append(command, args...)
	cmd := exec.CommandContext(ctx, "git", command...)

	for _, pair := range os.Environ() {
		if !strings.HasPrefix(pair, "GIT_") {
			cmd.Env = append(cmd.Env, pair)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1")
	var output bytes.Buffer
	cmd.Stdout = &managedGitOutput{writer: &output, remaining: 64 << 10}
	cmd.Stderr = io.Discard
	if e := cmd.Run(); e != nil {
		return "", fmt.Errorf("managed source Git operation failed: %w", e)
	}
	out := output.Bytes()

	return strings.TrimSpace(string(out)), nil
}

// A private clone must prove the source project and selected revision before
// it can use that project's task authority.
func verifyManagedSourceCheckout(ctx context.Context, directory, projectID, commit string) error {
	binding, err := plane.InspectRepository(ctx, directory)
	if err != nil {
		return err
	}
	if binding.Worktree != directory || binding.ID != projectID {
		return plane.ErrRepository
	}
	head, err := sourceGit(ctx, directory, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if head != commit {
		return plane.ErrRepository
	}
	return ctx.Err()
}

func (s *Server) launchManagedSource(ctx context.Context, owner, scope string, q managedSourceRequest) (storage.OriginalAdmission, error) {
	var empty storage.OriginalAdmission
	if !s.migrationOwnerAuthorized(owner) || !s.coordinatorEnabled() {
		return empty, plane.ErrUnauthorized
	}
	profile, key, e := s.codexRuntimeProfile(owner)
	if e != nil || profile.Version != 3 || !profile.ManagedExecutions || profile.NativeUID == nil || *profile.NativeUID != uint32(os.Geteuid()) {
		return empty, errCodexUnavailable
	}
	policy, e := handoffpolicy.Load(s.store, owner)
	if e != nil || policy.Worker == nil {
		return empty, handoffpolicy.ErrDenied
	}
	project, e := plane.InspectRepository(ctx, q.Directory)
	if e != nil || project == nil || project.Worktree != q.Directory {
		return empty, plane.ErrRepository
	}
	commit, e := sourceGit(ctx, q.Directory, "rev-parse", "--verify", "HEAD")
	if e != nil {
		return empty, e
	}
	origin, e := sourceGit(ctx, q.Directory, "config", "--local", "--get", "remote.origin.url")
	if e != nil {
		return empty, e
	}
	if strings.Contains(origin, "://") {
		parsed, e := url.Parse(origin)
		if e != nil {
			return empty, plane.ErrRepository
		}
		if parsed.Scheme == "ssh" && parsed.User != nil {
			parsed.User = url.User(parsed.User.Username())
		} else {
			parsed.User = nil
		}
		origin = parsed.String()
	}
	node, e := s.coordinationNode()
	if e != nil {
		return empty, e
	}
	c := managedSourceContext{Contract: "webmux-managed-source/v1", ID: evaluatorDigest(scope + "\n" + q.Request), Owner: owner, Node: node, Request: q, Worker: *policy.Worker, Profile: key, Policy: policy.Revision, Commit: commit, Repository: project.Repository, Origin: origin}
	raw, e := json.Marshal(c)
	if e != nil || len(raw) > 8192 {
		return empty, storage.ErrOriginalConflict
	}
	guard := func() error {
		_, fresh, e := s.codexRuntimeProfile(owner)
		settings, policyErr := handoffpolicy.Load(s.store, owner)
		if ctx.Err() != nil || e != nil || fresh != key || policyErr != nil || settings.Revision != policy.Revision || !s.migrationOwnerAuthorized(owner) || !s.coordinatorEnabled() {
			return plane.ErrUnauthorized
		}
		return nil
	}
	if e = executiondomain.Preflight(ctx); e != nil {
		return empty, e
	}
	// This is an explicit administrator creation request, not passive recovery.
	if _, e = s.store.InitializeOriginalOperations(ctx); e != nil {
		return empty, e
	}
	input := storage.OriginalAdmission{Scope: scope, RequestID: q.Request, Digest: migrationConfiguration(q), NativeID: "pending:" + c.ID, Context: string(raw)}
	return s.store.AdmitOriginalResult(ctx, input, func() (id string, reason error) {
		phase := "private-home"
		defer func() {
			if reason != nil {
				s.logger.Warn("managed source creation retained without replay", "phase", phase, "error", reason)
			}
		}()
		if guard() != nil {
			return "", storage.ErrOriginalRejected
		}
		if _, e := handoffadmission.PrepareSource(ctx, c.Worker, c.ID, migrationConfiguration(c.Worker, key), guard); e != nil {
			return "", e
		}
		paths := handoffadmission.SourcePaths(c.Worker, c.ID)
		// A fresh private checkout is a NEW job. Dirty source progress and an existing
		// agent conversation are not copied or described as a migration.
		phase = "private-checkout"
		if _, e := sourceGit(ctx, q.Directory, "clone", "--local", "--no-hardlinks", "--dissociate", "--no-checkout", q.Directory, paths.Scratch); e != nil {
			return "", e
		}
		if _, e := sourceGit(ctx, paths.Scratch, "remote", "set-url", "origin", c.Origin); e != nil {
			return "", e
		}
		if _, e := sourceGit(ctx, paths.Scratch, "checkout", "--detach", c.Commit); e != nil {
			return "", e
		}
		if e := checkpoint.CheckSelfContainedGit(paths.Scratch); e != nil {
			return "", e
		}
		phase = "project-authority"
		if err := verifyManagedSourceCheckout(ctx, paths.Scratch, project.ID, c.Commit); err != nil {
			return "", err
		}
		inventory, err := s.sessionCoord.service.TaskInventory(node, owner, project.ID, "", 1)
		if err != nil {
			return "", err
		}
		pinned := false
		for _, pin := range inventory.Authorities {
			if pin.Project == project.ID {
				if pin.Node != node {
					return "", storage.ErrOriginalRejected
				}
				pinned = true
			}
		}
		if !pinned {
			if _, err = s.sessionCoord.service.PinTaskAuthority(node, owner, project.ID, node); err != nil {
				return "", err
			}
		}
		if guard() != nil {
			return "", plane.ErrUnauthorized
		}
		phase = "supervised-worker"
		launch := native.ManagedLaunch{Binary: c.Worker.Binary, BinarySHA256: c.Worker.BinarySHA256, AccountHome: c.Worker.AccountHome, NativeHome: paths.NativeHome, Directory: paths.Scratch, RuntimeBase: c.Worker.RuntimeRoot}
		worker, _, e := native.StartSupervisedManagedWorker(ctx, launch, paths.SupervisorDirectory)
		registered := false
		defer func() {
			if worker != nil && !registered {
				worker.Close()
			}
		}()
		if e != nil {
			return "", e
		}
		sources := []native.ReservationSource{}
		for _, r := range profile.Reservations {
			sources = append(sources, native.ReservationSource{Path: r.Path, ApplicationID: r.ApplicationID, Contract: r.Contract})
		}
		catalog, e := native.NewAuthorizedCatalog(worker.NativeClient(), native.Enrollment{WebMuxOwner: owner, NativeUID: *profile.NativeUID, Reservations: sources})
		if e != nil {
			return "", e
		}
		phase = "explicit-goal"
		var coordination *native.ManagedCoordination
		var public string
		if s.sessionCoord.endpoint != "" {
			executable, err := os.Executable()
			if err != nil {
				return "", err
			}
			random := make([]byte, 16)
			if _, err := rand.Read(random); err != nil {
				return "", err
			}
			invocation := hex.EncodeToString(random)
			credential, key, cleanup, err := workerbinding.New(invocation)
			if err != nil {
				return "", err
			}
			defer cleanup()
			public = key
			coordination = &native.ManagedCoordination{
				Helper: executable, AccessFile: managedAccessPath(paths.NativeHome),
				Server: "webmux_" + c.ID[:12], CredentialFile: credential, Invocation: invocation,
			}
		}
		thread, paused, e := catalog.CreateManagedGoal(ctx, owner, paths.Scratch, q.Goal, q.Budget, coordination, func() error {
			if guard() != nil {
				return plane.ErrUnauthorized
			}
			return worker.Check()
		})
		if e != nil {
			return "", e
		}
		verifiedGrant := false
		if coordination != nil {
			phase = "coordination-proof"
			random := make([]byte, 16)
			if _, err := rand.Read(random); err != nil {
				return "", err
			}
			probe, stop := context.WithTimeout(ctx, 3*time.Second)
			_, err := catalog.WorkerBinding(probe, owner, paused, coordination.Server, public,
				coordination.Invocation, hex.EncodeToString(random), func() error {
					if guard() != nil {
						return plane.ErrUnauthorized
					}
					return worker.Check()
				})
			stop()
			// A native template can explicitly disable this MCP registration.
			// Leave its policy in effect and release the exactly paused goal.
			verifiedGrant = err == nil
		}
		phase = "owned-registration"
		claim, e := s.registerManagedCodex(ctx, owner, worker, thread, project.ID, verifiedGrant, guard)
		if e != nil {
			return "", e
		}
		registered = true
		if verifiedGrant {
			phase = "coordination-grant"
			observation := s.observeManagedCoordination(ctx, node, claim, key)
			if observation.member.Project == nil {
				return "", plane.ErrUnauthorized
			}
			var access coordinationclient.Access
			if err := s.sessions.WithCoordinationSnapshot(func(_ []session.Session) error {
				// Publish the verified member with issuance serialized against
				// ordinary broker membership snapshots. Write the file outside
				// the broker lock before releasing the paused native goal.
				s.sessionCoord.bindingsMu.Lock()
				if s.sessionCoord.managedBindings == nil {
					s.sessionCoord.managedBindings = make(map[string]managedCoordinationObservation)
				}
				s.sessionCoord.managedBindings[managedCodexKey(claim.Owner, claim.Thread)] = observation
				s.sessionCoord.bindingsMu.Unlock()
				var err error
				access, err = s.managedAccess(node, claim, observation.member)
				return err
			}); err != nil {
				return "", err
			}
			if err := coordinationclient.WriteAccess(managedAccessPath(claim.NativeHome), access); err != nil {
				return "", err
			}
		}
		phase = "initial-resume"
		if err := verifyManagedSourceCheckout(ctx, paths.Scratch, project.ID, c.Commit); err != nil {
			return "", err
		}
		resumed, e := catalog.ResumeGoal(ctx, owner, paused, func() error {
			if guard() != nil || s.sessionCoord.service.ManagedExecutionWritable(claim) != nil {
				return plane.ErrUnauthorized
			}
			return worker.Check()
		})
		if e != nil || resumed.Outcome != "acknowledged" && resumed.Outcome != "postcondition_observed" {
			return "", native.ErrUnavailable
		}
		return thread.ID, nil
	})
}
func (s *Server) observeManagedSource(ctx context.Context, owner string, record storage.OriginalAdmission) (managedSourceView, error) {
	out := managedSourceView{Request: record.RequestID, Disposition: record.Disposition, State: "launch-uncertain"}
	if record.Disposition == "admitted" {
		out.State = "registration-unavailable"
	}
	if record.Disposition == "rejected" {
		out.State = "creation-refused"
	}
	scope, e := s.managedSourceScope(owner)
	if e != nil {
		return out, e
	}
	c, e := decodeManagedSource(owner, scope, record)
	if e != nil {
		return out, e
	}
	if !s.coordinatorEnabled() {
		out.State = "coordinator-disabled"
		return out, nil
	}
	profile, _, e := s.codexRuntimeProfile(owner)
	if e != nil || profile.Version != 3 || !profile.ManagedExecutions || profile.NativeUID == nil || *profile.NativeUID != uint32(os.Geteuid()) {
		out.State = "enrollment-inactive"
		return out, nil
	}
	claims, e := s.sessionCoord.service.ManagedExecutions(owner)
	if e != nil {
		return out, e
	}
	paths := handoffadmission.SourcePaths(c.Worker, c.ID)
	for _, claim := range claims {
		if claim.NativeHome != paths.NativeHome || claim.SupervisorDirectory != paths.SupervisorDirectory || claim.Directory != paths.Scratch || claim.BinarySHA256 != c.Worker.BinarySHA256 {
			continue
		}
		if record.NativeID != "pending:"+c.ID && record.NativeID != claim.Thread {
			return out, plane.ErrManagedExecutionConflict
		}
		out.Session = "codex:" + claim.Thread
		out.Directory = claim.Directory
		out.State = "registered"
		if s.sessionCoord.service.ManagedExecutionWritable(claim) != nil {
			out.State = "migration-fenced"
			return out, nil
		}
		worker, e := native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: native.ManagedPeer{PID: claim.PID, StartTicks: claim.StartTicks, BinarySHA256: claim.BinarySHA256, Domain: claim.Domain}, Socket: claim.Socket, NativeHome: claim.NativeHome, Supervisor: workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory}})
		if worker == nil || e != nil {
			if worker != nil {
				worker.Close()
			}
			out.State = "worker-unavailable"
			return out, nil
		}
		defer worker.Close()
		if s.sessionCoord.service.ManagedExecutionWritable(claim) != nil || ctx.Err() != nil || !s.coordinatorEnabled() {
			out.State = "migration-fenced"
			return out, nil
		}
		if e := native.QualifyManagedLaunch(native.ManagedLaunch{Binary: c.Worker.Binary, BinarySHA256: c.Worker.BinarySHA256, AccountHome: c.Worker.AccountHome, NativeHome: paths.NativeHome, Directory: paths.Scratch, RuntimeBase: c.Worker.RuntimeRoot}); e != nil {
			out.State = "attachment-unavailable"
			return out, nil
		}
		interactive, err := worker.InteractiveArguments(ctx)
		if err != nil {
			out.State = "attachment-unavailable"
			return out, nil
		}
		out.Binary = c.Worker.Binary
		out.Arguments = append([]string{"resume"}, interactive...)
		out.Arguments = append(out.Arguments, claim.Thread)
		return out, nil
	}
	return out, nil
}
