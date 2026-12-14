package httpapi

import (
	"context"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/auth"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

type managedCoordinationObservation struct {
	member  plane.MemberInput
	expires time.Time
}

func (s *Server) refreshManagedCoordination(ctx context.Context, node string) {
	policy := s.coordinationBindingsPolicy()
	accounts, err := auth.LoadConfig(s.store)
	if err != nil {
		s.publishManagedCoordination(policy, nil, nil)
		return
	}
	owners := []string{"anonymous"}
	if accounts.Auth.Mode == "local" {
		owners = make([]string, 0, len(accounts.Auth.Users))
		for _, account := range accounts.Auth.Users {
			owners = append(owners, account.Username)
		}
	}
	type candidate struct {
		claim   plane.ManagedExecution
		profile string
	}
	var candidates []candidate
	current := make(map[string]bool)
	for _, owner := range owners {
		profile, revision, err := s.codexRuntimeProfile(owner)
		if err != nil || !profile.ManagedExecutions {
			continue
		}
		claims, err := s.sessionCoord.service.ManagedExecutions(owner)
		if err != nil {
			continue
		}
		for _, claim := range claims {
			if claim.Project != "" && claim.SupervisorID != "" {
				candidates = append(candidates, candidate{claim, revision})
				current[managedCodexKey(claim.Owner, claim.Thread)] = true
			}
		}
	}

	observed := make(map[string]managedCoordinationObservation)
	if len(candidates) > 0 {
		for i := 0; i < len(candidates) && ctx.Err() == nil; i++ {
			c := candidates[s.sessionCoord.managedCursor%len(candidates)]
			s.sessionCoord.managedCursor = (s.sessionCoord.managedCursor + 1) % len(candidates)
			key := managedCodexKey(c.claim.Owner, c.claim.Thread)
			probe, cancel := context.WithTimeout(ctx, time.Second)
			observed[key] = s.observeManagedCoordination(probe, node, c.claim, c.profile)
			cancel()
		}
	}
	s.publishManagedCoordination(policy, current, observed)
}

func (s *Server) observeManagedCoordination(ctx context.Context, node string, claim plane.ManagedExecution, profile string) managedCoordinationObservation {
	var empty managedCoordinationObservation
	guard := func() error {
		_, current, err := s.codexRuntimeProfile(claim.Owner)
		if ctx.Err() != nil || err != nil || current != profile || !s.coordinatorEnabled() || !s.federationOwnerAllowed(claim.Owner) {
			return plane.ErrUnauthorized
		}
		return s.sessionCoord.service.ManagedExecutionWritable(claim)
	}
	if guard() != nil {
		return empty
	}
	// Reattach through the kernel-qualified supervisor after restart. The
	// observation owns a client only and has no process lifecycle authority.
	catalog := &managedCodexCatalog{server: s, profile: profile}
	worker, err := catalog.binding(claim)
	if err != nil {
		worker, err = s.restoreManagedCodex(ctx, claim, profile, guard)
		if err != nil {
			return empty
		}
		defer worker.release()
	}
	project, err := plane.InspectRepository(ctx, claim.Directory)
	if err != nil || project.ID != claim.Project || project.Worktree != claim.Directory || worker.current() != nil || guard() != nil {
		return empty
	}
	return managedCoordinationObservation{
		member: plane.MemberInput{
			Ref:    plane.Ref{Node: node, Owner: claim.Owner, Session: "codex:" + claim.Thread, Incarnation: claim.NativeInstance[:32]},
			Active: true, Transport: plane.ManagedCodexTransport, ExecutionHost: node,
			Project: project, ProjectStatus: project.Source, Interface: "managed-native-peer",
		},
		expires: time.Now().Add(30 * time.Second),
	}
}

func (s *Server) publishManagedCoordination(policy *coordinationBindingRequest, current map[string]bool, observed map[string]managedCoordinationObservation) {
	s.sessionCoord.bindingsMu.Lock()
	defer s.sessionCoord.bindingsMu.Unlock()
	if s.sessionCoord.bindingsPolicy != policy {
		return
	}
	if s.sessionCoord.managedBindings == nil {
		s.sessionCoord.managedBindings = make(map[string]managedCoordinationObservation)
	}
	for key := range s.sessionCoord.managedBindings {
		if !current[key] {
			delete(s.sessionCoord.managedBindings, key)
		}
	}
	for key, observation := range observed {
		if observation.member.Project == nil {
			delete(s.sessionCoord.managedBindings, key)
		} else {
			s.sessionCoord.managedBindings[key] = observation
		}
	}
}
