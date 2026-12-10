package coordination

import (
	"errors"
	"time"

	bolt "go.etcd.io/bbolt"
)

const PeerNativeDeliveryContract = "webmux-peer-native-delivery/v2"

// Peer offers are observations, never capacity permits. Native IDs, invocation
// secrets, source paths and other projects are kept on the execution host.
type PeerWorkOffer struct {
	HomeFilesystem bool      `json:"uses_sampled_home_filesystem"`
	Worker         Ref       `json:"worker"`
	Project        string    `json:"project_id"`
	Context        string    `json:"context_sha256"`
	Revision       uint64    `json:"offer_revision"`
	Expires        time.Time `json:"expires_at"`
}
type PeerWorkSnapshot struct {
	NativeDelivery     string          `json:"native_delivery_contract,omitempty"`
	Contract           string          `json:"contract"`
	Offers             []PeerWorkOffer `json:"offers"`
	Incomplete         bool            `json:"incomplete"`
	ExecutionAdmission bool            `json:"execution_admission"`
}

func (s PeerWorkSnapshot) Valid(node, owner, project string, at time.Time) bool {
	if s.Contract != AssignmentContract || s.ExecutionAdmission || at.IsZero() || len(s.Offers) > 16 || s.NativeDelivery != "" && !validText(s.NativeDelivery, 128) {
		return false
	}
	seen := map[string]bool{}
	for _, o := range s.Offers {
		if !validRef(o.Worker) || o.Worker.Node != node || o.Worker.Owner != owner || o.Project != project || !validHex(o.Context, 32) || o.Revision == 0 || !o.Expires.After(at) || o.Expires.After(at.Add(120*time.Second)) || seen[o.Worker.Key()] {
			return false
		}
		seen[o.Worker.Key()] = true
	}
	return true
}

// No task-authority pin is needed to advertise an explicit local offer. This
// does not elect a local task authority when the project is pinned remotely.
func (s *Service) PeerWorkOffers(node, owner, project string, inputs []MemberInput) (PeerWorkSnapshot, time.Time, error) {
	out := PeerWorkSnapshot{Contract: AssignmentContract, NativeDelivery: PeerNativeDeliveryContract, Offers: []PeerWorkOffer{}}
	var at time.Time
	if !validText(owner, 256) || !ValidProjectSelector(project) {
		return out, at, ErrInvalid
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		at = now
		currentRuns := map[Ref]uint64{}
		for _, input := range inputs {
			if input.Active {
				currentRuns[input.Ref] = input.BrokerRun
			}
		}
		all, err := readAll[WorkAssignment](bucket(tx, "work_assignments"))
		if err != nil {
			return err
		}
		offers, err := readAll[WorkOffer](bucket(tx, "work_offers"))
		if err != nil {
			return err
		}
		for _, offer := range offers {
			run, current := currentRuns[offer.Worker]
			if !current || run != offer.BrokerRun || offer.Worker.Owner != owner || offer.Project != project || offer.ExecutionHost != node {
				continue
			}
			if _, err = usableOffer(tx, node, owner, project, offer.Worker, offer.Revision, offer.ContextDigest, now); err != nil {
				if err == ErrAssignmentConflict {
					continue
				}
				return err
			}
			if err = s.admitAssignmentMember(tx, owner, project, offer.Worker, "work-offer"); err != nil {
				if errors.Is(err, ErrExternalAuthority) {
					continue
				}
				return err
			}
			busy := false
			for _, held := range all {
				if holdsCapacity(held) && held.Worker != nil && (*held.Worker == offer.Worker || held.Worktree == offer.Worktree || held.SourceWorktree == offer.Worktree) {
					busy = true
					break
				}
			}
			if busy {
				continue
			}
			if len(out.Offers) == 16 {
				out.Incomplete = true
				break
			}
			out.Offers = append(out.Offers, PeerWorkOffer{HomeFilesystem: offer.HomeFilesystem, Worker: offer.Worker, Project: project, Context: offer.ContextDigest, Revision: offer.Revision, Expires: offer.Expires})
		}
		return nil
	})
	return out, at, err
}
