# Durable task custody and steering authority

Implementation milestone of [#1009](https://github.com/jordanhubbard/webmux/issues/1009),
within the complete [coordinator goal](coordinator-mode-plan.md). This introduces
the ledger, native evidence reader and account-scoped adoption APIs. Wiring every
evaluator/native adapter through it, real cross-node admission, placement and
verified handoff acceptance remain required before this milestone is complete.

## Native identity and scope

Codex adoption reads an existing job through the explicitly enrolled native
daemon. Broker-backed evidence uses the live provider's authenticated recovery
channel; every returned event is verified. Unknown task boundaries, foreign
accounts and changed provider generations are refused. These observations never
change recording policy, launch a CLI, resume a task or paste input.

The retained record binds an authenticated account and verified execution-host
Git project to the original session, native runtime/conversation/task,
worker incarnation and task boundary. Journal growth does not create a new task.
A stable native goal boundary survives its later turns. Source keys and native
journal paths are excluded from task inventory. The record preserves the existing
native user scope and validation; it does not substitute a newly invented goal.

An optional explicit work key allows an operator or assignment adapter to identify
shared work. Similar titles, task prose and CWD are not identity evidence. A
second key cannot create another registry owner for the same native task. Changed
scope, origin or native incarnation conflicts with the retained record.

## Explicit authority and fences

An administrator pins the authority node for a verified project/account. No pin
means observation only for these task operations. A remote-authority pin does not
permit local self-election during a partition. A pin cannot silently change;
authority migration requires a future verified old-authority stop boundary.

Each task has one expiring reviewer lease with a durable increasing fence and a
history epoch. Reviewer custody is independent from execution custody. A new
reviewer, expired lease, provider failure or process restart cannot reassign the
coding job or assert that it stopped. Native target identity must be rechecked
immediately before an effect, in addition to the ledger fence.

Each bounded steering intent is persisted before dispatch. The unique successful
begin operation permits one attempt; retries return uncertainty rather than a
second dispatch permit. Preparing an intent is not evidence that it was sent. An
unsent intent can be canceled atomically on reviewer failover. Once a send may
have occurred, acquiring another lease remains blocked until qualified native
readback resolves it. Restart and request retries never blindly resend it.

Native readback binds the exact dispatch, target, input digest, original task
boundary and native operation. An HTTP admission response cannot become a native
acknowledgement. A late acknowledgement is retained after reviewer lease expiry,
and clears only its matching steering uncertainty. It never marks the coding
job complete or changes its execution custodian. Native acknowledgement recording
is an internal adapter method, separate from the public intake API.

## APIs and persistence

All routes require Agent coordinator mode and existing server authentication.
Ordinary account tokens can read/adopt their own native tasks. A session capability
or a model question grants no administrative authority.

- `GET /api/coordinator/tasks?project=...&cursor=...&limit=50` returns account-scoped
  authority pins, original task custody, reviewer leases and unresolved dispatches.
  Limits are 1–100; `next_cursor` continues a page. Lease expiry is explicit and
  cannot be interpreted as coding-job completion.
- `POST /api/coordinator/task-authorities` takes `session_id` and
  `authority_server_id` (`local` or an explicitly verified coordination peer mapped
  to this account). Administrator access and a verified Git project are required.
- `POST /api/coordinator/tasks/adopt` takes `session_id`, `request_id` and an
  optional `work_key`. Fresh authenticated native evidence supplies identity;
  the request cannot supply its own native task, execution state or permissions.

State lives in the existing private transactional coordination database with a
separate versioned task namespace. Missing retained history, node-identity mismatch
and backward clock movement refuse actions. Requests and denials are idempotent;
a previously denied request cannot become admitted later after a lease expires.
Task, request and event limits bound disk growth and stop further steering rather
than discard idempotence history. Native terminal/job custody remains intact.

## Evidence and remaining integration

Race tests cover concurrent reviewers, frozen denials, source aliases, immutable
scope, expired fences, reviewer restart, ambiguous dispatch, exact native receipts,
account isolation and inventory pagination. Broker/HTTP tests exercise the real
authenticated channel code with controlled signed native responses and verify
one original process, no terminal input, no logging change and one retained record
across adoption retries. These fixtures are not real coding-agent or fleet
handoff acceptance. Those requirements remain open in #1009 and #1004.

### Reviewer dispatch integration

The Codex reviewer uses fresh enrolled native task evidence, independently of
optional broker recording. It does not insert native subjects into the broker
membership table or revoke broker sessions during native refresh. Native catalog
and history reads share eight seconds and inspect at most twelve candidates.
These are bounded samples, not proof that all running work was inspected.

The reviewer sees verified project authority, retained custody, fence, an active
reviewer lease and any pending dispatch alongside native task evidence. Missing
local authority, conflicting scope or unresolved input marks the target as
observation-only before the model proposes actions. This advisory context grants
no permit: final admission obtains fresh native proof and repeats all checks.

Before an effect, the adapter registers the original task, acquires a fenced
lease, persists the exact input and turn, rechecks native identity, then atomically
claims one dispatch attempt. The native adapter checks that fence immediately
before an exact-turn input. Only a correlated native response or exact transcript
readback establishes accepted input; neither completes or transfers the job.
Definite refusals and uncertain sends have distinct visible audit entries.

Claude and other transports without qualified native task/acknowledgement
interfaces remain observation-only. A guarded terminal paste alone cannot prove
acceptance. Minimal assignment integration, remote authority routing, placement,
verified handoff and full fleet acceptance remain in #1009 and #1004.

### Native Codex task and exact-turn adapter

The reviewer selects a bounded page from `thread/loaded/list`, then freshly
reads and privacy-checks each candidate. It does not rescan historical session
catalogs on every observation. Native read-only qualification on puck fell from
8.89 seconds with historical catalog discovery to 0.12 seconds with loaded-work
discovery, while including all three loaded conversations in that sample. This
is reviewer observation overhead, not proof of the cause of long coding tasks.

The optional Codex adapter now reads `thread/goal/get` and a single newest
`thread/turns/list` summary from the enrolled daemon, independently of terminal
recording or recovery checkpoints. It uses the same fresh account, grant,
reservation/privacy and native conversation checks as existing native reads.
A changed goal during a read is unavailable evidence. Unknown or unloaded state
never launches a worker to make the read succeed.

`GET /session-access/v1/runtimes/codex/sessions/{id}/task` requires coordinator
mode and an owner-bound session client with `session.read` and the Codex runtime
audience. Native implementations advertise `session.task` in that mode. The API
returns goal/turn identity and state, objective digest, native token/time counters
and available turn timestamps. Objective text, source paths and socket identity
are excluded. These native elapsed-time counters do not establish CPU/tool time
or a productive-work percentage. The reviewer receives this metadata with its
newest bounded native history; observation timestamps cannot create artificial
new-work fingerprints. Terminal mode refuses this agent task read.

The inspected Codex 0.174.0 protocol has no goal ID in its goal response. The
adapter keeps its exact thread/creation anchor and separately hashes the full
objective to detect scope changes. Usage counters and later turns do not change
that goal revision. A socket/thread incarnation survives a WebMux restart and
changes when the native endpoint is replaced; the endpoint path is never exposed.

`SteerTask` is a trusted internal adapter operation, not an arbitrary-RPC HTTP
endpoint. It requires an owner execution transport, a current running task and
unchanged task/turn/incarnation. It sends one `turn/steer` with Codex's atomic
`expectedTurnId` precondition. It neither queues later work nor starts a turn.
A correlated native turn acknowledgement means accepted input, not completed
execution. Native rejection and transport uncertainty remain separate. Native
transcript readback checks the exact turn, client message ID and full input digest
before resolving a lost acknowledgement; an empty page cannot authorize replay.
The caller must still enforce native message policy and hold a durable permit.

Read-only qualification succeeded against the enrolled daemons on puck, sparky
and madmax (seven goal records, no native writes). A disposable Codex 0.174.0 daemon
with an isolated home, independent reviewer connection and deterministic local
provider acknowledged exact-turn steering, independently returned its native transcript correlation, and refused
a stale task without sending input. This is actual native protocol qualification,
but it is not production fleet dispatch, lease integration, Claude qualification,
placement or handoff acceptance. Those remain open under #1009/#1004.

### Connected native dispatch and reconciliation

Codex steering now uses the enrolled daemon directly, rather than requiring a
broker recovery checkpoint. Administrator authority pins and owner intake accept
`session_id: "codex:<native-thread-id>"` as well as broker session IDs. The native
thread supplies the verified execution-host repository and task identity; request
bodies cannot supply those proofs. Native subjects remain separate from broker
membership. Ordinary broker heartbeats cannot withdraw them, and a native task
transition cannot register or revoke terminal participants.

The same task ledger retains native input intent, its exact turn, lease/fence and
one-attempt claim. The adapter rechecks task/turn/incarnation and both the native
policy and ledger permit at transport dispatch. A positive native ACK clears only
that steering uncertainty; a definite native rejection records failed input.
Neither changes the original job's execution custody or asserts its completion.
Repeated requests return retained acknowledgement without sending again. Explicit
intake work keys are reused rather than creating aliases for the same native job.

Coordinator maintenance reconciles pending receipts without another model action
or model spend, including after a native connection loss, a goal change or disabled message
policy. It reads at most four transcript pages per pass. Private pagination is
persisted with compare-and-swap protection, survives restart and is excluded from
public inventory. Missing or unreadable evidence never permits an input retry.
Recovered receipt identity/fence appears in the reviewer audit; audit storage
failure blocks further model/action work. Failure receipts retain dispatch detail.

Model requests keep the configuration revision that produced them. A hot refresh
cannot relabel an old response or let its error block the replacement connection.
Configuration writes serialize with dispatch, and the native write guard rechecks
the producing revision. Native goal scope (or a bounded explicit excerpt tied to
the full native revision) is available to the authorized reviewer and retained in
the owner-only task record; the scoped public task metadata endpoint still omits
objective text.

Controller tests cover the real scoped HTTP/native adapter code with a controlled
native transport, project inspection and durable ledger, including one-send retry,
lost ACK/readback, later goal changes, native/policy refusal and terminal isolation.
The separate primitive native-daemon test qualifies exact-turn ACK/readback; the
combined acceptance below exercises the controller and real daemon together.
Claude, minimal assignment integration, remote authority routing, placement,
verified handoff and production fleet acceptance remain required by #1009/#1004.

Native receipt reconciliation also continues when the reviewer has no available
model provider and after the original native thread unloads. It reads retained
transcript evidence only, without loading/resuming a thread or starting another
turn. The bounded maintenance queue rotates across retained tasks so an
unreachable session cannot permanently starve other pending receipts.

A combined opt-in controller qualification on Codex 0.174.0 also passed with a
disposable daemon, separate original-worker and reviewer connections, the actual
HTTP provider configuration and authority API, evaluator decision loop and task
ledger. It qualified exact-turn admission/ACK, retained retry without resend and
independent native transcript readback. A second case injected receipt loss after
real native acceptance, closed only the reviewer connection and replaced its
model endpoint with an unavailable provider: deterministic maintenance reopened
the native connection and made the recovered receipt visible without another
model call or input. These are isolated native acceptance cases, not production
fleet dispatch, cross-host placement or handoff acceptance.

To repeat the combined qualification, explicitly set
`WEBMUX_ISOLATED_NATIVE_PROBE=owner-fixture`, `WEBMUX_CODEX_BINARY` to an absolute
Codex executable and `WEBMUX_NATIVE_FIXTURE_ROOT` to an owned private directory
whose ancestors satisfy native socket policy, then run
`go test ./internal/httpapi -run '^TestCoordinatorNativeIsolatedExecutable$' -v`.
The fixture uses a new OS home and Git workspace and tears down only its own
processes. It selects fresh metadata after creation, as production enrollment
does: Codex 0.174.0's creation response and persisted metadata can differ by one
second at a clock boundary. Native identity checks continue to reject stale
creation snapshots; the fixture does not relax them.

A restarted native Codex daemon changes its private endpoint incarnation while
its retained conversation and goal may stay the same. Fresh enrolled native
observations can refresh that endpoint binding on the existing task record.
The full original scope and revision, owner, repository, native conversation,
task and execution host must still match. The task ID, explicit key, history and
execution state remain intact; the old steering lease is cleared and its fence
advances. The refresh is recorded once in the task event journal.

A conflicting scope, transferred custodian or unresolved dispatch prevents this
refresh. Endpoint disappearance or a restart never proves task completion,
releases execution capacity or permits replaying an earlier instruction. Blocked
and paused goals retain their native lifecycle; refreshing a binding does not
activate them. Ordinary lookup remains strict and cannot refresh an endpoint;
only the authenticated native adapter path supplies the required current proof.
