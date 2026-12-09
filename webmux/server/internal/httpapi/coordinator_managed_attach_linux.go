//go:build linux

package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

func (s *Server) openManagedThreadPane(ctx context.Context, owner, thread string) (session.Session, error) {
	var empty session.Session
	if !s.migrationOwnerAuthorized(owner) || !s.coordinatorEnabled() {
		return empty, plane.ErrUnauthorized
	}
	profile, key, err := s.codexRuntimeProfile(owner)
	if err != nil || profile.Version != 3 || !profile.ManagedExecutions || profile.NativeUID == nil || *profile.NativeUID != uint32(os.Geteuid()) {
		return empty, errCodexUnavailable
	}
	claims, err := s.sessionCoord.service.ManagedExecutions(owner)
	if err != nil {
		return empty, err
	}
	var claim plane.ManagedExecution
	for _, candidate := range claims {
		if candidate.Thread == thread {
			claim = candidate
			break
		}
	}
	if claim.Thread == "" || claim.SupervisorID == "" {
		return empty, plane.ErrManagedExecutionConflict
	}
	guard := func() error {
		_, fresh, err := s.codexRuntimeProfile(owner)
		if ctx.Err() != nil || err != nil || fresh != key || !s.coordinatorEnabled() || !s.migrationOwnerAuthorized(owner) {
			return plane.ErrUnauthorized
		}
		return s.sessionCoord.service.ManagedExecutionWritable(claim)
	}
	if err = guard(); err != nil {
		return empty, err
	}
	worker, err := native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: native.ManagedPeer{PID: claim.PID, StartTicks: claim.StartTicks, BinarySHA256: claim.BinarySHA256, Domain: claim.Domain}, Socket: claim.Socket, NativeHome: claim.NativeHome, Supervisor: workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory}})
	if err != nil {
		if worker != nil {
			worker.Close()
		}
		return empty, err
	}
	defer worker.Close()
	reservations := []native.ReservationSource{}
	for _, r := range profile.Reservations {
		reservations = append(reservations, native.ReservationSource{Path: r.Path, ApplicationID: r.ApplicationID, Contract: r.Contract})
	}
	current := func() error {
		if err := guard(); err != nil {
			return err
		}
		return worker.Check()
	}
	_, snapshot, err := worker.CatalogForThread(ctx, native.Enrollment{WebMuxOwner: owner, NativeUID: *profile.NativeUID, Reservations: reservations}, native.Thread{ID: claim.Thread, CreatedAt: claim.ThreadCreated, Cwd: claim.Directory}, current)
	if err != nil {
		return empty, err
	}
	launch, err := worker.InteractiveLaunch(ctx)
	if err != nil || launch.Directory != claim.Directory || launch.NativeHome != claim.NativeHome {
		return empty, errCodexUnavailable
	}
	if err = native.QualifyManagedLaunch(native.ManagedLaunch{Binary: launch.Binary, BinarySHA256: claim.BinarySHA256, AccountHome: launch.AccountHome, NativeHome: launch.NativeHome, Directory: launch.Directory, RuntimeBase: filepath.Dir(launch.Socket)}); err != nil {
		return empty, err
	}
	// No shell interprets these arguments. Only non-secret local home paths are
	// supplied; the official client reads its own local provider configuration.
	argv := []string{"/usr/bin/env", "HOME=" + launch.AccountHome, "CODEX_HOME=" + launch.NativeHome, launch.Binary, "resume", "--remote", "unix://" + launch.Socket, claim.Thread}
	pane, err := s.sessions.EnsureManagedAttachment(owner, claim.Thread, migrationConfiguration(claim), argv, claim.Directory, func() error {
		if err := current(); err != nil {
			return err
		}
		_, err := worker.InteractiveArguments(ctx)
		return err
	})
	if err != nil || pane.Title != "Managed Codex" {
		return pane, err
	}
	label := claim.Thread
	if snapshot.Thread.Name != nil && strings.TrimSpace(*snapshot.Thread.Name) != "" {
		label = *snapshot.Thread.Name
	} else if snapshot.Goal != nil {
		label = snapshot.Goal.Objective
	}
	label = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, label)), " ")
	text := []rune(label)
	if len(text) > 48 {
		label = string(text[:48]) + "…"
	}
	title := "Codex · " + label
	return s.sessions.Patch(owner, pane.ID, session.Patch{Title: &title})

}
