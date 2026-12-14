package coordination

import (
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// CoordinationRef is the same native thread identity used by steering.
func (m ManagedExecution) CoordinationRef(node string) Ref {
	if len(m.NativeInstance) != 64 {
		return Ref{}
	}
	return Ref{Node: node, Owner: m.Owner, Session: "codex:" + m.Thread, Incarnation: m.NativeInstance[:32]}
}

func managedAgentClaim(tx *bolt.Tx, ref Ref) (ManagedExecution, error) {
	var empty ManagedExecution
	thread, ok := strings.CutPrefix(ref.Session, "codex:")
	b, err := managedExecutions(tx, false)
	if !ok || thread == "" || err != nil || b == nil {
		return empty, ErrUnauthorized
	}
	claim, exists, err := get[ManagedExecution](b, managedKey(ref.Owner, thread))
	if err != nil || !exists || !claim.valid() || !claim.Coordination || ref != claim.CoordinationRef(ref.Node) {
		return empty, ErrUnauthorized
	}
	if err := managedExecutionWritable(tx, claim); err != nil {
		return empty, ErrUnauthorized
	}
	return claim, nil
}

func managedMemberAuthorized(tx *bolt.Tx, member Member) bool {
	claim, err := managedAgentClaim(tx, member.Ref)
	return err == nil && member.Project != nil && member.Project.ID == claim.Project && member.Project.Worktree == claim.Directory
}

// ManagedAgentClaim resolves a previously verified scoped Ref to its retained
// execution. The caller must still verify the current native worker.
func (s *Service) ManagedAgentClaim(ref Ref) (ManagedExecution, error) {
	db, err := s.openDatabase()
	if err != nil {
		return ManagedExecution{}, err
	}
	var result ManagedExecution
	err = db.View(func(tx *bolt.Tx) error {
		var err error
		result, err = managedAgentClaim(tx, ref)
		return err
	})
	return result, err
}

// ProvisionManaged is launcher plumbing for a kernel-verified worker. The
// immutable claim and project are verified in the transaction issuing access.
func (s *Service) ProvisionManaged(node string, claim ManagedExecution, input MemberInput) (string, error) {
	if !claim.valid() || !claim.Coordination || !input.Active || input.ExecutionHost != node ||
		input.Transport != ManagedCodexTransport || input.Project == nil ||
		input.Project.Source != "verified-git" || input.Project.ID != claim.Project ||
		input.Project.Worktree != claim.Directory || input.Ref != claim.CoordinationRef(node) {
		return "", ErrUnauthorized
	}
	var token string
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		if current, err := managedAgentClaim(tx, input.Ref); err != nil || current != claim {
			return ErrUnauthorized
		}
		if err := updateMembers(tx, node, []MemberInput{input}, now, false); err != nil {
			return err
		}
		m, exists, err := get[Member](bucket(tx, "members"), input.Ref.Key())
		if err != nil || !exists || m.Revoked != nil || !m.Present || !m.Active {
			return ErrUnauthorized
		}
		if m.Awareness == "interface-unprovisioned" {
			m.Awareness = "interface-provisioned"
			if err := put(bucket(tx, "members"), input.Ref.Key(), m); err != nil {
				return err
			}
		}
		token = capability(tx, input.Ref)
		return nil
	})
	return token, err
}
