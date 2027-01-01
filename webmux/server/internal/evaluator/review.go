package evaluator

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// decodeReview accepts the existing bounded provider response contract. It does
// not spend budget, record a review, or authorize an intervention.
func decodeReview(reply string) (Decision, error) {
	var decision Decision
	decoder := json.NewDecoder(strings.NewReader(reply))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&decision) != nil || decoder.Decode(new(any)) != io.EOF || len(decision.Actions) > 2 || len(decision.Summary) > 8000 {
		return Decision{}, errors.New("Provider returned an invalid review. Select a compatible model/provider or retry after repair.")
	}
	return decision, nil
}

type steeringPlan struct {
	observation Observation
	instruction string
	auditInput  string
	cooldownKey string
}

// prepareSteering uses only the trusted observation window and model action.
// Cooldown admission, durable intent, configuration fencing and dispatch remain
// the engine's responsibility, in that order.
func prepareSteering(action Action, observations map[string]Observation) (steeringPlan, error) {
	observation, bound := observations[action.Target]
	instruction, known := Interventions[action.Intervention]
	eligible := observation.CanSteer
	if action.Intervention == "resume_goal" {
		eligible = observation.CanResumeGoal
	}
	validChannel := true
	switch observation.Kind {
	case "work-placement":
		validChannel = action.Intervention == "place_work"
	case "migration-placement":
		validChannel = action.Intervention == "migrate_work"
	default:
		validChannel = action.Intervention != "place_work" && action.Intervention != "migrate_work"
	}
	if !bound || !eligible || !known || !validChannel ||
		(action.Intervention == "propose_work" && !observation.CanProposeWork) ||
		strings.TrimSpace(action.Reason) == "" || len(action.Reason) > 4000 {
		return steeringPlan{}, errors.New("Unbound target, unsupported channel or intervention, or missing/bounded evidence rationale.")
	}

	auditInput := observation.ActionInput
	if observation.Kind == "work-placement" || observation.Kind == "migration-placement" {
		if auditInput == "" {
			return steeringPlan{}, errors.New("Exact server-authored placement input is unavailable.")
		}
	} else {
		var valid bool
		instruction, valid = contextualSteeringAdvice(instruction, action.Reason)
		if !valid {
			return steeringPlan{}, errors.New("Specific finding contains control input or exceeds the native advice limit.")
		}
		auditInput = instruction
	}
	key := observation.ID + ":" + action.Intervention
	if action.Intervention == "resume_goal" {
		key += ":" + observation.ResumeGoalBinding
	}
	return steeringPlan{observation: observation, instruction: instruction, auditInput: auditInput, cooldownKey: key}, nil
}
