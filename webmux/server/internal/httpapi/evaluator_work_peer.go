package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
)

type peerWorkPlacementBinding struct {
	Key   string              `json:"peer_scope_key"`
	Scope uint64              `json:"peer_scope_generation"`
	Route plane.RemoteRoute   `json:"route"`
	Offer plane.PeerWorkOffer `json:"offer"`
}

type peerWorkCandidate struct {
	binding  peerWorkPlacementBinding
	hardware *hostmetrics.Snapshot
}

func eligiblePeerWorkView(node string, a plane.WorkAssignment, job coordinationPeerJob, scope *coordinationPeerScope, view plane.PeerView, now time.Time) bool {
	if scope == nil || scope.serial == 0 || !job.peer.CoordinationWork || job.peer.CoordinationOwner != a.Owner || job.project != a.Project || view.State != "current" || view.Expires == nil || !now.Before(*view.Expires) || view.Snapshot == nil {
		return false
	}
	p := view.Snapshot
	return p.Enabled && p.Node == job.peer.Identity.NodeID && p.Owner == job.peer.Identity.Owner && p.Project == a.Project && p.SourceNode == node && p.SourceOwner == a.Owner && p.Work != nil && p.Work.NativeDelivery == plane.PeerNativeDeliveryContract && p.Work.Valid(p.Node, p.Owner, p.Project, p.AuthorityTime) && p.Hardware != nil && p.Hardware.Fresh(now) && p.Hardware.OS == a.Spec.Needs.OS && p.Hardware.Arch == a.Spec.Needs.Arch && p.Hardware.CPU.Utilization.Value != nil && p.Hardware.Memory.Available.Value != nil
}

func (s *Server) peerWorkCandidates(node string, a plane.WorkAssignment) []peerWorkCandidate {
	rows := []peerWorkCandidate{}
	jobs, err := s.coordinationPeerJobs(nil, coordinationPeerProject{owner: a.Owner, project: a.Project})
	if err != nil {
		return rows
	}
	cache := &s.sessionCoord.peers
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	now := time.Now().UTC()
	// Iterate peers before their offers. The caller rotates this bounded list;
	// native IDs, source paths and invocation credentials never cross the wire.
	byPeer := [][]peerWorkCandidate{}
	for _, job := range jobs {
		view, found := cache.values[job.key]
		scope := cache.scopes[job.key]
		if !found || !eligiblePeerWorkView(node, a, job, scope, view, now) {
			continue
		}
		p := view.Snapshot
		route := plane.RemoteRoute{Peer: job.peer.ID, Node: job.peer.Identity.NodeID, Owner: job.peer.Identity.Owner, TLSKey: job.peer.Identity.TLSKey, Epoch: p.HistoryEpoch, Project: a.Project}
		if !route.Valid() || route.Node == node {
			continue
		}
		candidates := []peerWorkCandidate{}
		for _, offer := range p.Work.Offers {
			if plane.PeerWorkSelectionClosed(a, route, offer) || offer.Context != a.Spec.ContextDigest || !now.Before(offer.Expires) || !plane.WorkFitsObservation(a.Spec.Needs, *p.Hardware, offer.HomeFilesystem, now) {
				continue
			}
			candidates = append(candidates, peerWorkCandidate{binding: peerWorkPlacementBinding{Key: job.key, Scope: scope.serial, Route: route, Offer: offer}, hardware: p.Hardware})
		}
		sort.Slice(candidates, func(i, j int) bool {
			return candidates[i].binding.Offer.Worker.Key() < candidates[j].binding.Offer.Worker.Key()
		})
		if len(candidates) > 0 {
			byPeer = append(byPeer, candidates)
		}
	}
	for round := 0; round < 16; round++ {
		for _, candidates := range byPeer {
			if round < len(candidates) {
				rows = append(rows, candidates[round])
			}
		}
	}
	return rows
}

func peerWorkPlacementObservation(node string, a plane.WorkAssignment, c peerWorkCandidate) evaluator.Observation {
	binding, _ := json.Marshal(workPlacementBinding{WorkDigest: workPlacementDigest(a), Assignment: a.ID, Worker: c.binding.Offer.Worker, OfferRevision: c.binding.Offer.Revision, Peer: &c.binding})
	anticipated := a
	anticipated.ID = (plane.PeerWorkEnvelope{SourceNode: node, SourceOwner: a.Owner, Assignment: a.ID}).DestinationID()
	anticipated.Fence = 1
	input, _ := workDeliveryText(anticipated)
	if input != "" {
		input = "WebMux independent evaluator: " + input
	}
	evidence, _ := json.Marshal(map[string]any{"work": a.Spec, "parent_scope_sha256": evaluatorDigest(a.ParentScope), "peer_worker": c.binding.Offer, "hardware": c.hardware, "native_delivery_contract": plane.PeerNativeDeliveryContract, "admission": "Observed eligible peer only. The selected identity is retained before network effects; destination admission independently rechecks worker, committed context and measured capacity. The original source goal and uncommitted edits stay local; only the frozen committed input is delegated. Notification grants no worker start."})
	return evaluator.Observation{ID: "work-placement:" + evaluatorDigest(string(binding)), Kind: "work-placement", Host: c.binding.Route.Node, State: "remote candidate; admission required", Evidence: string(evidence), Binding: string(binding), ActionInput: input, CanSteer: input != "" && len(evidence) <= 24000}
}

func (s *Server) peerWorkPlacementObservations(node string, a plane.WorkAssignment, position map[string]uint64) []evaluator.Observation {
	out := []evaluator.Observation{}
	rows := s.peerWorkCandidates(node, a)
	if len(rows) == 0 {
		return out
	}
	offset := observationIndex(position, "peer-work-candidates:"+a.ID, len(rows))
	for i := 0; i < min(4, len(rows)); i++ {
		o := peerWorkPlacementObservation(node, a, rows[(offset+i)%len(rows)])
		if o.CanSteer {
			out = append(out, o)
		}
	}
	return out
}

func (s *Server) currentPeerWorkSelection(node string, a plane.WorkAssignment, b peerWorkPlacementBinding) bool {
	for _, c := range s.peerWorkCandidates(node, a) {
		if c.binding == b {
			return true
		}
	}
	return false
}

func (s *Server) placeObservedPeerWork(ctx context.Context, owner string, o evaluator.Observation, b workPlacementBinding, current func() error) (string, error) {
	node, err := s.coordinationNode()
	if err != nil {
		return "", err
	}
	a, err := s.sessionCoord.service.WorkAssignment(node, owner, b.Assignment)
	if err != nil || b.Peer == nil || b.WorkDigest != workPlacementDigest(a) || b.Worker != b.Peer.Offer.Worker || b.OfferRevision != b.Peer.Offer.Revision || b.NativeSession != "" || b.Invocation != "" {
		return "", evaluatorRefused("The remote placement is not bound to this owner's immutable work.")
	}
	if a.PeerExecution != nil {
		if a.PeerExecution.Route != b.Peer.Route || a.PeerExecution.Envelope.Worker != b.Worker || a.PeerExecution.Envelope.OfferRevision != b.OfferRevision {
			return "", evaluatorRefused("This unit already selected a different route; no retargeting is permitted.")
		}
		updated, err := s.progressPeerWork(ctx, a, current)
		return peerWorkProgressDetail(updated), err
	}
	if a.State != "proposed" || !s.currentPeerWorkSelection(node, a, *b.Peer) {
		return "", evaluatorRefused("The peer scope, delivery support, offer or hardware observation changed.")
	}
	anticipated := peerWorkPlacementObservation(node, a, peerWorkCandidate{binding: *b.Peer})
	if o.ActionInput != anticipated.ActionInput || !workScopeDeliverable(a.Spec.Scope) {
		return "", evaluatorRefused("The full bound native work input changed or cannot be delivered.")
	}
	parent, contextProof, err := s.peerWorkSourceContext(ctx, a)
	if err != nil {
		return "", evaluatorRefused("Fresh original source goal or frozen committed context is unavailable.")
	}
	if current() != nil || parent.assert() != nil || !s.currentPeerWorkSelection(node, a, *b.Peer) {
		return "", evaluatorRefused("Peer or source authorization changed during placement.")
	}
	a, err = s.sessionCoord.service.PreparePeerWork(node, owner, a.ID, b.Peer.Route, b.Peer.Offer, parent.input, contextProof)
	if err != nil {
		return "", evaluatorRefused("The immutable peer selection could not be retained; no admission sent.")
	}
	updated, err := s.progressPeerWork(ctx, a, current)
	return peerWorkProgressDetail(updated), err
}

func peerWorkProgressDetail(a plane.WorkAssignment) string {
	if a.PeerExecution == nil {
		if a.State == "proposed" && len(a.ClosedPeerWork) > 0 {
			return "The destination retained no-admission exclusion evidence. The original independent unit is queued for a fresh eligible worker selection; no execution or native stop is claimed."
		}
		return "Peer work progress is unavailable; no new destination selected."
	}
	return fmt.Sprintf("assignment=%s destination=%s worker=%s state=%s transport=%s; notification/admission is not worker execution or source acceptance", a.ID, a.PeerExecution.Route.Node, a.PeerExecution.Envelope.Worker.Session, a.State, a.PeerExecution.Transport)
}
