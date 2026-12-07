package evaluator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

// Bound private coverage state independently of the number of past sessions.
// Eviction causes a conservative new review, never execution admission.
const maxReviewedObservations = 4096
const maxEvaluatorStateBytes = 4 << 20

type reviewedObservation struct {
	Digest   string    `json:"digest"`
	LastSeen time.Time `json:"last_seen"`
}

type observationDigest struct{ key, digest string }

func observationDigests(observations []Observation) []observationDigest {
	result := make([]observationDigest, 0, len(observations))
	for _, observation := range observations {
		observation.ObservedAt = ""
		identity, _ := json.Marshal([3]string{observation.Kind, observation.Host, observation.ID})
		evidence, _ := json.Marshal(observation)
		key, digest := sha256.Sum256(identity), sha256.Sum256(evidence)
		result = append(result, observationDigest{hex.EncodeToString(key[:]), hex.EncodeToString(digest[:])})
	}
	return result
}

// Caller holds e.mu. A bounded window may contain only some known targets;
// their order, overlap or absence from another partial window is not new work.
func (e *Engine) reviewedWindowLocked(digests []observationDigest, now time.Time) bool {
	known := true
	for _, digest := range digests {
		previous, ok := e.state.ReviewedObservations[digest.key]
		if !ok || previous.Digest != digest.digest {
			known = false
			continue
		}
		previous.LastSeen = now
		e.state.ReviewedObservations[digest.key] = previous
	}
	return known
}

// Remember only a successfully completed review (or its exact legacy window).
// Failed/cancelled/invalidated reviews must leave changed evidence unreviewed.
func (e *Engine) rememberReviewedLocked(digests []observationDigest, now time.Time) {
	if e.state.ReviewedObservations == nil {
		e.state.ReviewedObservations = make(map[string]reviewedObservation)
	}
	for _, digest := range digests {
		e.state.ReviewedObservations[digest.key] = reviewedObservation{Digest: digest.digest, LastSeen: now}
	}
	e.pruneReviewedLocked()
}

func (e *Engine) pruneReviewedLocked() {
	e.pruneReviewedToLocked(maxReviewedObservations)
}

func (e *Engine) pruneReviewedToLocked(limit int) {
	if len(e.state.ReviewedObservations) <= limit {
		return
	}
	keys := make([]string, 0, len(e.state.ReviewedObservations))
	for key := range e.state.ReviewedObservations {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := e.state.ReviewedObservations[keys[i]], e.state.ReviewedObservations[keys[j]]
		if a.LastSeen.Equal(b.LastSeen) {
			return keys[i] < keys[j]
		}
		return a.LastSeen.Before(b.LastSeen)
	})
	for _, key := range keys[:len(keys)-limit] {
		delete(e.state.ReviewedObservations, key)
	}
}

// Coverage hashes are disposable. They must not crowd out the existing audit,
// attempt history or cooldowns, or produce a state file New cannot restore.
func (e *Engine) marshalStateLocked() ([]byte, error) {
	e.pruneReviewedLocked()
	raw, err := json.Marshal(e.state)
	for err == nil && len(raw) > maxEvaluatorStateBytes && len(e.state.ReviewedObservations) != 0 {
		cached, cacheErr := json.Marshal(e.state.ReviewedObservations)
		if cacheErr != nil {
			return nil, cacheErr
		}
		available := maxEvaluatorStateBytes - (len(raw) - len(cached))
		limit := 0
		if available > 0 {
			limit = int(int64(len(e.state.ReviewedObservations)) * int64(available) / int64(len(cached)))
		}
		if limit >= len(e.state.ReviewedObservations) {
			limit = len(e.state.ReviewedObservations) - 1
		}
		e.pruneReviewedToLocked(limit)
		raw, err = json.Marshal(e.state)
	}
	if err == nil && len(raw) > maxEvaluatorStateBytes {
		return nil, errors.New("evaluator state exceeds its restoration limit; archive retained audit state before retrying")
	}
	return raw, err
}
