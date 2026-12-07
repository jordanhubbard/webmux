# Terminal and agent coordinator modes

Tracking: [#1004](https://github.com/jordanhubbard/webmux/issues/1004).
This checklist tracks the complete implementation goal. Passing the first
milestone does not establish fleet placement or task handoff acceptance.

Implementation checkpoint (2026-12-06): #1005 (mode boundary) and #1007
(hardware evidence, its inspector and authorized peer context) are merged into
main at `d6be956fae8d66be30e72b68b77f5437cfceff3e` and deployed to puck, sparky,
madmax and meateater. All four serve the same UI, retain their saved independent
OpenRouter connection, run explicitly in coordinator mode, and return fresh
hardware measurements. All 51 original native pane identities survived rollout.
Protected configuration, mode and hardware endpoints reject unauthenticated
requests. Local race, contract, frontend and focused browser checks passed.
Nonrequired Windows MSI fixture failures also reproduce on main (#1008); the
Linux agent browser fixture now explicitly enables coordinator mode.

#1010 is merged (`343d9c13`). Codex native task identity, exact-turn steering and receipt
readback are now connected to the durable task ledger; they no longer require
optional broker recovery recording. Native subjects do not join/revoke broker
membership. Readback runs in bounded coordinator maintenance, persists private pagination and
updates the visible audit without another model request. Native/policy refusals,
changed tasks, one-send retry, lost ACK and later-goal readback have focused race
coverage. Full coordination/evaluator/session/HTTP race suites pass, with focused
follow-up checks for provider revision guards and retained failure details.

Read-only native probes passed on three Codex hosts, and a disposable daemon with
an independent reviewer connection qualified exact-turn ACK/readback. The combined
real-daemon/controller acceptance also passed, including injected accepted-receipt
loss, reviewer reconnection and model-independent readback. Full fleet dispatch
is still unproven. Claude native advice (#1012) and native-only peer context (#1015) are also
merged. Next: the combined native rollout, minimal CLI assignment integration,
remote authority routing, resource admission, placement and verified handoff. No completed
handoff or full fleet coordination acceptance is claimed.

## Architecture

The terminal core owns PTYs, local/remote grid federation, transcripts, recovery,
display and native process custody. It requires no model connection. The optional
coordinator owns model-assisted observations and bounded decisions. Coding CLIs
receive local assignments/messages and report results; they do not need to poll
or reason about a whole fleet.

A model proposes a decision. Deterministic server code validates authorization,
project identity, process incarnation, task ownership, reservations, deadlines,
idempotence and evidence before applying it. Model output cannot grant access.
Provider outages stop intelligent steering and leave terminals/jobs running.

## Delivery and acceptance

- [x] Explicit persisted major-mode switch, default Terminal; Settings/API and
      legacy policy use one switch. Terminal starts no reviewer/agent maintenance,
      provisions no new agent capabilities, and retains inert model settings.
      Turning it off cancels model requests and fences agent actions without
      replacing terminal processes. Unit, race, browser and real PTY checks.
- [x] Timestamped, bounded local hardware observations: CPU utilization/load,
      memory capacity/available/pressure, swap allocation/activity, disk free,
      GPU utilization/VRAM/capabilities. Unsupported and stale values are unknown,
      never zero spare capacity. No model-selected commands or target paths.
- [ ] Authorized, project-scoped remote evidence and hardware summaries, with
      freshness and provenance. Reuse explicit grants/pinned TLS and owner maps;
      discovery alone never creates access. Cross-owner negative acceptance.
- [ ] Durable task ownership and a single fenced steering authority per task;
      bounded leases and restart/failover behavior prevent competing reviewers.
      Claims explain conflicts; execution admission enforces exclusivity.
- [ ] LLM placement uses observed capacity and real capability/context matching.
      Destination reservations account for simultaneous assignments. Decisions
      and refusals appear in the coordinator pane with evidence and uncertainty.
- [ ] CLI adapters expose minimal assignment, acknowledgement, result and message
      operations. Proposed/admitted/delivered/acknowledged/running/completed/failed/
      uncertain states reflect real acknowledgements, never inference from HTTP
      admission. Uncertain dispatch is not blindly replayed.
- [ ] Cross-host delegation and existing-task handoff validate destination
      context/artifacts and obtain source checkpoint/stop acknowledgement before
      execution transfer. No speculative migration or duplicate execution.
- [ ] Native real-agent and multi-host acceptance covers duplication, conflicts,
      uneven resource loading, stale metrics, expired grants, provider failure,
      coordinator restart and original job custody. Preserve required validation.
- [ ] Deploy reviewed code to puck, sparky, madmax and meateater with explicit
      coordinator mode and the already-validated server-wide OpenRouter settings.
      Verify running job identities, provider readiness and bounded review loops.

Optional transcript logging remains under server control in both modes. Analysis
must distinguish observed elapsed time from measured tool/CPU time; incomplete
transcripts cannot establish productive-work percentages (#995).

Native receipt reconciliation also continues when the reviewer has no available
model provider and after the original native thread unloads. It reads retained
transcript evidence only, without loading/resuming a thread or starting another
turn. The bounded maintenance queue rotates across retained tasks so an
unreachable session cannot permanently starve other pending receipts.

Claude integration is tracked in #1011. The new internal Linux peer adapter is
qualified against an isolated Claude Code 2.1.337 process; native accept/hold/
refuse policy was exercised without using production credentials or jobs. It is
connected to administrator Settings/API enrollment, owner-scoped inventory/logs,
durable conversation-advice admission and reviewer receipt maintenance in merged
#1012. Actual isolated controller acceptance passed, including server restoration,
owner separation and Terminal-mode refusal. Conversation-scoped advice remains distinct from exact-turn task
steering and verified handoff. See [adapter scope](claude-native-coordination.md).

Native-only peer context is tracked in #1014. Its implementation selects explicit
administrator-pinned projects independently of broker members and exports bounded,
fresh native facts about enrolled retained tasks over existing owner grants and
pinned HTTPS. Coverage is explicitly incomplete; absent/failed/stale context grants
no placement or steering authority. See [context boundary](coordinator-native-peer-context.md).


Reviewer observation scheduling (#1016) addresses two concrete process defects:
large grids repeatedly selected their first panes, and native/log/repository
queries ran every 30 seconds even during the five-minute review cooldown. The
server now admits observation only when a review is allowed, restores private
per-source sampling positions after restart and reserves space across configured
native sources. Quota waits use the next recorded attempt expiry rather than an
extra hour after denial. Native receipt reconciliation and hardware sampling
remain independent of model admission. Omitted work is unknown; sampled logs and
native usage counters still cannot establish productive-work percentages.

The local work interface (#1019) removes automatic fleet polling duties from new
CLI/MCP guidance. Capability-bound local reads expose only exact retained custody
and inbox; explicit progress and message receipts reach the reviewer without
changing execution state. Legacy claim/reservation protections remain available
and enforced. See [local work interface](local-work-interface.md). This is the
reporting foundation; the separate assignment draft adds admission and local placement but has not completed fleet execution acceptance.

The toolbar’s **Hide reviewer** / **Show reviewer** control changes only this browser’s presentation. Its preference is retained for this server origin. Hiding removes the reviewer’s layout space so the terminal grid can expand; the mounted conversation, draft question, server audit, model connection, and steering permissions stay intact. Terminal mode has no reviewer toggle and continues to keep the coordinator inactive.

Assignment integration checkpoint (#1030, draft #1031): the local admission
ledger now has session-scoped CLI/MCP availability and receipt operations backed
by fresh authenticated native invocation evidence, including with transcript
recording paused. Replaced CLI conversations and broker runs cannot reuse old
worker receipts. The draft also has explicit owner intake, local reviewer
placement, native notification/readback and independently verified completion.
Remote transport, latest CLI qualification and real-agent execution acceptance
remain required before production rollout or the fleet acceptance boxes above
can be completed.

Native assignment completion checkpoint (#1030, draft #1031): offers and worker
receipts now bind an enrolled Codex goal, scope revision and daemon incarnation
in addition to the live CLI invocation. Metadata-only offers explain their
unqualified state and cannot admit execution. Deterministic completion maintenance
requires the same goal to be complete with a stopped turn and idle native thread;
it does not depend on model credentials or transcript logging. Installed Codex
0.174.0 passed isolated real-executable completion qualification and a separate
scoped MCP tool invocation/result qualification. Shared-TUI selected-thread
identity and real worker placement across the fleet remain unqualified; neither
transport test establishes fleet acceptance.

Local delivery checkpoint (#1030, draft #1031): the reviewer selects only bound
work/offer candidates. Native notifications retain immutable scope/input bytes,
use one deterministic request identity per assignment fence, and expose exact
input plus rationale in the audit pane. Pending admitted deliveries reconcile
without a model call; unchanged readback outcomes do not flood the audit.
Owner proposals and qualified worker offers wake observation without bypassing
the hourly model budget, avoiding the five-minute review/two-minute offer timing
mismatch. Notification ACK, worker ACK, start-once, result and native completion
remain distinct. These paths have isolated protocol/ledger coverage; real CLI,
peer, artifact and multi-host execution acceptance is still pending.

Scoped intake checkpoint (#1030, draft #1031): a local agent can request bounded
independent help for its own verified native goal through MCP or stdin JSON.
Parent, project, committed inputs and caller incarnation are server-derived;
workers and hosts are selected centrally. Intake is a proposal only, and retries
recheck capability, broker, goal and context. Local broker execution now shares
the stable node identity used by native goals, hardware and delivery checks.
The shared-daemon worker identity and peer execution acceptance gates remain open.

Native binding checkpoint (#1030, draft #1031): per-invocation public keys are
authenticated by the existing live wrapper challenge. A fixed read-only MCP tool
signs only native transport identity and a fresh nonce. The restricted owner
transport and real Codex 0.174 Unix-socket daemon pass two-registration,
reentrant challenge and credential teardown qualification. This identifies an
MCP conversation, never pane focus or execution permission. Broker/scoped worker
admission now consumes the signed proof, repeats live-source authentication and
checks native goal/privacy stability. Recorded targets are reused for placement
and pending delivery. Real shared-viewer/agent and peer execution acceptance are
still pending; see
[native worker binding](native-worker-binding.md).

### Bounded native evidence coverage

The reviewer evidence fix for #1039 shares its existing byte budget across
several recent native transcript records. Large text is explicitly excerpted
while preserving command identity, turn, status and exit code. Spare budget adds
older context from the same authorized page, up to 32 records. The sample reports
its input, omitted and truncated record counts and explicitly says the history
is incomplete. UTF-8 and JSON escaping count against the encoded byte limit.
This prevents one large early result from suppressing later failure evidence;
it does not expand native access, resume idle/paused goals, change task authority
or turn partial records into execution or wall-time accounting.

Production diagnosis separately distinguished an unloaded Codex conversation on
Madmax from an idle, advice-enabled Claude conversation on Meateater. Neither
was a missing LLM credential. Those states cannot receive native steering under
the current adapters. Their visible terminal text must not be treated as proof
that a native turn is active. Full process-flow RCCA and measured fleet speedup
remain required; model token/goal counters alone cannot establish work-versus-
communication percentages.

The current native item projection includes command output and exit status but
omits raw shell commands and per-command duration. Absence of SSH text in that
projection is therefore not evidence that work executed locally. Proxying and
wall-time analysis need authorized recordings or separately scoped execution
telemetry; incomplete output alone cannot supply those measurements.


Peer source outbox checkpoint (#1030, draft #1031): selecting a destination now
atomically retains its server ID, node/account/TLS pin, destination history epoch,
worker incarnation, offer revision and complete immutable work envelope before
network admission. Competing destinations cannot win the same unit. A fresh
original native parent and committed context are checked both at selection and
before an admission attempt; each attempt needs a new same-epoch absent readback.
Expiry, timeout, authorization loss and restart retain the selection. Destination
history loss freezes it. Schema 3 prevents older writers from erasing the outbox,
and later incoming peer admissions cannot downgrade that protection.

The source projection holds its local source-worktree occupancy while excluding
remote CPU, memory, disk and GPU needs from source hardware accounting. Generic
local delivery and native completion cannot consume that projection. Pinned HTTPS
status/admission transport performs the existing same-channel node/account proof
before bearer transmission, refuses plaintext and redirects, bounds request bytes
and accepts a fully JSON-escaped 8 KiB reported result within a 64 KiB response.
Current permission and retained identity are rechecked before applying readback.

Deterministic bounded maintenance reads selected peers' status without a model
call or active original goal. State and delivery evidence progress monotonically;
a worker report alone never proves stop. An authenticated destination completion
feeds the existing original-source result/decision and native-notification paths.
The reviewer audit exposes changes without putting worker-authored result text
into steering input. Frozen histories and revoked connections do not keep polling.
Tests exercise actual pinned TLS/account handshakes and the native protocol
fixture's one-notice path; controlled receipts do not establish real remote worker
execution. Model selection-to-outbox integration, admission orchestration,
purpose-bound destination native dispatch and real multi-host acceptance remain
required before this draft is ready for production deployment.


Incoming native delivery checkpoint (#1030, draft #1031): an already-admitted
peer unit now has a purpose-bound native notification path. Its explicit source
node/account grant, destination worker capability, signed invocation, original
local native goal and exact turn are rechecked before input. The project remains
pinned to the source; this path creates no local copy of the remote parent and
cannot acquire a generic local project steering lease. The worker still needs
its own unique local start-once receipt before execution.

Schema 4 retains private native dispatch and readback state. The one durable
prepared-to-uncertain transition permits the first send. Lost replies, process
restarts, empty readback pages and changed turns never permit another send.
Only a never-attempted intent can follow the next turn of the same active goal.
Historical acknowledgement can be recovered after that goal unloads without
requiring a running CLI, resuming a thread or accepting a replacement daemon.
Exact input and intent/outcome are visible in the independent reviewer pane.
Private pagination and native identities stay out of the peer receipt.

Tests use the signed worker challenge, real HTTPS admission and native protocol
fixture: exact acknowledgement, reply loss across database reopen, unloaded
readback, revocation during worker verification, changed goal, idle worker and
definite native refusal. They preserve the original terminal process and remote
authority, observe no terminal paste or native goal start/resume/replacement,
and distinguish a delivered notice from execution. Model selection-to-outbox
integration, source admission orchestration and real multi-host execution
acceptance remain required; this checkpoint does not claim production rollout.
