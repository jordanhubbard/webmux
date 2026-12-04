package coordination

import (
	bolt "go.etcd.io/bbolt"
)

// ExternalSessionID names the synthetic sender of owner-API messages. It is not
// a session and cannot hold claims, reservations or a capability.
const ExternalSessionID = "owner-api"

// externalSender is the From reference of a message an authenticated owner sends
// through the HTTP API rather than from inside a session.
func externalSender(node, owner string) Ref {
	return Ref{Node: node, Owner: owner, Session: ExternalSessionID, Incarnation: "0000000000000000"}
}

// SendFromOwner admits one message from the authenticated owner (not a session)
// to one of that owner's present local members. The request uses the same
// validation as the in-session "message" action; the recipient needs no project. A retry of the same request ID
// with identical content returns the original record; changed content is refused.
// Nothing is typed into the terminal: the recipient reads it from its inbox.
func (s *Service) SendFromOwner(node, owner string, inputs []MemberInput, request Request) (Result, Message, error) {
	return s.sendFromOwner(node, owner, externalSender(node, owner), inputs, request)
}

// SendFromPeerOwner admits an owner message that arrived from a granted peer
// server. The sender is the peer's owner-api identity (its node and account), so
// the same request ID from two origins never collides. Target and validation
// rules are those of SendFromOwner, with owner naming the receiving account.
func (s *Service) SendFromPeerOwner(node, owner string, sender SenderScope, inputs []MemberInput, request Request) (Result, Message, error) {
	if !ValidSenderScope(sender.Node, sender.Owner) || sender.Node == node {
		return Result{}, Message{}, ErrInvalid
	}
	return s.sendFromOwner(node, owner, externalSender(sender.Node, sender.Owner), inputs, request)
}

func (s *Service) sendFromOwner(node, owner string, from Ref, inputs []MemberInput, request Request) (Result, Message, error) {
	if request.Action != "message" || !validateRequest(request) || request.Target.Owner != owner {
		return Result{}, Message{}, ErrInvalid
	}
	db, err := s.database()
	if err != nil {
		return Result{}, Message{}, err
	}
	var result Result
	var sent Message
	var admitted error
	err = db.Update(func(tx *bolt.Tx) error {
		now := s.Now()
		if err := initialize(tx, node, now); err != nil {
			return err
		}
		now, err := authorityTime(tx, now)
		if err != nil {
			return err
		}
		if err = syncMembers(tx, node, inputs, now); err != nil {
			return err
		}
		if !enabled(tx) {
			admitted = ErrDisabled
			return nil
		}
		target, exists, err := get[Member](bucket(tx, "members"), request.Target.Key())
		if err != nil {
			return err
		}
		if !exists || target.Ref != *request.Target || target.Ref.Node != node || target.Ref.Owner != owner || !target.Present || target.Revoked != nil {
			result = Result{Status: "recipient-unavailable"}
			return nil
		}
		// An owner message is addressed by (node, session), not by project: the
		// recipient may have no verified project binding. It is then admitted with an
		// empty project and shown to the recipient by its owner-api sender.
		project := projectID(target)
		id := digest([]byte("message\n" + from.Key() + "\n" + request.ID))
		old, exists, err := get[Message](bucket(tx, "messages"), id)
		if err != nil {
			return err
		}
		if exists {
			if old.To != target.Ref || old.Kind != request.Kind || old.Text != request.Text {
				admitted = ErrInvalid
				return nil
			}
			sent, result = old, Result{Status: "admitted", Record: old.ID, State: old.State}
			return nil
		}
		sent, err = addMessage(tx, Message{ID: id, From: from, To: target.Ref, Project: project, Kind: request.Kind, Text: request.Text, State: "admitted", Created: now})
		result = Result{Status: "admitted", Record: sent.ID, State: "admitted"}
		return err
	})
	if err == nil {
		err = admitted
	}
	return result, sent, err
}
