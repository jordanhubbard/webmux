package httpapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/jordanhubbard/webmux/server/internal/buildinfo"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

// The operation catalog is the single source for GET /api/openapi.json,
// GET /api/help and GET /llms.txt. It deliberately documents only a vetted
// subset of the routes; api_discovery_test.go forces every registered route to be
// either listed here or in an explicit undocumented allowlist, so a new route
// cannot ship without a decision. Discovery output is static: it never
// includes configuration, hosts, users, keys or paths, only the build version.

type schema = map[string]any

type apiParam struct {
	Name, In, Description string
	Schema                schema
}

type apiResponse struct {
	Status      int
	Description string
	Mime        string // empty: no body
	Schema      schema
}

type apiOperation struct {
	Method, Path, ID, Summary, Description string
	Bearer                                 bool
	Params                                 []apiParam
	// Body, when set, is the JSON request body schema.
	Body      schema
	Responses []apiResponse
	// EventEnvelope, when set, describes the JSON in each SSE `data:` line.
	EventEnvelope schema
}

func (o apiOperation) Route() string { return o.Method + " " + o.Path }

// authSteps is the shared authentication guidance.
var authSteps = []string{
	"GET /api/auth/status returns {mode, bootstrap_required}. mode \"none\" is a trusted deployment where bearer tokens are not required.",
	"Otherwise POST /api/auth/login with JSON {username, password} returns {token}.",
	"Send the token on every authenticated request as the header `Authorization: Bearer <token>`.",
	"Sessions and events are scoped to the authenticated account.",
}

const jsonMime = "application/json"

func obj(props map[string]any, required ...string) schema {
	s := schema{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}
func typ(t string) schema { return schema{"type": t} }

var errorSchema = obj(map[string]any{"error": typ("string")}, "error")

// schemaOf derives a JSON Schema from a Go type's json tags so response
// schemas for session objects follow the real struct. Required properties are
// the non-pointer fields without omitempty. Depth-limited; unknown shapes
// become {} (anything).
func schemaOf(t reflect.Type, depth int) schema {
	nullable := false
	if t.Kind() == reflect.Pointer {
		t, nullable = t.Elem(), true
	}
	wrap := func(name string) schema {
		if nullable {
			return schema{"type": []string{name, "null"}}
		}
		return typ(name)
	}
	switch t.Kind() {
	case reflect.String:
		return wrap("string")
	case reflect.Bool:
		return wrap("boolean")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return wrap("integer")
	case reflect.Float32, reflect.Float64:
		return wrap("number")
	case reflect.Slice, reflect.Array:
		if depth <= 0 {
			return schema{}
		}
		return schema{"type": []string{"array", "null"}, "items": schemaOf(t.Elem(), depth-1)}
	case reflect.Struct:
		if depth <= 0 {
			return schema{"type": "object"}
		}
		props, required := map[string]any{}, []string{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			props[name] = schemaOf(f.Type, depth-1)
			if !strings.Contains(opts, "omitempty") && f.Type.Kind() != reflect.Pointer {
				required = append(required, name)
			}
		}
		sort.Strings(required)
		s := schema{"type": "object", "properties": props}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	return schema{}
}

var eventTypes = []string{
	"session.created", "session.connected", "session.exited", "session.disconnected", "session.deleted",
	"program.status_changed", "viewer.joined", "viewer.left", "coordination.message", "coordination.receipt", "stream.resync",
}

var resyncReasons = []string{"epoch_changed", "after_too_old", "after_ahead", "slow_consumer", "closed"}

func sessionSchema() schema {
	s := schemaOf(reflect.TypeOf(session.Session{}), 4)
	props := s["properties"].(map[string]any)
	if ps, ok := props["program_status"].(schema); ok {
		ps["description"] = "Terminal-reported and untrusted (source is \"reported\"); title and message are attacker-controlled text."
	}
	s["description"] = "A terminal session. Unrecognized fields may appear; clients must ignore them."
	return s
}

func eventEnvelope() schema {
	return obj(map[string]any{
		"seq":        schema{"type": "integer", "description": "Strictly increasing, gap-free per owner within an epoch; filtered streams see gaps by design. After a resync it is the owner's current head, or 0 when the server ends the stream."},
		"epoch":      schema{"type": "string", "description": "Random per server process start; a new epoch invalidates all earlier seq values."},
		"type":       schema{"type": "string", "enum": eventTypes},
		"time":       typ("string"),
		"session_id": typ("string"),
		"data":       schema{"type": "object", "description": "Type-specific. session.created: state. session.exited: exit_code. session.disconnected: reason. program.status_changed: cleared or state, kind, progress, app, stale, records, updated_at (no title/message; refetch the session). viewer.joined/left: viewer_id, viewer_count. stream.resync: reason, one of " + strings.Join(resyncReasons, ", ") + "."},
	}, "seq", "epoch", "type", "time", "data")
}

func idParam() apiParam {
	return apiParam{Name: "id", In: "path", Description: "Session id.", Schema: typ("string")}
}

func unauthorized() apiResponse {
	return apiResponse{Status: 401, Description: "Missing or invalid bearer token.", Mime: jsonMime, Schema: errorSchema}
}

var catalogOperations = append([]apiOperation{
	{Method: "GET", Path: "/api/statistics", ID: "getStatistics", Summary: "Read bounded host resource history for the local server and configured cluster peers", Bearer: true, Description: "Administrator only. Core service in either major mode; no LLM required. Returns nodes [{id,name,history?,error?}] and observed_at. History includes interval_seconds, capacity and samples [{at,cpu_percent,memory_used_bytes,memory_total_bytes,network,io}]. Device arrays contain name and nullable read_bytes_per_second/write_bytes_per_second (receive/transmit for network). Null means unavailable, reset or first interval. Optional query range=day|week|month (default day); other ranges return 400. Persistent embedded Prometheus TSDB retains 45 days across restart. History includes range/start/end, storage state and a separate latest live sample. Display means use 3-minute/30-minute/2-hour buckets with at most 512 points and up to 16 interfaces/devices per sample. Peer requests require verified HTTPS identity and this account's fleet observation mapping, with bounded concurrency, timeout and response size. Errors do not disclose receiver details. No recursive cluster reads.", Responses: []apiResponse{{Status: 200, Description: "Per-node bounded history or an explicit per-node access/availability error.", Mime: jsonMime, Schema: typ("object")}, unauthorized(), {Status: 403, Description: "Administrator access required.", Mime: jsonMime, Schema: errorSchema}, {Status: 503, Description: "Server directory unavailable.", Mime: jsonMime, Schema: errorSchema}}},
	{Method: "GET", Path: "/api/federation/statistics", ID: "exportStatistics", Summary: "Read only this server's persistent resource history with a fleet observation grant", Bearer: true, Description: "Requires an active coordination grant over end-to-end HTTPS and its existing node/account binding. Native bridge/session-client credentials are refused. Optional query range=day|week|month (default day); other ranges return 400. Returns range/start/end, interval_seconds, capacity, samples, latest and storage state with nullable measurements; does not enumerate or fetch other cluster nodes. Independent of coordinator mode and provider credentials.", Responses: []apiResponse{{Status: 200, Description: "Local bounded resource history only.", Mime: jsonMime, Schema: typ("object")}, unauthorized(), {Status: 403, Description: "HTTPS fleet observation grant required.", Mime: jsonMime, Schema: errorSchema}}},

	{Method: "POST", Path: "/api/coordinator/managed-threads/{id}/attach", ID: "attachManagedThread", Summary: "Open or recover one official CLI pane for an owned managed thread", Bearer: true, Description: "Administrator, Coordinator mode and current version-3 managed Linux ownership required. POST {}. Derives the official executable, local configuration paths and supervisor input socket from retained verified ownership. Reuses the same pane and never starts a worker, goal or inference. Unpublished/fenced/lost workers cannot attach. Saved argv never authorizes generic restore. Existing session reconnect uses the same fresh checks.", Params: []apiParam{{Name: "id", In: "path", Description: "Owned native thread ID, without a runtime prefix.", Schema: typ("string")}}, Body: obj(map[string]any{}), Responses: []apiResponse{{Status: 200, Description: "Owned browser terminal pane.", Mime: jsonMime, Schema: sessionSchema()}, unauthorized()}},
	{Method: "GET", Path: "/api/coordinator/migration-policy", ID: "getMigrationPolicy", Summary: "Read owner migration permissions and local worker setup (administrator)", Bearer: true, Description: "Available in Terminal mode without enabling execution. Returns source, receive and automatic permissions, approved peers, validation policies, local worker configuration and revision. Provider credentials are never returned.", Responses: []apiResponse{{Status: 200, Description: "Saved owner policy and platform support.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "PUT", Path: "/api/coordinator/migration-policy", ID: "putMigrationPolicy", Summary: "Save owner migration permissions and local worker setup (administrator)", Bearer: true, Description: "Owner-bound configuration with revision comparison. Fields: allow_source, allow_receive, automatic, peers, validation_policies, optional worker and revision. Validation policies execute fixed checksum-pinned argv as the service account. Changing configuration alone neither adopts a job nor starts migration. Terminal mode keeps settings inactive. Stale revision returns 409.", Body: typ("object"), Responses: []apiResponse{{Status: 200, Description: "Saved owner policy and revision.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/coordinator/migrations", ID: "listMigrations", Summary: "Read retained owner migration plans", Bearer: true, Description: "Reads durable original-task proposals and current handoff state without launching work or probing peers. Does not accept query parameters.", Responses: []apiResponse{{Status: 200, Description: "Object containing migrations array.", Mime: jsonMime, Schema: obj(map[string]any{"migrations": schema{"type": "array", "items": schemaOf(reflect.TypeOf(migrationView{}), 3)}}, "migrations")}, unauthorized()}},
	{Method: "POST", Path: "/api/coordinator/migrations", ID: "proposeMigration", Summary: "Propose migration of an eligible owned native task", Bearer: true, Description: "Requires Coordinator mode, source migration policy and approved pinned peer authority. The server derives the original task, validation policy and immutable execution identity. Identical request retries return the retained proposal; changed retries fail. A proposal does not pause or stop work.", Body: obj(map[string]any{"request_id": typ("string"), "session_id": typ("string"), "peer_id": typ("string")}, "request_id", "session_id", "peer_id"), Responses: []apiResponse{{Status: 202, Description: "Retained new proposal.", Mime: jsonMime, Schema: typ("object")}, {Status: 200, Description: "Previously retained proposal.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "POST", Path: "/api/coordinator/migrations/{id}/advance", ID: "advanceMigration", Summary: "Advance the retained original-task migration", Bearer: true, Description: "Coordinator mode and current source/peer permissions required. POST {} advances the once-only checkpoint, positive stop, receiver continuation and result acceptance workflow. Uncertain effects are reconciled from receipts rather than replayed. Refused or incomplete migration must be inspected before recovery.", Params: []apiParam{{Name: "id", In: "path", Description: "Retained migration ID.", Schema: typ("string")}}, Body: obj(map[string]any{}), Responses: []apiResponse{{Status: 200, Description: "Current retained migration state.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/session-access/v1/runtimes/{runtime}/activity", ID: "subscribeScopedNativeActivity", Summary: "Observe authorized loaded native sessions and goal state", Bearer: true, Description: "Requires session.read, codex audience and current peer enrollment where applicable. Returns at most 32 fresh visible loaded sessions, native status, waiting flags and goal status/creation time without objective text. Historical catalog membership is independent. Optional cursor continues a bounded 18-second subscription. Native hints trigger reads and 2-second resync covers missing hints. Events are bounded content-free invalidations, not durable transition history; consumers act only on the fresh snapshot. Reset requires replacing local state. Complete empty membership is distinct from partial coverage and unavailable errors. No native writes or mutation replay.", Params: []apiParam{{Name: "cursor", In: "query", Description: "Opaque cursor from the previous activity response; omit for a fresh snapshot.", Schema: typ("string")}}, Responses: []apiResponse{{Status: 200, Description: "Fresh snapshot, coverage, observation time, cursor and optional invalidations.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/session-access/v1/peers/{peer}/runtimes/{runtime}/activity", ID: "subscribePeerNativeActivity", Summary: "Observe authorized loaded native sessions and goal state", Bearer: true, Description: "Requires session.read, codex audience and current peer enrollment where applicable. Returns at most 32 fresh visible loaded sessions, native status, waiting flags and goal status/creation time without objective text. Historical catalog membership is independent. Optional cursor continues a bounded 18-second subscription. Native hints trigger reads and 2-second resync covers missing hints. Events are bounded content-free invalidations, not durable transition history; consumers act only on the fresh snapshot. Reset requires replacing local state. Complete empty membership is distinct from partial coverage and unavailable errors. No native writes or mutation replay.", Params: []apiParam{{Name: "cursor", In: "query", Description: "Opaque cursor from the previous activity response; omit for a fresh snapshot.", Schema: typ("string")}}, Responses: []apiResponse{{Status: 200, Description: "Fresh snapshot, coverage, observation time, cursor and optional invalidations.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/session-access/v1/runtimes/{runtime}/sessions/{id}/task", ID: "readScopedNativeTask", Summary: "Read native goal, current turn and usage metadata in coordinator mode", Bearer: true, Description: "Requires session.read and the codex runtime audience. Reads the explicitly enrolled native daemon independently of terminal recording. Returns native goal/turn identity, status, bounded timing/usage metadata and objective digest; no objective text, journal paths, or commands. It never resumes or starts a turn. Unavailable evidence is an error, never an empty task.", Responses: []apiResponse{{Status: 200, Description: "Qualified native task snapshot.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/session-logs/{id}", ID: "listSessionLogs", Summary: "Inspect retained optional terminal logs", Bearer: true, Params: []apiParam{idParam()}, Description: "Owner-scoped. exists includes empty retained regular files, including generations no longer referenced by recovery. recording describes the active recorder. Logs include size, modified_at, readable, recording and referenced. after is a lexical filename cursor; limit is 1..100 (default 100). An unreadable directory is an error, never an empty inventory.", Responses: []apiResponse{{Status: 200, Description: "Log inventory with exists, recording, logs and optional next cursor.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/session-logs/{id}/{log}", ID: "readSessionLog", Summary: "Read or download a retained terminal log", Bearer: true, Params: []apiParam{idParam(), {Name: "log", In: "path", Description: "A filename returned by the log inventory.", Schema: typ("string")}}, Description: "Owner-scoped; path traversal, foreign logs and symlinks are refused. Default returns base64 raw bytes with offset,next_offset,size,eof; limit 1..1048576 (default 65536). download=1 streams the full file up to its size at open, including empty files; may not be combined with offset/limit. HEAD is supported. Log bytes can contain secrets and terminal controls.", Responses: []apiResponse{{Status: 200, Description: "Bounded raw-byte page, or application/octet-stream attachment for download=1.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/session-access/v1/runtimes/{runtime}/sessions/{id}/logs", ID: "listScopedSessionLogs", Summary: "Inspect retained logs using a scoped session credential", Bearer: true, Description: "Same inventory as /api/session-logs/{id}. Requires terminal.observe, the webmux runtime audience and the owning account. Does not accept account JWTs.", Responses: []apiResponse{{Status: 200, Description: "Log inventory.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/session-access/v1/runtimes/{runtime}/sessions/{id}/logs/{log}", ID: "readScopedSessionLog", Summary: "Read retained logs using a scoped session credential", Bearer: true, Description: "Same byte pages/download as /api/session-logs/{id}/{log}. Requires terminal.observe and webmux runtime audience. Session identity and owner are checked before disk access.", Responses: []apiResponse{{Status: 200, Description: "Raw-byte page or attachment.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "POST", Path: "/api/coordinator/managed-sessions", ID: "createManagedCodexSession", Summary: "Create a new supervised private Codex session (administrator)", Bearer: true, Description: "Coordinator mode and version-3 managed Linux enrollment required. Uses the saved local official executable/configuration and a fresh private checkout of the selected local repository's captured commit. It does not adopt an existing job or copy dirty progress, credentials from another host, or conversation history. The request ID is durable and never replays launch or native creation. The exact user goal is created paused, the owned thread is registered, and one initial resume starts the requested new work. No model/approval override or migration is performed.", Body: schemaOf(reflect.TypeOf(managedSourceRequest{}), 2), Responses: []apiResponse{{Status: 202, Description: "Retained creation outcome; attach arguments appear only after live ownership and input fencing checks.", Mime: jsonMime, Schema: schemaOf(reflect.TypeOf(managedSourceView{}), 2)}, unauthorized()}},
	{Method: "GET", Path: "/api/coordinator/managed-sessions/{request}", ID: "getManagedCodexCreation", Summary: "Read retained supervised-session creation without relaunch", Bearer: true, Description: "Administrator only, owner-bound. Status never initializes a journal, launches a helper, copies configuration or sends native work. Terminal mode retains the receipt without attach arguments. An uncertain operation remains consumed.", Params: []apiParam{{Name: "request", In: "path", Description: "Original request ID", Schema: typ("string")}}, Responses: []apiResponse{{Status: 200, Description: "Retained receipt and current live attachment availability.", Mime: jsonMime, Schema: schemaOf(reflect.TypeOf(managedSourceView{}), 2)}, unauthorized()}},

	{Method: "GET", Path: "/api/coordinator/claude/config", ID: "getClaudeCoordinatorConfig", Summary: "Read administrator-managed native Claude enrollment", Bearer: true, Description: "Retained in Terminal mode without enabling native access. No peer keys are returned.", Responses: []apiResponse{{Status: 200, Description: "Profile, platform support and scope.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "PUT", Path: "/api/coordinator/claude/config", ID: "putClaudeCoordinatorConfig", Summary: "Configure explicitly enrolled local Claude conversations", Bearer: true, Description: "Administrator only, mapped to an explicitly selected existing account and the service OS UID. Protected authority and explicit native session IDs are required. Enables conversation advice only in coordinator mode, never exact-turn execution or handoff.", Body: schemaOf(reflect.TypeOf(claudeRuntimeProfile{}), 0), Responses: []apiResponse{{Status: 200, Description: "Saved native enrollment.", Mime: jsonMime, Schema: schemaOf(reflect.TypeOf(claudeRuntimeProfile{}), 0)}, unauthorized()}},
	{Method: "GET", Path: "/api/coordinator/pi/sessions", ID: "getPiCoordinatorSessions", Summary: "Read owned live native Pi conversations", Bearer: true, Description: "Coordinator mode only. Requires fresh signed provider and native observer evidence. Partial inventory never proves work stopped. Conversation advice grants no execution, goal, stop or handoff authority.", Responses: []apiResponse{{Status: 200, Description: "Bounded native identities, phases and explicit partial state; no private socket, journal or credential paths.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/coordinator/opencode/sessions", ID: "getOpenCodeCoordinatorSessions", Summary: "Read owned live native OpenCode conversations", Bearer: true, Description: "Coordinator mode only. Requires fresh signed provider and private native server evidence. Partial inventory never proves work stopped. Conversation advice grants no execution, goal, stop or handoff authority.", Responses: []apiResponse{{Status: 200, Description: "Bounded native identities, phases and explicit partial state; no private socket, journal or credential paths.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/coordinator/claude/sessions", ID: "getClaudeCoordinatorSessions", Summary: "Read owned enrolled native Claude status", Bearer: true, Description: "Coordinator mode only. Partial inventory never proves missing work stopped. Advice scope is distinct from task control.", Responses: []apiResponse{{Status: 200, Description: "Bounded native snapshots and explicit partial state.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/coordinator/claude/sessions/{id}/logs", ID: "getClaudeCoordinatorLogs", Summary: "Read available bounded native Claude history and log existence", Bearer: true, Params: []apiParam{{Name: "id", In: "path", Schema: typ("string")}}, Description: "Owner-enrolled conversation only, coordinator mode. Returns available/truncated and at most 32 projected native history items. Missing logs remain distinct from unreadable or revoked authority. HEAD returns X-WebMux-Log-Available and X-WebMux-Log-Truncated without content.", Responses: []apiResponse{{Status: 200, Description: "Native history availability and bounded items.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},

	{Method: "GET", Path: "/api/coordinator/assignments", ID: "getCoordinatorWork", Summary: "Read this account's retained independent work assignments", Bearer: true, Description: "Coordinator mode and account authentication required; scoped terminal/native credentials cannot use this route. Reads retained data only, without native, Git, peer or model probes. Follow next_cursor, and restart from zero if history_epoch changes. A read never grants execution.", Params: []apiParam{{Name: "project", In: "query", Description: "Optional verified project ID.", Schema: typ("string")}, {Name: "cursor", In: "query", Description: "next_cursor from a prior page.", Schema: typ("string")}, {Name: "limit", In: "query", Description: "Page size; default 50.", Schema: schema{"type": "integer", "minimum": 1, "maximum": 100}}}, Responses: []apiResponse{{Status: 200, Description: "Owner-scoped retained work page.", Mime: jsonMime, Schema: workInventorySchema()}, unauthorized(), {Status: 409, Description: "Coordinator mode disabled.", Mime: jsonMime, Schema: errorSchema}}},
	{Method: "POST", Path: "/api/coordinator/assignments", ID: "proposeCoordinatorWork", Summary: "Propose explicit independent work with a freshly verified native parent", Bearer: true, Body: workProposalSchema(), Description: "Coordinator mode and account authentication required. session_id is an enrolled local codex:<native-id>. The server derives the retained parent and clean committed-input digest; the body cannot select a parent identity, source digest or worker. The work key is scoped to the retained parent; exact retries return the proposal, conflicting scope/source retries fail. Requires an explicit local project authority. Proposing never dispatches or admits execution.", Responses: []apiResponse{{Status: 200, Description: "Retained proposal; no worker dispatched.", Mime: jsonMime, Schema: workAssignmentSchema()}, unauthorized(), {Status: 400, Description: "Invalid work scope, resource needs, or unknown body fields.", Mime: jsonMime, Schema: errorSchema}, {Status: 409, Description: "Coordinator mode disabled, missing authority, unavailable native/source evidence or conflicting retry.", Mime: jsonMime, Schema: errorSchema}}},
	{Method: "GET", Path: "/api/coordinator/tasks", ID: "getCoordinatorTasks", Summary: "Read this account's durable native task custody and steering leases", Bearer: true, Params: []apiParam{{Name: "project", In: "query", Description: "Optional verified project ID.", Schema: typ("string")}, {Name: "cursor", In: "query", Description: "next_cursor returned by a prior page.", Schema: typ("string")}, {Name: "limit", In: "query", Description: "1..100, default 50.", Schema: typ("integer")}}, Responses: []apiResponse{{Status: 200, Description: "Bounded account/project-scoped task inventory.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "POST", Path: "/api/coordinator/task-authorities", ID: "pinCoordinatorTaskAuthority", Summary: "Pin one explicit authority for a verified project", Bearer: true, Body: obj(map[string]any{"session_id": typ("string"), "authority_server_id": typ("string")}, "session_id", "authority_server_id"), Description: "Administrator only. session_id accepts a broker ID, codex:<native-thread-id> or claude:<native-session-id>. Fresh owned execution evidence establishes the verified execution-host Git project. Authority cannot silently change or follow discovery.", Responses: []apiResponse{{Status: 200, Description: "Retained authority pin.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "POST", Path: "/api/coordinator/tasks/adopt", ID: "adoptCoordinatorTask", Summary: "Register an already existing authenticated native task without restarting it", Bearer: true, Body: obj(map[string]any{"session_id": typ("string"), "request_id": typ("string"), "work_key": typ("string")}, "session_id", "request_id"), Description: "session_id accepts a broker ID, codex:<native-thread-id> or claude:<native-session-id>. Fresh execution-host evidence supplies identity. Claude registration is explicitly conversation_advice and grants no exact-turn or execution control. Recording, native job custody, task scope and required validation are preserved. Similar text or CWD cannot establish a common task identity.", Responses: []apiResponse{{Status: 200, Description: "Registered task and native observation.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/coordinator/hardware", ID: "getHostMetrics", Summary: "Read timestamped local hardware observations in coordinator mode", Bearer: true, Description: "Bounded cached CPU, RAM, swap, disk and GPU evidence. Null measurements mean unknown; expiry forbids using stale capacity for placement. No process lists, paths or provider credentials.", Responses: []apiResponse{{Status: 200, Description: "Hardware sample and freshness.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/operation-mode", ID: "getOperatingMode", Summary: "Read the Terminal or Agent coordinator operating mode", Bearer: true, Description: "Returns persisted mode/revision, baseline terminal availability and whether a model connection is required. Reading Terminal mode does not open the coordination ledger or initialize an evaluator.", Responses: []apiResponse{{Status: 200, Description: "Operating mode.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "PUT", Path: "/api/operation-mode", ID: "putOperatingMode", Summary: "Change major operating mode (administrator)", Bearer: true, Description: "JSON {mode:terminal|coordinator,revision?:string}. New installations default to Terminal. Off cancels model requests, joins agent maintenance, fences coordination admission and withdraws interfaces without stopping coding jobs. Provider settings remain stored and inactive. Legacy coordination policy is the same mode switch. Stale revision returns 409.", Responses: []apiResponse{{Status: 200, Description: "Applied operating mode.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/evaluator/guidance", ID: "getEvaluatorGuidance", Summary: "Read server steering skills (administrator)", Bearer: true, Description: "Returns Markdown content, content revision, config/AGENTS.md relative path and default_content starter skills. Available in both major modes; reading does not start a reviewer. The reviewer reads saved skills at initialization and refreshes after edits.", Responses: []apiResponse{{Status: 200, Description: "Current steering guidance and starter template.", Mime: jsonMime, Schema: schemaOf(reflect.TypeOf(evaluatorGuidanceView{}), 0)}, unauthorized(), {Status: 403, Description: "Administrator required.", Mime: jsonMime, Schema: errorSchema}, {Status: 503, Description: "Guidance file unavailable or invalid.", Mime: jsonMime, Schema: errorSchema}}},
	{Method: "PUT", Path: "/api/evaluator/guidance", ID: "putEvaluatorGuidance", Summary: "Create or replace server steering skills (administrator)", Bearer: true, Description: "JSON content and optional current revision. Atomically saves plain Markdown to private config/AGENTS.md; content must be valid UTF-8 within 32768 bytes, without unsupported control characters. A stale revision returns 409. Refreshes reviewers and invalidates decisions made under superseded guidance without changing provider credentials, usage history, cooldowns, mode or custody. Guidance extends workflows; fixed mission and native permissions remain authoritative.", Body: obj(map[string]any{"content": typ("string"), "revision": typ("string")}, "content"), Responses: []apiResponse{{Status: 200, Description: "Saved steering skills.", Mime: jsonMime, Schema: schemaOf(reflect.TypeOf(evaluatorGuidanceView{}), 0)}, unauthorized(), {Status: 400, Description: "Invalid guidance document or request.", Mime: jsonMime, Schema: errorSchema}, {Status: 403, Description: "Administrator required.", Mime: jsonMime, Schema: errorSchema}, {Status: 409, Description: "Guidance changed; reload before saving.", Mime: jsonMime, Schema: errorSchema}, {Status: 503, Description: "Configuration storage unavailable.", Mime: jsonMime, Schema: errorSchema}}},
	{Method: "GET", Path: "/api/evaluator/config", ID: "getEvaluatorConfig", Summary: "Read server evaluator model connection (administrator)", Bearer: true, Description: "Returns provider, API base URL, model, configuration revision, per-account model_calls_per_hour limit, resume_paused_goals authorization (default false), and key_configured boolean. Never returns the key. Server settings load at startup and apply to existing workers.", Responses: []apiResponse{{Status: 200, Description: "Redacted model connection.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "PUT", Path: "/api/evaluator/config", ID: "putEvaluatorConfig", Summary: "Save server evaluator model connection (administrator)", Bearer: true, Description: "JSON provider,base_url,model, optional api_key,clear_api_key,revision,resume_paused_goals (boolean; default false; omission preserves authorization),model_calls_per_hour (integer 1–120; default 6). Omitted model_calls_per_hour preserves the saved limit; changes retain spent rolling-hour calls and cooldowns. Omitted api_key preserves a key only for the same provider and URL; changing destination requires a replacement or explicit removal. Revision conflicts return 409. OpenRouter/OpenAI/NVIDIA/OpenAI-compatible and Anthropic Messages supported. Credentials are private and write-only.", Responses: []apiResponse{{Status: 200, Description: "Saved redacted model connection.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "POST", Path: "/api/evaluator/config/test", ID: "testEvaluatorConfig", Summary: "Test saved evaluator model connection (administrator)", Bearer: true, Description: "POST {}. Performs one bounded connection test without session data or steering. Returns ok,code,message,revision. Distinguishes not_configured, authentication_failed, quota_exhausted, rate_limited, model_unavailable, invalid_request, connection_failed and invalid_response. Never returns credential or raw upstream errors.", Responses: []apiResponse{{Status: 200, Description: "Connection test result.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/evaluator/audit", ID: "getEvaluatorAudit", Summary: "Download this owner's full evaluator audit journal", Bearer: true, Description: "Append-only JSONL including exact steering inputs and delivery receipts. Owner authentication required. Stream length is frozen at download time.", Responses: []apiResponse{{Status: 200, Description: "Audit JSONL.", Mime: "application/x-ndjson", Schema: typ("string")}, unauthorized()}},
	{Method: "GET", Path: "/api/evaluator", ID: "getEvaluator", Summary: "Read the independent evaluator mission, status and audit", Bearer: true, Description: "Owner-scoped persistent audit. Questions do not change the mission. Admission receipts are not evidence of execution. Earlier entries beyond the recent window remain in the owner-private server journal.", Responses: []apiResponse{{Status: 200, Description: "Evaluator view.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "POST", Path: "/api/evaluator/questions", ID: "askEvaluator", Summary: "Ask the evaluator to explain its review", Bearer: true, Description: "JSON {question:string}, max 4000 bytes. Isolated explanation-only inference; cannot change mission or dispatch actions. At most two question calls/hour, sharing the configured per-account rolling-hour model budget (default six). Returns 409 when busy/blocked/unavailable.", Responses: []apiResponse{{Status: 200, Description: "Updated evaluator view.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "POST", Path: "/api/evaluator/intervention", ID: "repairEvaluator", Summary: "Repair a blocked evaluator's provider or resources", Bearer: true, Description: "Only while blocked. POST {} retries after external worker/resource repair. Model connection changes use the administrator-only /api/evaluator/config endpoint at any time. Cannot change mission, targets or steering policy.", Responses: []apiResponse{{Status: 200, Description: "Updated evaluator view without credentials.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/sessions", ID: "listSessions", Summary: "List the caller's terminal sessions", Bearer: true,
		Description: "Returns the authenticated account's non-agent sessions. program_status is terminal-reported and untrusted.",
		Responses:   []apiResponse{{Status: 200, Description: "Sessions.", Mime: jsonMime, Schema: schema{"type": "array", "items": sessionSchema()}}, unauthorized()}},
	{Method: "GET", Path: "/api/sessions/{id}", ID: "getSession", Summary: "Get one terminal session", Bearer: true,
		Params: []apiParam{idParam()},
		Responses: []apiResponse{{Status: 200, Description: "The session.", Mime: jsonMime, Schema: sessionSchema()}, unauthorized(),
			{Status: 404, Description: "No such session for this account.", Mime: jsonMime, Schema: errorSchema}}},
	{Method: "GET", Path: "/api/events", ID: "streamEvents", Summary: "Stream session lifecycle events (Server-Sent Events)", Bearer: true,
		Description: "text/event-stream. Each event has `id: <epoch>:<seq>`, `event: <type>` and a `data:` line holding the JSON envelope (see x-event-envelope). " +
			"Without `after` the stream is live-only. Delivery is at-most-once and best-effort; each owner retains the last 1024 events for resume. " +
			"Types: " + strings.Join(eventTypes, ", ") + ". A `stream.resync` event (data.reason: " + strings.Join(resyncReasons, ", ") + ") means continuity is lost: refetch GET /api/sessions, then reconnect. " +
			"For slow_consumer and closed the server ends the stream. Keepalive comments (`: keepalive`) arrive every 20 s. At most 8 streams per owner (HTTP 429 beyond that). Terminal output is never included.",
		Params: []apiParam{
			{Name: "after", In: "query", Description: "Resume after this seq.", Schema: typ("integer")},
			{Name: "epoch", In: "query", Description: "Epoch that `after` belongs to.", Schema: typ("string")},
			{Name: "types", In: "query", Description: "Comma list of exact types, or prefixes ending in '.' (e.g. session.).", Schema: typ("string")},
			{Name: "session", In: "query", Description: "Only events for this session id.", Schema: typ("string")},
			{Name: "Last-Event-ID", In: "header", Description: "`<epoch>:<seq>`; used when `after` is absent.", Schema: typ("string")},
		},
		Responses: []apiResponse{
			{Status: 200, Description: "Event stream.", Mime: "text/event-stream", Schema: typ("string")},
			{Status: 400, Description: "Invalid after or Last-Event-ID.", Mime: jsonMime, Schema: errorSchema},
			unauthorized(),
			{Status: 429, Description: "Too many event streams.", Mime: jsonMime, Schema: errorSchema}},
		EventEnvelope: eventEnvelope()},
	{Method: "GET", Path: "/api/session-coordination", ID: "getSessionCoordination", Summary: "List the caller's coordination members, claims and messages", Bearer: true,
		Description: "Owner view of the durable coordination ledger. Each member has a `ref` ({node_id, owner, session_id, incarnation}); pass one as `target` to POST /api/session-coordination/messages.",
		Responses:   []apiResponse{{Status: 200, Description: "Coordination view.", Mime: jsonMime, Schema: typ("object")}, unauthorized()}},
	{Method: "GET", Path: "/api/session-coordination/projects/{id}", ID: "getMACProject", Summary: "Read the configured MAC project for an owned session", Bearer: true,
		Params:      []apiParam{idParam(), {Name: "offset", In: "query", Description: "Task page offset from 0 through 200. Pages can reflect newer observations.", Schema: typ("integer")}},
		Description: "Uses the current session owner and the verified repository binding. The response includes scoped tasks, dependencies, participant observations, and coverage. A read grants no execution or lease authority.",
		Responses: []apiResponse{{Status: 200, Description: "Scoped MAC project observation.", Mime: jsonMime, Schema: typ("object")}, unauthorized(),
			{Status: 400, Description: "Invalid page offset or query.", Mime: jsonMime, Schema: errorSchema},
			{Status: 404, Description: "Session or configured project observation unavailable.", Mime: jsonMime, Schema: errorSchema},
			{Status: 503, Description: "Project observation unavailable.", Mime: jsonMime, Schema: errorSchema}}},
	{Method: "POST", Path: "/api/session-coordination/messages", ID: "sendSessionMessage", Summary: "Leave a durable message for one of the caller's sessions", Bearer: true,
		Description: "Admits a message from the authenticated account (sender session_id \"owner-api\") into the target session's inbox. Nothing is typed into the terminal: the session reads it with `webmux coordinate view` or the MCP tool, then advances receipt state. " +
			"`request_id` (8-128 chars) makes retries idempotent; reusing it with different content is refused with 400. The target must be a present, project-verified session of this server owned by the caller, otherwise status is `recipient-unavailable` or `project-unavailable` (HTTP 200). " +
			"Text is at most 8192 bytes. Publishes a content-free `coordination.message` event on GET /api/events.",
		Body: obj(map[string]any{
			"request_id": schema{"type": "string", "minLength": 8, "maxLength": 128},
			"kind":       schema{"type": "string", "enum": []string{"message", "handoff"}, "default": "message"},
			"text":       schema{"type": "string", "maxLength": 8192},
			"target":     obj(map[string]any{"node_id": typ("string"), "owner": typ("string"), "session_id": typ("string"), "incarnation": typ("string")}, "node_id", "owner", "session_id", "incarnation"),
		}, "request_id", "text", "target"),
		Responses: []apiResponse{{Status: 200, Description: "Result.", Mime: jsonMime, Schema: obj(map[string]any{"status": schema{"type": "string", "enum": []string{"admitted", "recipient-unavailable", "project-unavailable"}}, "record_id": typ("string"), "state": typ("string")}, "status")},
			{Status: 400, Description: "Invalid request or reused request_id.", Mime: jsonMime, Schema: errorSchema}, unauthorized(),
			{Status: 503, Description: "Coordination disabled or unavailable.", Mime: jsonMime, Schema: errorSchema}}},
	{Method: "GET", Path: "/api/health", ID: "getHealth", Summary: "Liveness probe",
		Responses: []apiResponse{{Status: 200, Description: "Server is up.", Mime: jsonMime, Schema: obj(map[string]any{"status": schema{"type": "string", "enum": []string{"ok"}}, "name": typ("string")}, "status", "name")}}},
	{Method: "GET", Path: "/api/server-info", ID: "getServerInfo", Summary: "Compiled contracts, build identity and access limits", Bearer: true,
		Responses: []apiResponse{{Status: 200, Description: "Server info.", Mime: jsonMime, Schema: obj(map[string]any{
			"contract":  schema{"type": "string", "enum": []string{"webmux-server-info/v1"}},
			"build":     schemaOf(reflect.TypeOf(buildinfo.Info{}), 2),
			"contracts": typ("object"), "access": typ("object"), "limits": typ("object"),
		}, "contract", "build", "contracts", "access", "limits")}, unauthorized()}},
	{Method: "GET", Path: "/api/auth/status", ID: "getAuthStatus", Summary: "Authentication mode and whether first-user bootstrap is needed",
		Responses: []apiResponse{{Status: 200, Description: "Status.", Mime: jsonMime, Schema: obj(map[string]any{"mode": typ("string"), "bootstrap_required": typ("boolean")}, "mode", "bootstrap_required")}}},
	{Method: "GET", Path: "/api/openapi.json", ID: "getOpenAPI", Summary: "This API's OpenAPI 3.1 description (documented subset only)",
		Responses: []apiResponse{{Status: 200, Description: "OpenAPI 3.1 document.", Mime: jsonMime, Schema: obj(map[string]any{"openapi": typ("string"), "info": typ("object"), "paths": typ("object")}, "openapi", "info", "paths")}}},
	{Method: "GET", Path: "/api/help", ID: "getHelp", Summary: "Concise machine-readable index: version, authentication, documented operations",
		Responses: []apiResponse{{Status: 200, Description: "Help index.", Mime: jsonMime, Schema: obj(map[string]any{
			"contract": typ("string"), "version": schema{"type": []string{"string", "null"}}, "capabilities": typ("object"),
			"authentication": schema{"type": "array", "items": typ("string")}, "links": typ("object"), "operations": typ("array"), "coverage": typ("string"),
		}, "contract", "capabilities", "authentication", "links", "operations")}}},
	{Method: "GET", Path: "/llms.txt", ID: "getLLMsTxt", Summary: "Short markdown guide for coding agents",
		Responses: []apiResponse{{Status: 200, Description: "Markdown.", Mime: "text/markdown", Schema: typ("string")}}},
}, nativeReviewOperations()...)

const coverageNote = "Only the operations listed here are documented; other routes exist and are intentionally undocumented for now. Unsupported operations return explicit 404/405 JSON errors."

func apiVersion() string {
	if v := buildinfo.Current().Version; v != nil {
		return *v
	}
	return "unversioned"
}

func openAPIDocument() map[string]any {
	paths := map[string]any{}
	for _, op := range catalogOperations {
		item, _ := paths[op.Path].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[op.Path] = item
		}
		params := []any{}
		for _, p := range op.Params {
			params = append(params, map[string]any{"name": p.Name, "in": p.In, "description": p.Description, "required": p.In == "path", "schema": p.Schema})
		}
		responses := map[string]any{}
		for _, r := range op.Responses {
			entry := map[string]any{"description": r.Description}
			if r.Mime != "" {
				entry["content"] = map[string]any{r.Mime: map[string]any{"schema": r.Schema}}
			}
			responses[strconv.Itoa(r.Status)] = entry
		}
		out := map[string]any{"operationId": op.ID, "summary": op.Summary, "parameters": params, "responses": responses}
		if op.Description != "" {
			out["description"] = op.Description
		}
		if op.Bearer {
			out["security"] = []any{map[string]any{"bearerAuth": []any{}}}
		} else {
			out["security"] = []any{}
		}
		if op.Body != nil {
			out["requestBody"] = map[string]any{"required": true, "content": map[string]any{jsonMime: map[string]any{"schema": op.Body}}}
		}
		if op.EventEnvelope != nil {
			out["x-event-envelope"] = op.EventEnvelope
		}
		item[strings.ToLower(op.Method)] = out
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": "WebMux API", "version": apiVersion(),
			"description": coverageNote + " " + strings.Join(authSteps, " ")},
		"paths": paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{"bearerAuth": map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "JWT"}},
		},
	}
}

func helpDocument() map[string]any {
	ops := []any{}
	for _, op := range catalogOperations {
		auth := "none"
		if op.Bearer {
			auth = "bearer"
		}
		ops = append(ops, map[string]any{"method": op.Method, "path": op.Path, "id": op.ID, "summary": op.Summary, "auth": auth})
	}
	var version any
	if v := buildinfo.Current().Version; v != nil {
		version = *v
	}
	return map[string]any{
		"contract":       "webmux-api-help/v1",
		"version":        version,
		"capabilities":   map[string]any{"events": true, "program_status": true, "openapi": "3.1", "llms_txt": true},
		"authentication": authSteps,
		"links":          map[string]string{"openapi": "/api/openapi.json", "llms": "/llms.txt", "events": "/api/events"},
		"operations":     ops,
		"coverage":       coverageNote,
	}
}

func llmsText() string {
	var b strings.Builder
	b.WriteString("# WebMux\n\n> Terminal session server with a REST and Server-Sent Events API. Version: " + apiVersion() + ".\n\n## Authenticate\n\n")
	for _, s := range authSteps {
		b.WriteString("- " + s + "\n")
	}
	b.WriteString("\n## Operations\n\n")
	for _, op := range catalogOperations {
		auth := ""
		if op.Bearer {
			auth = " (bearer)"
		}
		b.WriteString("- `" + op.Route() + "`" + auth + ": " + op.Summary + "\n")
	}
	b.WriteString("\n## More\n\n- Full schemas: /api/openapi.json (OpenAPI 3.1)\n- Index and capabilities: /api/help\n- " + coverageNote + "\n")
	return b.String()
}

// Documents are static per build, so render each once.
var discoveryBodies = sync.OnceValue(func() map[string][]byte {
	enc := func(v any) []byte {
		b, _ := json.MarshalIndent(v, "", "  ")
		return append(b, '\n')
	}
	return map[string][]byte{"openapi": enc(openAPIDocument()), "help": enc(helpDocument()), "llms": []byte(llmsText())}
})

func serveDiscovery(key, mime string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(discoveryBodies()[key])
	}
}

// registerDiscovery serves the catalog-derived documents. They are
// unauthenticated because they are static and carry no configuration.
func (s *Server) registerDiscovery(mux *router) {
	mux.HandleFunc("GET /api/openapi.json", serveDiscovery("openapi", "application/json; charset=utf-8"))
	mux.HandleFunc("GET /api/help", serveDiscovery("help", "application/json; charset=utf-8"))
	mux.HandleFunc("GET /llms.txt", serveDiscovery("llms", "text/markdown; charset=utf-8"))
}
