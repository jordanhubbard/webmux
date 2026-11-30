# Provider task checkpoints for recovery (#895)

This candidate adds task observation and an automatic-recovery safety gate. It
is not complete task-aware restart recovery or release acceptance. The complete
requirements remain in [#895](https://github.com/jordanhubbard/webmux/issues/895),
[#898](https://github.com/jordanhubbard/webmux/issues/898) and #816.

## Evidence and production callers

The existing authenticated execution-host recovery RPC negotiates task evidence
with `task_evidence`. The controller's background policy request opts in; legacy
readers retain their existing event schema and signatures. Negotiation conveys
observations, not execution, presentation or task-ownership authority. Missing
task evidence is explicitly unknown to a new controller and cannot borrow CLI
liveness or an unclean-exit marker to authorize automatic recovery. Manual
recovery remains available through its existing owner and lifecycle checks.

For Codex, the observer reads the exact selected native journal under the
original captured account/profile. It verifies the session metadata and working
directory on the opened file and uses a rooted directory handle. Foreign paths
are rejected lexically before access. It does not search by newest timestamp or
use terminal text to choose a conversation. Captured absence of CODEX_HOME does
not inherit a new controller override; the original HOME/USERPROFILE is used.

Structured `event_msg` records establish provider turn boundaries:
`task_started`/`turn_started`, `task_complete`/`turn_complete`, and `turn_aborted`.
Codex `thread_goal_updated` records also retain persistent goal lifecycle: an
active goal survives individual turn completion; paused, blocked, usage-limited
and budget-limited goals do not automatically resume. Repeated accounting
updates with the same goal and lifecycle status cannot revive an aborted turn.
Goal identity binds the native thread and creation marker, without copying its
objective. Other-provider goal schemas remain unqualified.

Completion with a provider error is blocked, explicit interruption is paused,
and rollback invalidates task confidence. These are native provider task/turn
boundaries, not declarations that a GitHub issue or MAC task is complete. The
existing MAC authority and lifecycle owners are unchanged.

Byte positions, physical record order and SHA256 bind observations to their
source. Tool output, repaint, response text and heartbeat records cannot revive
a completion. Partial trailing, malformed, oversized or changing records produce
unknown outcomes. Individual records use bounded memory; cancellation leaves
previous durable evidence intact. Current other-provider adapters report unknown
until qualified structured task evidence is implemented.

## Durable state and privacy

Task state travels in the existing session-signed event envelope and is persisted
by the controller. Host-cache checkpoints also carry their own session-key HMAC
so corrupt cached semantics cannot receive a metadata-only cache hit. The latest
durable task checkpoint is retained separately from observation errors. A
verified history prefix is required before later logs supersede that checkpoint.
Missing and subsequently restored older journals cannot revive a completed task;
rewritten histories stay unknown. A separate authenticated history fence also
retains fully committed unknown outcomes, so deleting a rollback, interruption
with missing task identity, or malformed record cannot revive an older task.
Partial and changing observations never advance that fence. Pausing recording reads no provider journal.

Only bounded task identity, state, source position, digests and fixed diagnostic
reasons are retained. Prompts, answers, tool output and provider errors are not
copied into task metadata. Existing transcript capture/redaction controls retain
their separate policy. The observer performs no provider launch, terminal input,
credential transfer or source-file modification.

The owner recovery dialog displays completed, unfinished, paused, blocked and
unknown task states, including a warning when the journal is behind a durable
completion. It preserves explicit manual native recovery.

## Validation and remaining implementation

An unchanged original automatic predicate, replayed with the new signed task
fixture, resumes a completed task and fails the new refusal assertion. The new
guard refuses completed, paused, blocked, unknown and missing task evidence.
Existing lifecycle unit fixtures now supply a synthetic signed unfinished task
as well as their original process identity; their assertions and deadlines are
retained. This fixture is not native-provider acceptance.

Tests cover task order and wire aliases; noise after completion; later tasks;
abort/error/rollback; partial records; foreign identity/project/account; original
profile and absent override; pause/authentication; corrupt cache; missing/older
and rewritten journals; and negotiated legacy wire compatibility. An owned
compiled Go child commits a checkpoint, is forcibly killed, and a subsequent
RPC reconciles newer journal evidence. Those journals are synthetic: this proves
real process/cache persistence, not actual coding-agent continuation.

Still required for #895: planned-restart startup admission independent of the
clean/unclean marker; a task-bound continuation action that actually continues
work rather than opening an idle prompt; host-side revalidation at consumption;
full surviving-provider and original-intent/uncertainty checks; other provider
adapters; complete durable-write/reboot/upgrade and supported-platform evidence;
actual authenticated native task continuation; complete repository gates,
independent review, exact-main CI, release and managed fleet verification.
No original requirement is removed or closed by this candidate.
