# Durable task custody and steering authority

Implementation milestone of [#1009](https://github.com/jordanhubbard/webmux/issues/1009),
within the complete [coordinator goal](coordinator-mode-plan.md). This introduces
the ledger, native evidence reader and account-scoped adoption APIs. Wiring every
evaluator/native adapter through it, real cross-node admission, placement and
verified handoff acceptance remain required before this milestone is complete.

## Native identity and scope

Adoption observes an existing job through the live provider's authenticated
recovery channel. Every returned event is verified; launcher selectors, unknown
task boundaries, foreign accounts and changed broker generations are refused.
The read requests task evidence without changing recording or recovery policy.
It cannot launch a CLI, resume a task or paste input.

The retained record binds an authenticated account and verified execution-host
Git project to the original broker session, native runtime/conversation/task,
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

The reviewer now takes the same authenticated task intake path before steering.
A model-visible native conversation requires exactly one freshly observed broker
subject and native message permission; its broker reference stays server-private.
Missing task evidence, ambiguous bindings and native policy refusals leave the
conversation observation-only. Native inventory and history reads no longer
require a broker's optional recovery activity cache merely to select candidates.
Task probes share a three-second budget; native catalog reads share eight seconds
and inspect at most twelve candidates. These are bounded samples, not proof that
all catalog sessions or all running work were inspected.

Before an effect, the adapter registers the original task, acquires a fenced
lease, persists the exact input and target, rechecks the native task/incarnation,
and atomically claims one dispatch attempt. It then checks that fence before
using the existing independently authorized native message route. Retrying a
claimed attempt cannot send it again. A fresh native start acknowledgement binds
the retained receipt to that dispatch; HTTP admission or a terminal paste leaves
uncertainty. Neither changes execution custody or completes the coding task.
Definite pre-dispatch refusals and uncertain sends have distinct audit entries.

This integration is deliberately incomplete for existing fleet panes without
qualified task evidence. It does not enroll them, enable recording or relax native message policy. The
live permit dispatcher does not yet call the native readback adapter below. Claude's guarded
terminal transport alone is insufficient task/acknowledgement evidence. Those
adapters, real native/fleet acceptance, placement and handoff remain in #1009 and
#1004; controlled signed tests do not establish those acceptance cases.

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
