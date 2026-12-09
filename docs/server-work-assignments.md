# Server-managed work assignments

Tracking: [#1030](https://github.com/jordanhubbard/webmux/issues/1030), part of
[#1004](https://github.com/jordanhubbard/webmux/issues/1004).

This branch implements durable capacity admission, committed-source verification,
explicit owner and scoped agent proposals, local CLI/MCP offers and receipts, reviewer placement,
native notification, native Codex completion reconciliation, and the connected
source-to-peer admission/delivery/result path, including durable no-admission
exclusion before reselection. Fresh Codex 0.174 terminals have passed a real
Sparky-to-Puck execution and source-acceptance fixture, followed by a second
Sparky-to-Madmax Linux execution and acceptance fixture. Broader runtime, artifact
and production qualification remains unfinished. The fleet still runs the
earlier release; this draft is not deployed.

The reviewer chooses only among server-bound proposed-work/worker observations.
It cannot invent a scope, worker identity or source digest. Placement repeats the
live CLI challenge, native goal, committed-input and hardware checks before
transactional admission. The placement action is a separate channel: ordinary
session advice cannot become placement, and placement cannot apply generic
steering to a terminal. The exact server-authored native input is committed to
the reviewer audit before dispatch, alongside the model's reason.

A committed proposal or qualified availability offer wakes observation without
bypassing the retained hourly model budget. This prevents the routine five-minute
review cooldown from hiding an offer that expires in two minutes. Unchanged
observations still do not invoke the model.

Admission persists before native notification. Notification uses the existing
exact-turn task adapter and one deterministic request identity per assignment
fence. Its complete input bytes are retained once and reused after restart or an
upgrade. A native acknowledgement is separate from the worker's acknowledgement,
start receipt, result and independently verified completion. Lost acknowledgements
use native receipt readback and never authorize replay.

Bounded maintenance resumes pending admitted notifications without a provider
call, reauthorizes the owner and exact worker, and preserves reserved capacity
when evidence is unavailable. Its audit deduplicates unchanged outcomes across
restart. Existing-task transfer still requires a separately verified source
checkpoint/stop acknowledgement and destination context/artifacts. Cross-host
transport, native CLI qualification and real agent acceptance remain release gates;
this does not complete the coordinator-mode checklist.

## Ownership and source inputs

A work unit has an explicit key scoped to its owner, project and retained parent
task. Its scope, source-context digest and resource requirements are immutable.
The original parent's scope and native revision remain attached; neither
proposal nor assignment changes parent execution custody or starts another copy
of the parent job. Conversation-scoped Claude advice cannot become an execution
parent by inference.

A worker must offer availability using its exact live session capability. The
execution host supplies its verified project, source worktree and context proof;
request bodies cannot choose another worker, claim an arbitrary filesystem, or
substitute a hostname for local execution. SSH proxy sessions cannot offer the
WebMux server's local resources as their own.

The initial source context covers a clean committed Git baseline. Its digest
includes verified repository identity and commit identity and is portable across
separate worktrees at the same commit. Dirty, staged and untracked source is
refused at initial proposal. After retention, the original source may edit and
stage files while a peer is selected: admission rechecks the frozen commit digest
without transferring those edits. A changed source commit refuses new admission.
Execution workers always require a clean worktree at the frozen commit.
Configured Git filters, partial/sparse checkouts and submodules are refused before inspecting
content; commands disable hooks, fsmonitor, external/global Git configuration and
lazy fetching, with bounded output and one shared two-second deadline. Ignored
build artifacts and dependencies are not represented as transferred input.
Jobs requiring those artifacts can declare bounded local files using the
committed manifest described below. Larger dependency trees and artifact
transport remain separate release work.

### Declared local work inputs

Commit `.webmux/work-inputs.json` to require explicitly provisioned files in
addition to the Git baseline:

```json
{
  "contract": "webmux-work-inputs/v1",
  "files": [
    {"path": "artifacts/input.dat", "bytes": 5,
     "sha256": "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"}
  ]
}
```

This example requires the five bytes `hello`, without a newline. Paths are
relative to the execution worktree. The initial contract accepts 1–32 regular
files, at most 32 MiB combined, and a declaration of at most 32 KiB. Declare
each file's exact SHA-256 and byte count. Paths use ASCII letters, digits,
underscores, hyphens, dots and `/`, with no traversal, Git metadata, symlinks or
case-colliding duplicates. Unknown/duplicate JSON fields and unsupported versions
are refused. Platform-specific filesystem restrictions still apply.

The source proposal, worker availability and execution admission verify the
local bytes under the existing bounded context-inspection deadline. A missing or
different file refuses readiness even when the worker has the right commit.
Files can be ignored by Git; an untracked, unignored file still fails the clean
worktree requirement. Inspection reads and hashes declared content locally; it
does not download, install, execute or send file bytes to a peer or model.

The declaration is read from the frozen commit, and artifact-bearing contexts
use a distinct versioned digest. Older workers that ignore declarations cannot
match that digest and obtain admission. The source's subsequent dirty builds
and declaration edits cannot change an already-retained unit: source readback
uses its frozen committed declaration without requiring source build output to
remain unchanged. Execution workers continue verifying their actual local files.

Readiness is a fresh observation, not an immutable filesystem mount or proof that
a binary is executable on the target platform. The existing runtime/platform and
native start checks still apply. Larger files, directories, automatic transfer
and provisioning are not covered by this initial declaration contract.

## Explicit owner intake

`POST /api/coordinator/assignments` accepts `session_id` (an enrolled local
`codex:<native-id>`), `work_key`, `scope`, and `needs`. The owner explicitly
authorizes an independent work unit; this does not start a worker. The server
reads the current native goal, preserves its original scope and revision,
verifies committed inputs, and derives the retained parent and source digest.
The body cannot supply a parent identity, source digest, execution host or worker.
A local project authority pin is required. Privacy exclusions, native access
revocation and the Terminal-mode boundary remain enforced.

An exact retry returns the retained proposal. Changed scope or source under the
same parent/key is refused. The source worktree is retained, and admission
refuses a destination in the original parent's worktree. Independent work needs
an isolated destination workspace.

`GET /api/coordinator/assignments` returns only the authenticated owner's retained
work, without probing native agents, peers, Git or the model. Optional `project`,
`cursor` and `limit` (1–100) bound the page. Follow `next_cursor`; restart from
zero if `history_epoch` changes. Account JWT access is required; terminal agent
capabilities and native session-client grants cannot select a parent or list owner work.

## Local agent work requests

`webmux_work_request` (MCP) and `webmux coordinate work-request` (JSON on stdin)
submit the caller's own explicit independent work unit through the private
`POST /work/request` listener. The input contains `work_key`, complete bounded
`scope`, and `needs` (required OS, architecture, CPU millis and memory bytes;
disk and GPU requirements are optional). The original goal, reviews and tests
remain in force. This API does not infer independent scope from a blocked goal.

The server derives the native parent from a fresh authenticated live CLI
challenge and independently reads its enrolled goal and project. It verifies
clean committed inputs and a local project authority pin. No owner, parent,
peer, worker, host, native ID or source digest can be supplied in the request.
The capability, current broker run, worktree, committed context and native goal
are checked again in the retention transaction, including exact retries. A
replaced CLI, revoked capability or changed goal cannot reuse an old proposal.
Terminal mode refuses intake. No model call, native input or worker launch
occurs during intake; a committed proposal wakes the existing reviewer.

The receipt contains only the assignment ID, original key/scope and retained
state, with `execution_admission: false`. It omits worker/peer identities,
parent scope, worktree and inventory. A later admitted or completed state on
retry still grants the requester no execution permission. Both CLI and MCP
refuse receipts claiming execution or changing the requested scope. Work
placement and source acceptance remain separate duties.

Local broker execution uses the stable node ID, matching native goal authority
and hardware placement. The terminal's hostname remains its display/address
field; a `localhost` label cannot substitute for a node identity.

## Waiting for assigned work and results

The MCP tools accept optional `wait_seconds`: `webmux_work_status` waits up to
90 seconds for this session's assignment or inbox, and `webmux_work_result`
waits up to 900 seconds for independently stopped work belonging to the caller's
own `work_key`. Zero, the default, preserves immediate reads. Use these waits
inside the original active goal instead of shell sleep commands, repeated model
status turns, or blocking the goal merely because its child is pending.

The session-scoped MCP process performs bounded local authenticated reads every
two seconds. Each read reloads private access; source reads repeat the existing
native identity and committed-context checks. No model, peer discovery, shell
command or native input is involved in the wait itself. Authorization failures,
changed original unit/context, malformed replies and cancellation end the wait
without retries. A worker report alone does not end a source wait: independent
native stop remains required. Timeout returns the latest state; it never implies
completion. `peer-pending` is a valid source state.

Waiting never acknowledges a message, renews an availability offer, claims an
execution start, records source acceptance, changes a goal or resumes an idle
agent. Offer expiry and the unique start-once receipt remain separate checks.
An agent must validate a returned result and explicitly record acceptance.

A two-host Codex 0.174/OpenRouter fixture at revision `99a70f6e` verified real
Sparky-to-Puck placement, one local computation, a reported result and independent
native completion, but **failed source acceptance**: the source stopped waiting
before it consumed the result-ready notice. The bounded waits address that flow;
the failed run is retained as evidence and does not qualify the full handoff.

The replacement fixture at revision `9f9d13a1` passed with fresh Codex 0.174
terminals on Sparky and Puck using OpenRouter `openai/gpt-6.1-sol`. Both agents
used scoped tool waits. Puck obtained one fresh start-once receipt, ran a local
command producing sum 5050 and the committed input SHA-256, reported its result,
and independently completed its original native goal. Sparky fetched the result,
recomputed both values locally, recorded acceptance of the exact result digest,
and completed its original native goal. Unrelated dirty source progress remained
intact; Puck retained the source authority pin and no copy of the parent task.
Both private services were stopped and provider-bearing configuration removed.
This qualifies that fresh-terminal path, not already-loaded registration refresh,
other CLI/provider combinations, arbitrary artifacts or fleet speedup.

A second fixture at the same runtime revision passed with Sparky Linux ARM64 as
source and Madmax Linux AMD64 as worker. It verified the same original-goal,
immutable-input, one-start, local-computation, independent-stop and source-result
acceptance boundaries. Both private services and native agents exited; listeners
closed and provider-bearing configuration was removed. Streamed archive checks
found no copy of the authorized provider key. This extends the qualified worker
platform path; it does not qualify existing-task migration, artifact transfer or
production throughput. See the [Linux acceptance receipt](https://github.com/jordanhubbard/webmux/issues/1030#issuecomment-7482170065).

## Live CLI availability

`webmux coordinate availability` and the `webmux_worker_availability` MCP tool
explicitly offer or withdraw a worker. `webmux coordinate assignment-report` and
`webmux_assignment_report` receipt assigned work. These operations use the
existing session capability and a per-invocation selector; clients cannot name
another worker. An idle or blocked original goal is not authorization to change
its mission.

Offers expose `native_qualified` and, when unavailable, a clear
`native_unavailable` explanation. Availability can be recorded as metadata when
native enrollment is missing, but it cannot pass execution admission. The initial
execution adapter requires an explicitly enrolled active Codex goal with native
message access. The server separately verifies its goal, scope revision,
conversation and daemon incarnation against the CLI-selected conversation and
execution worktree. Other runtimes retain their existing terminal, logging and
review services; they do not qualify for this assignment execution adapter.

The CLI wrapper publishes a private routing record independently of optional
transcript recording. The server challenges that live invocation over loopback
using a fresh nonce and HMAC with the existing terminal recovery secret. The
secret is never sent to the endpoint. Responses bind the invocation, native
conversation, local directory and platform; the broker rechecks its current
process generation before accepting them. Cached shell activity is insufficient.
Only qualified native identity evidence is accepted. Old wrappers fail closed.

The wrapper closes its source endpoint when its child exits. This is **not**
native task completion: an agent daemon can continue after a CLI disconnects.
Neither endpoint disappearance nor a replacement CLI releases retained capacity.
The MCP adapter treats a historical running receipt as an error, preserving its
structured evidence while refusing another execution start.

## Admission and resource accounting

Offers expire within 120 seconds and carry a monotonically increasing revision.
Admission rechecks the current worker incarnation, owner, project, context and
offer revision, and a fresh server context proof, in the same serializable
transaction that reserves capacity. Changed proposals, stale offers and stale,
invalidly future or unknown required measurements are refused.

CPU, available memory, disk and individual GPU VRAM reservations account for
outstanding assignments across owners and projects on this execution node.
One outstanding assignment occupies its worker and source worktree. Disk
admission can use the WebMux-home measurement only when filesystem identity
proves that it also describes the worker's worktree. Unsupported identity is
unknown. These are conservative placement reservations, not OS resource limits;
existing unmanaged processes can still change actual resource use.

## Receipts and resource release

Only one successful `running` request returns `start-once` with `replayed: false`; retries return a historical receipt and never authorize another start.
The `execution_admission: false` field on the read-only status response describes
that read: it never grants a new start. It does not revoke a fresh start receipt
and is not an additional condition that must become true before execution. `start-claimed` is not independently verified native execution. Worker receipts progress through `admitted`, `acknowledged`, `start-claimed` and
`reported`. Request IDs retain their exact original response and reject changed
payloads. The capability, assignment fence and current project are checked before
receipt replay. A worker result is explicitly a report; it cannot independently
prove completion, release capacity, change task ownership or authorize transfer.

Native completion confirmation is a separate server-adapter operation; worker
reports and model output cannot supply it. Admission retains the exact native
goal, revision, conversation and daemon incarnation. Every worker receipt must
still match that binding. A new goal in the same CLI cannot inherit an offer or
replay the old goal's start receipt.

Bounded deterministic maintenance independently reads the enrolled native API.
Capacity is released only after the bound goal is complete, its last native turn
is stopped, and its thread is idle. It rechecks the original execution project,
worktree, native identity and a short evidence deadline in the ledger transaction.
Goal completion while a final turn is in flight is insufficient. The queue rotates
past unavailable workers and runs without a model/provider or transcript logging.

The completion adapter cannot set a native goal's status. Production native
clients still refuse `thread/goal/set`; only the disposable fixture owner uses
that RPC in the real-executable qualification. Codex 0.174.0 passed isolated
native completion and idle-turn qualification with a local deterministic provider.
Its scoped MCP launch is now separately qualified against the real 0.174.0
executable and WebMux adapter: two distinct invocation bindings each expose
`webmux_work_status`, execute it with the original capability/cursor/invocation
header, and return its result to the native model loop. The provider is a local
deterministic fixture with no credentials. The 0.171.0 transport adjustment is
not applied to 0.174.0. This does not establish interactive shared-daemon selected
thread identity or qualify an automatic worker offer; missing identity still
refuses admission.

On macOS and Linux, fresh local Codex 0.174.0 `codex exec` commands started
through a WebMux terminal can also receive the invocation-scoped MCP server.
WebMux rechecks the current scoped view before registration. Denied access or
an explicit MCP override leaves the command's original tool configuration in
effect. Shared viewers retain their existing signed conversation binding.

Run the opt-in transport qualification with a helper built from the same source:

```sh
go -C webmux/server build -o /absolute/private/webmux ./cmd/webmux
WEBMUX_QUALIFY_NATIVE_MCP=owner-fixture \
  WEBMUX_CODEX_BINARY=/absolute/path/to/codex \
  WEBMUX_MCP_HELPER=/absolute/private/webmux \
  go -C webmux/server test ./internal/coordinationclient \
    -run '^TestNativeCodex(Executable|ShellAlias)MCP$' -v -count=1
```

The test uses fresh homes/workspaces and cleans up only its private daemon if
one was started. It neither reads production credentials nor changes production
hook trust or daemon policy.

A separate [native MCP binding checkpoint](native-worker-binding.md) now has
real-daemon qualification for per-invocation signed challenges, cross-registration
refusal, reentrant challenges through the production native client and credential
teardown. Broker/scoped-worker admission now consumes those proofs, with a
second live-source challenge and native goal/privacy checks around signing.
Recorded native targets are reused for placement and pending delivery. This
qualifies the binding path. New and cold-resumed TUI viewers also pass through
the production private transport preparer while retaining the owner's existing
MCP configuration. Explicit sandbox/approval flags and other unqualified options
retain their original local CLI launch. Fleet worker execution, loaded-conversation
registration refresh, broader option support and peer/fleet acceptance remain
unfinished. These checks do not qualify TUI focus or recovery selection.

An unavailable, unloaded or replaced goal leaves execution uncertain and capacity
reserved. Offer expiry, CLI exit, worker disappearance, result reporting,
coordinator restart and provider failure do not free it. Native quiescence is not
OS resource isolation or proof about detached external processes. A completed
assignment still requires the original source task's acceptance, reviews and
validation; it does not complete or transfer the parent task.

Local status exposes only the selected worker's assignments, capped at 100 with
an explicit incomplete flag, plus its own availability offer. Other workers,
accounts and projects are excluded. Missing retained history fails closed.

## Returning results to the original task

The source CLI can use `webmux coordinate work-result` (MCP
`webmux_work_result`) with `{"work_key":"original-key"}`. The local endpoint is
`POST /work/result`. It independently binds the current invocation to its original
native goal, repository and worktree. The caller cannot supply a parent, worker,
native selector or owner. Dirty source files are allowed: reading results admits
no execution and does not require stopping the source's own edits. The returned
`context_sha256` describes the original input, even if the source has advanced.

A worker report is untrusted task data. `native_stopped` requires the separate
native completion reconciliation. `result_sha256` binds the exact assignment,
fence, input digest, report, outcome and stop evidence; a provisional report's
digest changes when independent completion is recorded.

After its required validation, the source can call `webmux coordinate
work-decision` (MCP `webmux_work_decision`, endpoint `POST /work/decision`) with
`request_id`, `work_key`, that exact `result_sha256`, `decision` (`accept` or
`reject`) and concrete `evidence`. Decisions require independent stop evidence;
accepting requires a successful reported outcome. The decision records the
source's validation claim. It does not independently prove result correctness,
complete a native goal, transfer custody or release capacity. A later decision
needs a new request ID. Exact retries return a `replayed` historical receipt;
changed retries are refused. Current source authorization is checked before any
receipt replay. An updated source decision does not change the result digest.

The scoped result projection omits worker/peer identities, capacity and the
parent's full scope. Source result API/CLI/MCP access and decision receipts are
implemented and qualified with separate real Codex 0.174 terminals and the
OpenRouter provider. The fixture checks source validation and acceptance with
unrelated dirty source files present.

After independent native completion, deterministic maintenance sends a
`webmux-work-result-ready/v1` notice to the original source goal. This requires
no reviewer model call or provider budget. The notice contains the original work
key, result digest and input digest, never worker-authored output. It asks the
source to fetch and independently validate the untrusted result. The reviewer
pane records the exact input, purpose and native receipt.

Notification requires current owner/project authority, original source custody,
the same native goal/scope/repository/worktree and an active native turn. Paused,
blocked, complete, idle or changed goals retain the result without resumption.
Dirty source files do not block notification. Exact retained input and a stable
native dispatch ID reconcile lost acknowledgements across ledger reopen without
resending input. An accepted/rejected result leaves the pending notification
queue; a notification does not itself record acceptance or alter capacity.
Peer execution remains a draft rollout gate.

## Verified peer worker offers

Assignment coordination uses a separate, default-off `coordination_work` flag
on the saved outgoing peer and its incoming server grant. It requires project
summaries, a mapped local account, a pinned HTTPS node/account/TLS identity, and
an incoming grant bound to the source node and source account. These settings
are available in Manage servers and the server/grant management API. Native
bridge and session-client credentials cannot acquire this permission. Removing
summary permission clears assignment permission; changing the mapped owner or
source does not carry it forward implicitly.

The ordinary bounded project snapshot includes `work` only when both sides opt
in and the requester asks for version `v1` through `X-WebMux-Work-Offers`.
The receiver rejects work context returned under the wrong source mapping.
The projection exposes at most 16 eligible offers with an explicit `incomplete`
flag, their broker member references, offer revisions, context digests and
expiry, and whether the sampled home filesystem describes the worktree. A
`native_delivery_contract` advertises destination support. Automatic placement
requires `webmux-peer-native-delivery/v2`, which includes durable exclusion and
reselection. Absent, v1 or unknown contracts remain observable but cannot be
selected for automatic placement.
Native conversation/task IDs, invocation bindings and source paths stay
on the execution host. Only active local broker members in the selected
account/project can advertise a qualified native offer. Expired/withdrawn offers,
replaced broker generations and workers/worktrees with outstanding capacity
reservations are excluded. Advertising does not create a local task authority
for a project pinned to a different node.

This is authenticated placement context with `execution_admission: false`.
It does not reserve capacity, deliver native input, renew offers, start an agent,
transfer task custody or infer that any old execution stopped. Existing summary, message and
shared-reservation grants do not gain assignment authority through this change.

## Destination-side peer admission

`POST /api/federation/coordination/work` accepts `operation` (`status`, `admit` or `cancel`)
and a `webmux-peer-work/v1` envelope through the dedicated HTTPS server grant.
The source node/account and destination receiving account must match the grant.
For admission, the destination project must already be explicitly pinned to that
source node; admission neither changes that pin nor registers a copy of the remote parent.
The envelope carries the independent scope, resource needs, committed context,
source assignment and history epoch, selected worker/offer revision, and expected
destination epoch. It cannot supply worker native IDs, invocation keys, source
paths, metrics, a local start claim or completion evidence.

The destination derives fresh signed worker/native identity and committed inputs
from its retained local offer, then reserves resources using the same transaction
and hardware sampler as local admission. Local and incoming work share worker,
worktree and CPU/memory/disk/GPU accounting. Concurrent requests cannot reserve
the same headroom. Unknown metrics, stale offers, changed native goals/instances,
changed inputs and mismatched authority refuse admission without retaining a
reservation. Comparing literal path strings across hosts is not an isolation
check; the destination uses its own verified worktree and native binding.

The exact envelope and destination assignment are retained atomically. Status and
an exact admission retry return that original state without probing or starting
a worker, including after restart/disconnection. Once admitted, changed scope, selected
worker, offer or source history under the same source assignment conflicts. Destination
history changes return `history-changed`; they do not imply safe re-execution.
The incoming namespace upgrades assignment history to schema 2 atomically, so
older binaries fail closed instead of rewriting records without their peer origin.

Peer receipts expose only envelope-bound assignment state, fence, delivery state,
untrusted result/outcome and independent stop evidence. They always have
`execution_admission: false`. The selected worker still uses its own local scoped
acknowledgement and unique `start-once` claim; a remote peer cannot call a start or
completion operation. A report does not free capacity. The destination's enrolled
native adapter confirms the exact goal's completion and quiescence before release,
without needing to elect local project authority. Revoking peer permission blocks
new peer operations; it does not kill retained worker-owned work or invent stop
proof. Incoming work does not enter the destination's source-notification queue.

## Source selection and peer progression

The reviewer sees a bounded interleaved window of local and remote candidates.
Remote candidates require current bilateral permission, the supported native
input contract, the exact committed context, and fresh compatible hardware.
Resource filtering is advisory; the destination transaction independently checks
all retained reservations. Pending owner proposals can request their project
snapshot without inventing a local broker worker for the original native task.

Selection binds the saved peer, mapped accounts, node/TLS identities, both history
epochs, exact offer revision and a continuous authorization generation. Routine
metric refresh preserves a bound choice; permission withdrawal and restoration
invalidates it even if no maintenance pass observed the intervening withdrawal.
Before any admission request, the source retains an immutable outbox envelope
and rechecks its original active goal, committed input and parent custody. The
reviewer audit contains the exact native input the destination will deliver.

Deterministic maintenance queries status over the identity-verified pinned HTTPS
connection. Only an authenticated `absent` response followed by fresh original
source authorization permits an admission attempt. A lost admission reply keeps
the same envelope and route; after a database reopen, status reconciles the
existing destination assignment without another selection or worker probe.
Already-admitted work can be observed while its original source is inactive;
maintenance never resumes the source to obtain a receipt.

Destination delivery retains a private one-attempt native dispatch ledger and
uses the selected worker's exact active goal/turn. A missing acknowledgement
requires native readback, never input replay. It does not copy the source parent
or change the destination project's remote authority pin. The worker must still
obtain its own unique start receipt. Independent native completion releases
capacity; the source applies the envelope-bound receipt and later sends the
original goal its result-ready notice. Source acceptance stays independent.

The connected HTTP/native-protocol fixture covers selection, admission, exact
input delivery, worker receipts, independent stop, returned result and a single
source notice. It also covers permission withdrawal/regrant, legacy peers,
stale snapshots/offers, changed goals/commits, altered native input, wrong owners,
Terminal mode and a lost admission reply recovered across ledger reopen. These
fixtures do not prove real coding-agent execution across multiple hosts.

## Excluding a never-admitted peer attempt

An expired selected offer or a definitive admission refusal starts a separate
cancellation protocol. The source persists cancellation intent before network
I/O; no new admission attempt may begin afterward. A transport timeout or an
`absent` read alone never releases the selected route or its worktree occupancy.
Every source write also binds the exact envelope hash, so a late old attempt
cannot update a newer selection on the same saved peer.

The destination serializes `cancel` with admission. If admission won, cancellation
returns that retained assignment and leaves its work, capacity and native goal
untouched. If no assignment exists, it atomically retains an envelope-hash
tombstone before returning `cancelled` with `no_admission_evidence_sha256`, fence
zero and `execution_admission: false`. That evidence is separate from a native
stop, worker result, execution start or source acceptance. It is trusted only
through the exact pinned HTTPS identity and current dedicated server grant.

An authenticated sender may exclude its own never-admitted envelope without a
project execution-authority pin. This allows recovery when admission was refused
for a mismatched pin. It cannot cancel an admitted assignment, affect a different
source/account, change a pin or acquire execution authority. Admission continues
to require the explicit project pin and fresh local worker/context/resources.
Cancellation needs no worker/native/Git probe or active original source goal;
status/exclusion also support a retained legacy scope that cannot be encoded for
native delivery. Missing legacy offer-expiry metadata requests exclusion rather
than guessing a new admission deadline.

Every later status/admit/cancel for the exact excluded envelope returns its
exclusion evidence before considering a newer assignment. Tombstones survive
ledger reopen and offer renewal; delayed old requests cannot revive execution.
The source retains a compact closed-selection history before returning the same
immutable independent unit to `proposed`. It excludes the old worker/offer in
that destination history; another host or a genuinely renewed offer still needs
fresh model selection and original-source/worker admission checks. A lost cancel
reply recovers through authenticated status, including while the source is
blocked. Neither parent nor worker is resumed to obtain exclusion evidence.

The source audit records the cancellation reason and bound envelope before I/O,
then the exclusion receipt and requeue. Permission loss keeps the route held;
destination history loss freezes it even if an old exclusion reply arrives
later. Schema 5 protects cancellation intent, tombstones, closed selections and
schema-4 native send/readback records from older writers. Missing retained
namespaces fail closed. History is bounded to 64 closed selections per unit and
65,536 destination tombstones; exhaustion refuses new state without evicting
exclusion evidence or reviving old offers. Older retained peer selections may
need their receiver upgraded before cancellation can reconcile; there is no
unsafe fallback.

Tests cover both serialization winners, delayed old admission after reopen and
renewal, interrupted cancellation, source/receiving account checks, permission
withdrawal/regrant, history loss, unchanged native send claims, bounded history,
late same-peer writers, inactive source recovery, and fresh selection of a renewed
offer through HTTPS. These are controlled protocol/native fixtures. Actual
multi-host execution/acceptance with fresh Codex 0.174 terminals is qualified
as described above. Loaded-terminal refresh, broader CLI/provider/artifact
qualification and production rollout remain gates; this draft is not deployed.

The reviewer can request a local work proposal with the `propose_work`
intervention when an active native task has one unambiguous managed-terminal
binding. This is advice to the existing worker to describe an independent unit;
it does not itself create an assignment, choose a host or transfer its parent.
The worker uses the existing local guide/work-request interface, so it needs no
fleet view and no new MCP registration. Proposal intake still verifies the live
caller, native task and transferable inputs. Normal placement admission remains
a separate action. The reviewer does not offer this request for conversation-only
adapters or sessions without a qualified local binding.
