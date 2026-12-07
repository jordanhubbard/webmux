package httpapi

import (
	"reflect"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func workProposalSchema() schema {
	out := schemaOf(reflect.TypeOf(coordinatorWorkProposal{}), 4)
	out["additionalProperties"] = false
	needs := out["properties"].(map[string]any)["needs"].(schema)
	needs["required"] = []string{"os", "arch", "cpu_millis", "memory_bytes"}
	needs["additionalProperties"] = false
	return out
}

func workAssignmentSchema() schema {
	out := schemaOf(reflect.TypeOf(plane.WorkAssignment{}), 5)
	props := out["properties"].(map[string]any)
	for _, name := range []string{"created_at", "updated_at"} {
		props[name] = schema{"type": "string", "format": "date-time"}
	}
	props["peer_execution"].(schema)["properties"].(map[string]any)["selected_offer_expires_at"] = schema{"type": "string", "format": "date-time"}
	props["closed_peer_selections"].(schema)["items"].(schema)["properties"].(map[string]any)["closed_at"] = schema{"type": "string", "format": "date-time"}
	return out
}

func workInventorySchema() schema {
	out := schemaOf(reflect.TypeOf(plane.WorkInventory{}), 4)
	props := out["properties"].(map[string]any)
	props["authority_time"] = schema{"type": "string", "format": "date-time"}
	props["assignments"] = schema{"type": "array", "items": workAssignmentSchema()}
	return out
}
