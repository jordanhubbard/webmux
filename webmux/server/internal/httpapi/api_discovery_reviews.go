package httpapi

import (
	"reflect"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// Document the fixed review surface, including its distinct grant and uncertain
// submission contract. Discovery contains schemas, never captured questions.
func nativeReviewOperations() []apiOperation {
	question := schemaOf(reflect.TypeOf(codexNativeReview{}), 4)
	question["properties"].(map[string]any)["params"] = schema{"type": "object", "description": "Supported native question parameters; unknown methods expose only the thread identity."}
	runtime := schemaOf(reflect.TypeOf(commonRuntime{}), 4)
	contract := schema{"type": "string", "enum": []string{protocol.Contract}}
	page := obj(map[string]any{
		"contract": contract, "runtime": runtime, "threadId": typ("string"),
		"reviews":     schema{"type": "array", "items": question, "maxItems": 8},
		"next_cursor": schema{"type": []string{"string", "null"}}, "observed_at_ms": typ("integer"),
	}, "contract", "runtime", "threadId", "reviews", "next_cursor", "observed_at_ms")
	submission := obj(map[string]any{
		"contract": contract, "runtime": runtime, "review": question, "transport_uncertain": typ("boolean"),
	}, "contract", "transport_uncertain")
	body := obj(map[string]any{
		"binding": schema{"type": "string", "minLength": 64, "maxLength": 64},
		"result":  schema{"type": "object", "description": "An explicitly offered, supported native result; exact schema depends on the observed question method."},
	}, "binding", "result")
	body["additionalProperties"] = false
	var result []apiOperation
	for _, peer := range []bool{false, true} {
		prefix, id := "/session-access/v1/", "Native"
		params := []apiParam{}
		if peer {
			prefix += "peers/{peer}/"
			id = "PeerNative"
			params = append(params, apiParam{Name: "peer", In: "path", Description: "Configured one-hop peer ID; no caller-supplied URL.", Schema: typ("string")})
		}
		prefix += "runtimes/{runtime}/sessions/{id}/reviews"
		params = append(params, apiParam{Name: "runtime", In: "path", Description: "Explicitly enrolled typed native runtime.", Schema: schema{"type": "string", "enum": []string{"codex"}}}, idParam())
		errors := []apiResponse{
			unauthorized(),
			{Status: 400, Description: "Invalid query or response.", Mime: jsonMime, Schema: errorSchema},
			{Status: 403, Description: "Receiving-account scope, audience or authority is unavailable.", Mime: jsonMime, Schema: errorSchema},
			{Status: 409, Description: "Question, response, cursor or binding changed; do not reconstruct a response.", Mime: jsonMime, Schema: errorSchema},
			{Status: 429, Description: "Receiver rate limit; Retry-After can be present.", Mime: jsonMime, Schema: errorSchema},
			{Status: 501, Description: "Typed native reviews are unsupported or disabled.", Mime: jsonMime, Schema: errorSchema},
			{Status: 503, Description: "Native runtime, private producer or capacity unavailable.", Mime: jsonMime, Schema: errorSchema},
		}
		if peer {
			errors = append(errors, apiResponse{Status: 502, Description: "Pinned receiving peer unavailable or response invalid.", Mime: jsonMime, Schema: errorSchema})
		}
		readParams := append(append([]apiParam{}, params...), apiParam{Name: "cursor", In: "query", Description: "Unmodified next_cursor from the same review inventory.", Schema: typ("string")})
		result = append(result, apiOperation{Method: "GET", Path: prefix, ID: "list" + id + "Reviews", Summary: "Read captured native owner questions", Bearer: true,
			Description: "Use an explicitly enrolled receiving-account server-grant bearer with session.read and the codex runtime audience. Returns bounded questions captured by this exact owner connection for the tracked thread, not a global inventory of another native client's questions. Unknown schemas require the native client. Reading never starts work.",
			Params:      readParams, Responses: append([]apiResponse{{Status: 200, Description: "Connection-bound native question page.", Mime: jsonMime, Schema: page}}, errors...),
		})
		responseParams := append(append([]apiParam{}, params...), apiParam{Name: "review", In: "path", Description: "Exact opaque review ID observed with this binding.", Schema: typ("string")})
		responses := append([]apiResponse{{Status: 202, Description: "Submission observation; transport_uncertain or absent question content does not prove native approval or execution. A consumed result is never sent again.", Mime: jsonMime, Schema: submission}}, errors...)
		responses = append(responses, apiResponse{Status: 413, Description: "Response exceeds the128 KiB body limit.", Mime: jsonMime, Schema: errorSchema})
		result = append(result, apiOperation{Method: "POST", Path: prefix + "/{review}/response", ID: "respond" + id + "Review", Summary: "Submit one explicit native owner result", Bearer: true,
			Description: "Requires a receiving-account server-grant bearer with session.respond and the codex runtime audience. session.message does not grant reply authority. Use only the exact observed binding and offered supported result. Same-result observations never resend; changed results and stale bindings conflict. A socket submission or native resolved event does not establish execution success.",
			Params:      responseParams, Body: body, Responses: responses,
		})
	}
	return result
}
