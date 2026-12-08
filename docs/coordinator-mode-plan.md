# Terminal and agent coordinator modes

Tracking: [#1004](https://github.com/jordanhubbard/webmux/issues/1004).
This is the acceptance plan for the complete two-mode product. Implementation,
isolated qualification, deployment and measured effectiveness are separate gates.

## Current release and scope

As of 2026-12-07, Puck and Sparky run merged release `bd33132b`;
Madmax and Meateater run `9344510b`, which fixes Claude history after directory
changes. All four are reachable and explicitly configured in coordinator mode
with persistent OpenRouter settings and paused-goal resumption enabled. Puck
runs a stable Developer ID signed application; actual reboot and protected-folder
acceptance remain unverified. These deployments preserve existing job processes.
The placement branch remains undeployed. Server settings stay independent of
the coding CLI selected in any pane.

Draft [#1031](https://github.com/jordanhubbard/webmux/pull/1031) adds local and peer
execution assignments. Its fresh-terminal Sparky-to-Puck fixture passed at
`9f9d13a1`; a second Sparky-to-Madmax Linux fixture also passed at the same
runtime revision. This branch is not deployed. Windows service qualification is tracked
separately in [#1008](https://github.com/jordanhubbard/webmux/issues/1008) and
[#1043](https://github.com/jordanhubbard/webmux/pull/1043). Passing either fixture
does not complete the fleet or existing-task handoff requirements below.

## Architecture and user experience

The terminal core owns local/remote PTYs, the federated 2D grid, optional logging,
display and recovery. **Terminal** is the default mode. It needs no model
connection and starts no reviewer, agent provisioning or autonomous coordination.
Stored model settings remain inert there. Disabling coordination fences agent
effects and cancels model requests while preserving terminal process custody.

**Agent coordinator** adds server-owned observations and bounded model decisions.
Its administrator configures the provider URL, API key and model in Settings or
through the configuration API; the server loads the persistent configuration at
startup. Provider failure stops intelligent steering and preserves terminal
service, existing jobs and deterministic receipt reconciliation. Login lifetime
is a separate server setting.

The independent reviewer explains its inputs, decisions, refusals and receipts
in its dedicated pane. Questions cannot change its mission or grant authority.
The toolbar's **Hide reviewer** / **Show reviewer** preference controls this
browser's layout without stopping the reviewer, discarding the draft question or
changing permissions. Terminal mode has no reviewer pane or toggle. The model
budget is persisted and configurable; an unavailable provider, exhausted budget,
idle native session and missing execution authority are distinct states.

Coding CLIs need local assignments, context, reporting and messaging. They do not
need fleet inventory polling or global placement logic. The server collects
fresh local and authorized peer hardware/task facts and chooses among eligible
workers. A model proposal never grants access: deterministic code validates
owner, project, native incarnation, scope, capacity, fences, freshness and
idempotence before applying an action. Terminal text, CWD and discovery alone
are not execution authority.

## Implemented boundaries and qualification

- Mode isolation, provider persistence/repair, Settings/API and terminal survival
  have unit, race, contract, browser and real PTY coverage. Optional transcript
  logging remains available in both modes. Provider repair preserves budgets
  and does not reset uncertain dispatches.
- [Hardware observations](coordinator-hardware.md) cover CPU utilization/load,
  memory capacity/availability/pressure, swap activity/allocation, disk space,
  GPU utilization/VRAM and host capabilities. Values have timestamps; unavailable
  or stale values never imply spare capacity.
- [Task custody](coordinator-task-custody.md) binds immutable native goal/scope
  and a single fenced steering owner. Codex exact-turn steering uses native
  acknowledgement/readback. Linux Claude conversation advice is deliberately
  separate from exact-turn execution, completion and handoff authority; see
  [Claude scope](claude-native-coordination.md).
- [Peer context](coordinator-native-peer-context.md) uses explicit project
  authority, owner grants and pinned TLS. Coverage is bounded and incomplete.
  Cross-owner access, stale evidence and missing identity are refused.
- [Local CLI/MCP operations](local-work-interface.md) expose exact local custody,
  inbox, progress and receipts. [Native worker binding](native-worker-binding.md)
  authenticates the live invocation and selected native conversation; pane focus
  and a process name cannot substitute for that proof.
- [Execution assignments](server-work-assignments.md), in draft #1031, retain
  independent immutable work units under the original parent, reserve local or
  peer capacity, deliver one native notification and require one start-once
  receipt. Worker acknowledgement, reported result, independently verified native
  stop and source result acceptance are distinct. Lost replies reconcile through
  retained evidence without replaying uncertain work. Durable no-admission
  tombstones exclude a prior destination before reselection; history loss freezes
  the selection. Bounded local MCP waits avoid shell keepalives and repeated
  model status turns.

The real two-host fixture used fresh Codex 0.174 terminals and OpenRouter
`openai/gpt-6.1-sol`. The destination executed locally, reported a sum and input
SHA-256, and independently completed its original goal. The source recomputed
both values and accepted the exact result digest. Original goal identities and
unrelated dirty source progress survived. No parent task was copied to the
worker. The preceding fixture failed source acceptance when its agent stopped
waiting; that failed control remains part of the evidence. See the assignment
document for scope, receipts, validation and cleanup.

Claude integration is tracked in #1011. The new internal Linux peer adapter is
qualified against isolated Claude Code 2.1.278 and 2.1.337 processes; native accept/hold/
refuse policy was exercised without using production credentials or jobs. It is
connected to administrator Settings/API enrollment, owner-scoped inventory/logs,
durable conversation-advice admission and reviewer receipt maintenance in merged
#1012. Actual isolated controller acceptance passed, including server restoration,
owner separation and Terminal-mode refusal. Conversation-scoped advice remains distinct from exact-turn task
steering and verified handoff. See [adapter scope](claude-native-coordination.md).

Reviewer observation rotates across bounded native/terminal samples, retaining
sampling positions across restart. Hardware timestamps do not themselves cause
model calls. Native receipt maintenance continues without a provider or loaded
original thread. Omitted work stays unknown, and unchanged reconciliation does
not flood the audit. Native transcript excerpts preserve recent command identity,
turn, status and exit code within their encoded byte budget and disclose omitted
or truncated records. The native projection omits raw shell commands and their
individual durations; absence of SSH text there cannot prove local execution.

## Full-goal acceptance

These boxes describe the complete release requirements, not isolated milestones.

- [x] Persisted Terminal / Agent coordinator switch, default Terminal, in code,
  Settings and API. Terminal retains grid, federation, transports, logging,
  display and recovery without model calls, agent hooks or reviewer UI.
- [x] Persistent independent model configuration and repair, with provider outages
  preserving terminal service and job custody. Reviewer questions, visible audit
  and per-browser hide/show preserve mission and permissions.
- [x] Timestamped local hardware intelligence with explicit unavailable/stale
  observations and authorized coordinator/agent access.
- [ ] Project-scoped remote facts and hardware, ownership races/failover,
  duplicate-work prevention and cross-owner refusal qualified together across
  the intended fleet; discovery never creates authority.
- [ ] Model placement, simultaneous capacity reservations and CLI delivery expose
  proposed/admitted/delivered/acknowledged/running/completed/failed/uncertain states
  backed by actual receipts, including refusal and network-loss cases.
- [ ] Existing-task migration obtains a verified source checkpoint/stop
  acknowledgement and verifies destination context/artifacts before transfer.
  Independent child work is not a substitute for this requirement.
- [ ] Artifact readiness beyond a clean committed Git baseline, already-loaded
  MCP registration refresh, broader CLI options/runtimes/providers and native
  platform support meet their documented release scope. The Codex reload request
  has no thread selector. Metadata-only before/after probes also change without
  a refresh, so they do not establish its effect on active MCP connections.
  Actual Codex 0.174 native turns/MCP calls with per-thread configurations retain
  their v1 tools after notification, resume overrides and reload, just as in the
  no-action control. A separate changed-global-registration fixture successfully
  refreshed the changed server across two loaded conversations while retaining
  the unrelated server, the original active goal and an in-flight tool call.
  The changed-config/no-reload control retained old tools. This establishes a
  native refresh mechanism; WebMux ownership, readback and scoped overrides are
  implemented in the draft described below. See
  the [controlled refresh evidence](https://github.com/jordanhubbard/webmux/issues/1030#issuecomment-7482536074).
  A further [shared-template qualification](scoped-mcp-refresh.md) refreshes two
  enrolled conversations while keeping their private grant environments separate,
  denying access to a conversation without a grant, and preserving an unrelated
  connector. Its repeatable native script includes a no-action control; the draft
  manager now creates/reuses those templates and supports explicit upgrades.
  Coordinator startup now refreshes existing managed templates with revision
  caching and bounded retry. An isolated macOS real-service restart preserves
  active native turns/goals and private grants, with a Terminal-mode negative
  control. Browser-pane restoration, other native platforms, real providers and
  legacy migration remain open in #1048.
- [ ] Real multi-host acceptance covers uneven loading, stale metrics, expired
  grants, provider failure, coordinator restart and original job custody;
  isolated successful receipts alone do not prove production effectiveness.
- [ ] Reviewed placement/handoff changes are merged and deployed to puck, sparky,
  madmax and meateater in explicit coordinator mode, preserving running jobs and
  verifying provider readiness and bounded review loops on every host.
- [ ] Comparable before/after task evidence demonstrates reduced wasted wall
  time. Required validation and genuine human/physical acceptance remain intact.

## Process-flow evidence and remaining analysis

The initial Madmax review-loop sample measured 827 explicit sleeps consuming
10.25581 hours of a 22.3511-hour window (about 45.9%), with repeated unchanged
owner/queue checks. Other directly observed problems were review/evidence
amplification, fine-grained SSH proxying and confusing connected terminals with
active native work. Corrective mechanisms are event/assignment-driven waits,
batched stable review inputs, local execution with explicit placement and native
status/receipt evidence. Repeated unchanged blockers do not become progress
merely because a peer PID is alive.

The [2026-12-07 fleet checkpoint](https://github.com/jordanhubbard/webmux/issues/1004#issuecomment-7480906921)
records ten acknowledged Sparky steering interventions and three on Puck at last
contact. Direct native reads distinguished an unloaded Madmax Codex conversation
from idle, advice-enabled Claude on Meateater. Neither was an LLM credential
failure. Two active Sparky conversations had no repeated identical status-command/
output pairs in a bounded two-hour sample; their command/reasoning time
proportions differed substantially. These samples are different workloads and
do not establish a comparable fleet speedup or the historical date of a model
regression. Keyword intent counts, native token counters and command intervals
are not percentages of productive CPU or wall time. Wrapped commands, overlapping
builds and tail-limited logs leave work unclassified.

The cause of one unenrolled Sparky Claude process exit during the prior rollout
also remains unestablished. Retained pane/native identities do not prove the
survival or completion of unrelated subprocesses. Keep #1004 open until all
acceptance requirements above have current, scope-matched evidence.

Native conversation steering outside Git uses an account/node/runtime/conversation-bound `native-session` namespace, selected only by the trusted enrolled adapter. It is rejected by ordinary repository/member and execution-placement paths. This lets the server steer workflow loops in a home-directory session without manufacturing repository authority. Existing repository-bound tasks retain their authority if metadata disappears; selected native namespaces remain stable if metadata appears. See `claude-native-coordination.md` and `validation/native-nonrepo-steering-2026-12-08`.
