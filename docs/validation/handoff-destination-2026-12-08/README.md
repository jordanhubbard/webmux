# Native destination continuation and original-task custody

The #1049 backend now verifies an imported checkpoint, retains original native
session identity/history, installs only its selected canonical rollout, and
restores the exact original goal as PAUSED in a separately supervised destination.
No native auth home is copied, no existing history/goal is overwritten, and no
provider/model/approval override is sent. This is a private managed-runtime
operation; it is not exposed as an arbitrary goal editor in the HTTP/model API.

An independent native goal record is required because history import omits it.
The original objective, original budget, cumulative token/time usage, explicit
continuation generation and previous-checkpoint digest stay linked. The new
native goal starts with the remaining original allowance. Exhausted budgets
cannot authorize destination inference. Clock-skewed or same-second native goal
IDs do not reset this lineage. The ledger retains prior usage and original
budget, rather than presenting new native counters as the original total.

Preparation requires a verified owned native peer and empty loaded-thread set,
fresh owner/privacy policy and the caller's retained source-stop/admission/input
fence. After exclusive rollout installation, it requires a successful explicit
absence read from the native goal store before thread/resume. An error is never
interpreted as absence. The initial qualification queried before materializing
history and correctly failed: the official API needs a materialized thread even
for goal/get. The operation order now follows that requirement, without weakening
absence checks. See the pinned [official goal request processor](https://github.com/openai/codex/blob/2d42293d1d32079068f1e4ed8aa70fdbf146ec01/codex-rs/app-server/src/request_processors/thread_goal_processor.rs#L299).

Private typed transport requests allow this bounded history/CWD import and
absent-goal restoration only on kernel-qualified managed workers. Ordinary
message attachment retains its exact threadId/excludeTurns request; arbitrary
path, model/approval and objective maps remain rejected. Native review tracking
is installed before the resume, so an authorized startup question can retain its
original request rather than silently forcing a replay. Unknown preparation has
a read-only continuation readback path; it cannot recopy or activate work.

## Durable custody and start

Readiness binds the exact original task/fence/checkpoint/source-accounting,
selected receiver, new domain/native incarnation, paused goal scope, explicit
usage lineage and remaining budget. Source custody remains intact at readiness.
The next transaction transfers custody and issues one start permit together.
Replaying a lost authorization reply returns retained state, never another
permit. A missing/unknown native start retains destination custody and freezes
new execution; it cannot revert to the stopped source or choose another worker.
Trusted native activation/readback can then mark the original task continuing.
The original task ID, Spec, source stop proof and checkpoint linkage are retained.
These methods are not public JSON proof-acceptance handlers. The production
adapter still must implement authenticated peer evidence and its local journal.

## Qualification

The official Codex 0.174.0 fixture passes on Meateater using two isolated private
native homes/services on ONE physical AMD64 Linux host. The source completes a
synthetic provider response with nonzero native token usage and a distinguishable
assistant-history marker, then runs another turn at the checkpoint boundary.
The integrated source controller pauses/interrupts that turn, captures dirty
workspace/history/accounting and verifies source termination. Destination
preparation retains that history and original scope, reduces its budget by the
source usage and stays paused across observer restart. A provider-side check
refuses any destination inference before custody/start authorization.

After the actual start, the destination model request contains the source's
partial-history marker. The fixture discards the activation acknowledgement
before recording it, reopens the original ledger, replaces the destination
observer, refuses another start permit and uses native readback to reconcile the
single start without another model request. The independent source supervisor
still reports its durable verified termination receipt during destination work.
No production credentials, existing user task or external inference is used.
The fixture stops its own newly created units after qualification.

Accounting/capsule tests pass on Linux ARM64 (Sparky). Native/checkpoint race
suites, targeted custody/lease/restart/claim race tests, Linux vet and Windows
AMD64 coordination compilation pass. Fault tests cover scope/budget/counter
changes, clock skew, overflow/exhaustion, changed workspace/accounting, revoked
policy, foreign/missing lifecycle evidence and lost start authorization. Binary
and log hashes are in receipt.json. These are scoped change qualifications, not
new universal release gates.

## Remaining integration and acceptance

This proves local source-to-destination native continuation and custody/start
primitives. It is not complete multi-host migration or an accepted original-task
result, and is not deployed. Before production admission the server still needs
its destination reservation/journal, original-task alias and routing publication,
authenticated checkpoint transport and peer authority, accepted completion,
interactive input fencing and source-pane retirement/recovery, activity fan-in,
portable linked-worktree support, policy/UI/API, and real multi-host failure and
no-overlap qualification. The native-profile version-2 barrier must precede
managed launch after retiring the old server.

This initial ledger transition supports the first handoff of a managed Codex
job. Reusing a native home with an existing goal/history is refused; repeated
handoffs, old shared/managed daemons, unmanaged/remote/service-manager work and
non-Codex lifecycle adapters are not qualified by this fixture. Eligibility must
state and enforce these boundaries before enabling those cases. Production
migration is already approved; no renewed permission request is required.
