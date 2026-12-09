# Independent evaluator and recorded logs

In **Agent coordinator** mode, each server runs a persistent, owner-scoped evaluator
without a browser being open. Its dedicated teal/slate pane remains available across
workspaces; the menu bar can hide or show it without stopping the worker. Terminal mode has no evaluator worker, model calls or reviewer pane. The server
owns the mission: improve useful progress per wall time, identify repeated
polling/reviews, unnecessary remote proxying and concrete failures, and preserve
the original tasks and required validation. Questions use a separate explanation
channel; they cannot modify its mission, settings, targets or action policy.

The worker observes up to 16 connected local terminal tails and up to 12 matching
native Codex candidates within a 20-session observation budget, plus local
hardware and authorized peer project summaries, with at most 24 observations.
See [coordinator hardware observations](coordinator-hardware.md) for freshness,
unknown values and platform coverage. Recorded logs augment
terminal evidence when present; recording is never enabled as a side effect.
Native status is read freshly. CWD selects candidates, never grants write
authority. These are qualitative observations, **not measured percentages of
productive time**: transcript timestamps and tool durations remain incomplete
(see #995). No worker or SSH subprocess timing is invented.

Every steering input combines one of five server-owned suggestions—event waiting,
consolidated review, batched necessary remote work, focused failure diagnosis,
or respecting a real blocker—with the reviewer's concrete finding. The worker
receives the observed loop, job or failure that motivated the suggestion, labelled
as an assessment to verify within its existing task. The finding grants no new
scope, approval or execution authority. Model output cannot select a command,
terminal, endpoint or permission. Complete advice is bounded to 4,000 UTF-8 bytes,
with space reserved for native prefixes; whitespace is flattened for the guarded
terminal transport and other control characters are refused before an intent is
committed. The intent and receipt audits contain the actual complete message. Codex messages use a private owner-bound
`session-client` credential, limited to the Codex runtime and `session.read`,
`session.message`, `operation.read`, through the same scoped API and native
message/privacy policy as external clients. There is no account JWT, SSH key,
arbitrary tool or model-selected endpoint. The credential is never sent to the
model. Revocation, account deletion and native policy still apply.

Enrolled Linux Claude 2.1.278 and 2.1.337 conversations also support
[conversation-scoped native advice](claude-native-coordination.md), with independent
native transcript receipts and no exact-turn or execution-transfer authority.
The guarded terminal fallback supports only an already-reviewed, local tmux
attachment with one live foreground Claude pane. The exact server/session/process incarnation is
rechecked immediately before bracketed paste using tmux's own format guard.
Shells, multiple panes, remote transports and changed bindings are refused.
Windows and unsupported coding CLIs remain observation-only. Codex policy that
disables native messages is respected; terminal input does not bypass it.

The service wakes on a 30-second timer. Session observation uses a separate,
bounded five-minute interval and continues when the model-call limit is reached.
An initial observation runs at startup. The worker calls a model only on changed
evidence, normally no more often than every five minutes, with a configurable
rolling-hour limit per owner (default six calls), including questions. An explicit
new work offer/proposal can wake a review sooner without bypassing that limit. Questions are separately limited to two per
hour so they cannot consume the entire mission budget. Each target/intervention
has a persistent one-hour cooldown. The intent and cooldown are saved before
sending; uncertain sends are displayed and never automatically replayed.
The pane shows the last observation time separately from model-review eligibility,
including whether a cooldown or hourly call limit is delaying the next review.
Eligibility is not a promise of a call: unchanged evidence still spends no tokens.
Admission or pasted input is **not proof of execution**. Native execution and
required acceptance evidence remain the coding agent's responsibility.

Use the pane to ask about an action and inspect its exact input, rationale and
delivery evidence. Download the full append-only JSONL audit with its authenticated
button. A blocked worker provides a clear Settings action and a retry after external
resource/worker repair. There is no pause/close/mission-edit control. Invalid model
output, unavailable providers and audit storage failures stop steering and request
intervention. Audit storage is capped at 32 MiB; archive it while the worker is
blocked, then retry. It does not silently discard past steering evidence.

## Steering skills (AGENTS.md)

Open the gear icon → **Steering skills (AGENTS.md)** to edit the server's Markdown
instructions. Starter skills cover resuming paused goals without another
confirmation, evidence-based steering, waiting on exact jobs, efficient remote
execution, consolidated reviews and truthful completion. **Use starter skills**
loads the template into the editor; **Save steering skills** applies it.

The saved document is `WEBMUX_HOME/config/AGENTS.md`, stored as private plain
Markdown. When it is absent, the embedded starter document is used. Every reviewer
loads the document at initialization, including after a restart. UI/API edits
refresh running reviewers; direct file edits are detected on their next cycle.
An in-flight review using an older document cannot dispatch after an edit.
Provider settings, call history, cooldowns, operating mode and task custody are
preserved. Skills remain editable but inactive in Terminal mode.

Administrators can remotely read and update the same document:

- `GET /api/evaluator/guidance` returns `content`, `revision`, `path` and
  `default_content`.
- `PUT /api/evaluator/guidance` accepts `{"content":"# My skills\n...","revision":"CURRENT_REVISION"}`.
  This creates or replaces the Markdown file. Omit `revision` for an unconditional
  replacement; send the revision from GET to detect conflicting UI/API edits.
  A stale revision returns 409 and preserves the current document. The UI keeps
  the unsaved draft so it can be reconciled with the remote edit.

The document is limited to 32,768 UTF-8 bytes. Guidance shapes the steering
workflow within the fixed mission and existing permissions; it cannot grant new
tools, credentials or native capabilities. The explanation-only question channel
reads the same skills but cannot edit them or change its mission. A skill that
requires an unsupported native operation remains unavailable until that adapter
supports it.

## Resuming paused goals

Administrators can enable **Automatically resume paused Codex goals** under
**Evaluator model connection** and save it with the model settings. The same
`resume_paused_goals` boolean is readable and writable through
`GET`/`PUT /api/evaluator/config` and stored in `config/evaluator.yaml`. It defaults
to false; an API update omitting the field preserves the saved policy. Changing
it invalidates an in-flight review. The Markdown skills describe the workflow;
they do not grant this authorization. Terminal mode never performs the operation.

The reviewer has a separate `resume_goal` action for an enrolled native Codex
connection. It requires an existing, idle, paused goal and the original owner,
goal, scope, native incarnation, budget and paused-turn binding. Blocked,
usage-limited, budget-limited, completed, unloaded, private and still-running
goals are ineligible. Other adapters retain their existing advice channels.
Resumption sends a native status-only update with `origin: automatic`; it sends
no replacement objective, token budget, terminal command or permission override.
A new paused episode has its own cooldown binding, so it does not inherit an
hour-long advice cooldown from an earlier episode.

The coordinator retains the exact resume intent before claiming one dispatch.
Receipt maintenance can recover after controller restart without another model
call or resend. A successful native RPC and unchanged-goal readback are recorded
as acknowledged. If the RPC reply was lost, observing the original active goal is
recorded explicitly as a postcondition observation, without claiming that WebMux
caused another actor's concurrent resume. Unresolved outcomes do not authorize a
retry. Execution custody and required validation stay with the original job.

The qualified Codex 0.174.0 API has no compare-and-set argument for goal updates.
WebMux checks fresh eligibility before dispatch and verifies the result, but
cannot atomically exclude a simultaneous native goal edit. Native provenance
alone does not protect blocked or completed states; those checks belong to the
adapter. This is not a general goal editing or goal creation API.

## Server model connection

Open the gear icon → **WebMux operating mode** to select Terminal or Agent coordinator.
Fresh installations default to Terminal. Mode selection is saved independently in
`WEBMUX_HOME/config/operation.yaml` (`version: 1`, `mode: terminal` or `coordinator`).
Terminal mode retains provider configuration but does not use it. Switching to
Terminal cancels in-flight inference and stops coordinator maintenance; existing
terminal processes and coding jobs retain their custody. The legacy session
coordination policy switch selects this same mode.

Authenticated users can read `GET /api/operation-mode`; administrators can change it
with `PUT /api/operation-mode`, a `mode` and optional current `revision`. Stale
revisions return 409. Missing/invalid mode configuration never enables steering.
Coordinator-only APIs return 409 while ordinary terminal federation and recorded
log APIs remain available with their existing authorization.

Open the gear icon → **Evaluator model connection** at any time. Select a provider,
API base URL, model, API key and **Model calls per hour (per account)**; use **Save model connection**, then **Test saved
connection**. The model connection is server-wide and independent of Codex, Claude,
OpenCode, Pi or another terminal CLI's login. Running coding sessions do not restart.
OpenRouter, OpenAI, NVIDIA and other OpenAI-compatible APIs use `/chat/completions`;
Anthropic uses `/messages` with its Messages protocol. Model identifiers are explicit.

The server loads `WEBMUX_HOME/config/evaluator.yaml` at startup and rechecks it on
each worker cycle. API/Settings updates refresh existing workers immediately when
idle; an in-flight review cannot steer using a superseded configuration. File-managed
changes are detected from their contents without requiring a revision field. Example:

```yaml
version: 1
provider: openrouter
base_url: https://openrouter.ai/api/v1
model: openai/gpt-6.1-sol
api_key: YOUR_PROVIDER_API_KEY
model_calls_per_hour: 6
```

`model_calls_per_hour` accepts integers from 1 to 120, defaults to 6 when omitted
from an older file, and applies independently to each account's reviewer. The
administrator-only `GET /api/evaluator/config` returns it; `PUT` can update it
alongside the connection fields. Older API clients that omit the field preserve
the stored limit. API values outside the range are refused. File edits and limit
changes participate in the configuration revision, so an old model reply cannot
steer after the policy changes.

Spent call timestamps survive saves, provider repair and restarts. Raising the
limit adds only the newly configured headroom; lowering it waits for enough
previous calls to age out of the rolling hour. Observation and deterministic
receipt maintenance continue while capped. Questions still have their separate
two-per-hour cap; explicit connection tests make a separate provider request and
do not use reviewer quota. The reviewer header reports the actual configured
limit and next eligibility time. Changing the limit never changes the mission,
steering cooldowns or task authorization.

The configuration file is private (0600 beneath a 0700 home on Unix, protected
service-account ACLs on Windows). The API returns only `key_configured`, never the
key itself. Blank key fields preserve the stored key. Replacement and explicit removal
are supported. Changing provider or API URL requires a replacement key or explicit
removal, preventing an existing credential from silently being forwarded to a new
destination. The Settings form's revision prevents overwriting another administrator's
concurrent change. The provider URL accepts HTTPS, or HTTP for explicit loopback
services. Transport disables proxies and redirects, verifies TLS, bounds responses
and deadlines, and never reports raw upstream error bodies. API configuration and
connection tests require authenticated administrator access; installations with
login disabled can provision the configuration file directly.

Missing configuration, rejected authentication, quota exhaustion, rate limiting,
unavailable models, invalid requests, transport/TLS problems and invalid responses
have distinct status codes and instructions. Unconfigured workers do not attempt
inference or consume their call budget. Updating the connection never resets call
budgets, steering cooldowns or the immutable mission. Credentials no longer live in
per-owner evaluator state; legacy owner selections are superseded by server settings.

Session evidence is sent to the configured provider for review. The provider key is
not part of model messages. Logs/questions remain untrusted and cannot extend the
finite action vocabulary, although model judgments can still be incorrect. Exact
steering inputs and rationale remain inspectable in the audit.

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
- `POST /api/evaluator/intervention`: blocked-only `{}` retries after external repair.
  Model configuration uses the administrator endpoints below; owner questions and
  interventions cannot change it. Unknown fields are rejected.
- `GET /api/evaluator/config`: administrator-only server connection metadata,
  including `provider`, `base_url`, `model`, `revision`, `configured`, `key_configured`.
- `PUT /api/evaluator/config`: administrator-only JSON `{provider,base_url,model}`,
  optional `api_key`, `clear_api_key`, `revision`. Omitted key preserves the stored
  key for the same provider/URL. `clear_api_key:true` removes it. Stale revision: 409.
- `POST /api/evaluator/config/test`: administrator-only `{}` tests the saved
  connection with a fixed short prompt and no session data or steering. Returns
  `{ok,code,message,revision}`; successful tests also identify provider and model.
  Failure codes include `not_configured`, `authentication_failed`, `quota_exhausted`,
  `rate_limited`, `model_unavailable`, `invalid_request`, `connection_failed`,
  `invalid_response`, `provider_unavailable`.

Log existence is independent of recording configuration and includes zero-byte
files. Disabled recording does not imply retained logs are absent. Missing logs
are 404, unreadable files 403, offsets beyond end 416; invalid queries are 400.
Pagination is live, not a frozen directory snapshot. Directory/retention capacity
errors are reported, not represented as a complete empty history. Symlinks,
foreign session names and arbitrary paths cannot be downloaded. Session IDs must
still belong to the authenticated owner; deleted sessions are not an alternate
filesystem browsing interface.
