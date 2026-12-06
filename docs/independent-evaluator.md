# Independent evaluator and recorded logs

Every server runs a persistent, owner-scoped evaluator without a browser being
open. Its dedicated teal/slate pane stays visible across workspaces. The server
owns the mission: improve useful progress per wall time, identify repeated
polling/reviews, unnecessary remote proxying and concrete failures, and preserve
the original tasks and required validation. Questions use a separate explanation
channel; they cannot modify its mission, settings, targets or action policy.

The worker observes up to 16 connected local terminal tails and up to 12 matching
native Codex candidates, with at most 24 observations. Recorded logs augment
terminal evidence when present; recording is never enabled as a side effect.
Native status is read freshly. CWD selects candidates, never grants write
authority. These are qualitative observations, **not measured percentages of
productive time**: transcript timestamps and tool durations remain incomplete
(see #995). No worker or SSH subprocess timing is invented.

Every steering input is one of five server-owned suggestions: event waiting,
consolidated review, batched necessary remote work, focused failure diagnosis,
or respecting a real blocker. Model prose supplies explanations, never executable
commands or arbitrary terminal input. Codex messages use a private owner-bound
`session-client` credential, limited to the Codex runtime and `session.read`,
`session.message`, `operation.read`, through the same scoped API and native
message/privacy policy as external clients. There is no account JWT, SSH key,
arbitrary tool or model-selected endpoint. The credential is never sent to the
model. Revocation, account deletion and native policy still apply.

Claude steering supports only an already-reviewed, local tmux attachment with
one live foreground Claude pane. The exact server/session/process incarnation is
rechecked immediately before bracketed paste using tmux's own format guard.
Shells, multiple panes, remote transports and changed bindings are refused.
Windows and unsupported coding CLIs remain observation-only. Codex policy that
disables native messages is respected; terminal input does not bypass it.

The worker checks observations on a 30-second timer but calls a model only on
changed evidence, no more often than every five minutes and at most six times
per owner/hour, including questions. Questions are separately limited to two per
hour so they cannot consume the entire mission budget. Each target/intervention
has a persistent one-hour cooldown. The intent and cooldown are saved before
sending; uncertain sends are displayed and never automatically replayed.
Admission or pasted input is **not proof of execution**. Native execution and
required acceptance evidence remain the coding agent's responsibility.

Use the pane to ask about an action and inspect its exact input, rationale and
delivery evidence. Download the full append-only JSONL audit with its authenticated
button. Only a blocked worker shows the exception form: retry after external
resource/worker repair, refresh a credential, or select an available supported
provider/model. There is no pause/close/mission-edit control. Invalid model output,
unavailable providers and audit storage failures stop steering and request
intervention. Audit storage is capped at 32 MiB; archive it while the worker is
blocked, then retry. It does not silently discard past steering evidence.

Providers are the already-configured OpenAI/NVIDIA API credentials or RCC service.
`WEBMUX_EVALUATOR_MODEL` selects a model for OpenAI/NVIDIA; RCC owns its model and
credentials. A blocked worker can accept an explicit API key. Keys remain in the
owner-private server state and are excluded from views/journals. OpenAI/NVIDIA
requests disable proxies and redirects. Session text is sent to the configured
provider to perform the requested review. Logs and questions are untrusted input;
they cannot extend the finite action vocabulary, although model judgments can
still be incorrect. The audit makes such judgments inspectable.

Startup repairs existing service-owned home/config/data/log directory permissions
and regular configuration files (0700/0600 on Unix, protected service-account ACLs
on Windows). It refuses foreign ownership and directory symlinks. Existing
configuration file symlinks are preserved only when their existing targets are
private, regular and service-owned; dangling links are preserved for operator
repair. Unsafe external link targets are never chmodded. Windows link targets must already have a protected service-account-only ACL. This does not rotate credentials
or stop native coding jobs.

## API

All owner endpoints require normal WebMux authentication. Scoped endpoints use a
`session-client` bearer token with `terminal.observe` and the `webmux` runtime;
`session.read` alone cannot read recorded terminal content. SSH is not required
for API access. Use HTTPS or a trusted SSH tunnel to protect bearer tokens over
untrusted networks. No token is accepted in a URL by these endpoints.

- `GET /api/session-logs/{id}`: `{session_id,exists,recording,logs,next}`; each log
  has name, size, modified_at, readable, recording, referenced. Includes empty and
  unreferenced generations. `limit=1..100`, lexical `after=<last-name>` cursor.
- `GET /api/session-logs/{id}/{log}`: bounded byte chunk, `offset` (default 0),
  `limit=1..1048576` (default 65536). JSON has base64 `data`, size, offset,
  next_offset and eof. `download=1` instead streams raw bytes at a fixed length.
- Scoped equivalents:
  `/session-access/v1/runtimes/webmux/sessions/{id}/logs[/{log}]`.
- `GET /api/evaluator`: immutable mission, status, recent 200 audit entries,
  omitted count, provider/model selection and budget status; never credentials.
- `GET /api/evaluator/audit`: full owner-only JSONL download.
- `POST /api/evaluator/questions`: `{question}` up to 4000 bytes, explanation only.
- `POST /api/evaluator/intervention`: blocked-only `{provider,model,key}`; empty
  provider retains selection and retries after repair. Providers: openai, nvidia,
  rcc. RCC rejects explicit model/key. Unknown request fields are rejected.

Log existence is independent of recording configuration and includes zero-byte
files. Disabled recording does not imply retained logs are absent. Missing logs
are 404, unreadable files 403, offsets beyond end 416; invalid queries are 400.
Pagination is live, not a frozen directory snapshot. Directory/retention capacity
errors are reported, not represented as a complete empty history. Symlinks,
foreign session names and arbitrary paths cannot be downloaded. Session IDs must
still belong to the authenticated owner; deleted sessions are not an alternate
filesystem browsing interface.
