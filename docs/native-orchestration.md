# Native orchestration coverage

WebMux owns terminal lifecycle and provides a built-in advisory coordination
ledger. It needs no external orchestration installation, launcher, dashboard,
provider selector or adapter. This assessment accompanies
[#988](https://github.com/jordanhubbard/webmux/issues/988); outstanding native
requirements are tracked in [#989](https://github.com/jordanhubbard/webmux/issues/989).

## What this cleanup removes

The current-tree audit covers tracked path names and file content, including
hidden build/workflow files, dependency manifests and decompressed gzip evidence.
Runtime launchers, routes, adapters and installation targets had already been
removed. The remaining changes are:

| Removed reference | Native goal and disposition |
| --- | --- |
| Obsolete changelog entry naming removed integrations | Current setup and lifecycle guidance use native terminals and the built-in coordination contract. Historical release text remains in Git history. |
| 32 retired integration branch names in the historical source-custody inventory | Source custody is preserved by original object IDs and the original immutable blob. The current document explicitly labels its edited projection; historical totals are not presented as a new audit. No runtime behavior depends on branch labels. |
| A retired executable in the overlapping-window browser fixture | Replace it with an inert unsupported dashboard fixture. The regression still requires a disconnected attachment at the live terminal's cell, verifies actual hit-testing and PTY input, and asserts no attachment-preview request. No external executable is needed or launched. |

No additional runtime implementation needed deleting. In particular, generic
unknown-field quarantine, native tmux destination review and unsupported-config
migration are safety boundaries, not external orchestration adapters. They stay:
removing them could convert an old attachment into an unintended shell launch,
expose private saved metadata, or attach to a changed native process. The
[session architecture](coordination-architecture.md) and
[recovery contract](session-recovery.md) describe these boundaries.

## Essential goals and native replacements

The table identifies implementations and existing controls, not blanket acceptance
of every agent, operating system, installed fleet state or host-reboot workflow.
Paths below are relative to the repository root.

| Essential goal | Native implementation and controls | Limits and remaining acceptance |
| --- | --- | --- |
| Start, view, reconnect and close an interactive coding session | Ordinary PTY/SSH/mosh sessions, native tmux lifecycle and explicit original-process ownership in `webmux/server/internal/session/`. `local_lifecycle.go`, `broker.go` and `agents.go` serve native sessions; browser viewer reconnection preserves a connected provider. | An inventory entry or reattached viewer does not start or resume a coding task. Reopening from Coordination changes visibility only. |
| Show sessions and projects without a separate dashboard | `webmux/server/internal/httpapi/coordination_inventory.go` and `webmux/frontend/src/components/CoordinationDialog.tsx` provide the owner-scoped Coordination view. `TestCoordinationInventoryKeepsNativeSessionsAndRejectsUnsupportedProviders` checks inventory and admission. | Saved labels group presentation; they are not verified project authority. Unknown attachment metadata remains excluded from ordinary launch authority. |
| Establish which execution host/project an agent belongs to | `webmux/server/internal/coordination/repository.go` verifies Git identity; broker observations, scoped capabilities and authenticated SSH recovery RPCs supply execution-host context. `repository_test.go`, session `coordination_test.go` and HTTP `session_coordination_remote_test.go` exercise these boundaries. | Controller-local paths, display names and mDNS discovery do not establish a remote project or authorize work. Actual managed/SSH agent adoption has separate qualification requirements. |
| Describe current work and detect duplicate edits | The durable `work`, `claim` and `release-claim` operations in `webmux/server/internal/coordination/operations.go` record task descriptions and leased task/branch/file/directory claims. `TestClaimsNotifyOverlapWithoutPretendingToLockFiles` and `peer_claims_test.go` cover local and authorized peer conflict notices. | Claims are advisory. They do not lock files, enforce roadmap dependencies, admit a shared execution attempt or prove that an agent honored a conflict. |
| Exchange messages and hand work to another session | Durable inbox/outbox, stable request IDs and explicit delivered/acknowledged/completed states live in `operations.go` and `remote.go`; `coordination_test.go` and `remote_test.go` cover lost replies, restart and receipt ordering. Native CLI/MCP and the owner-authorized message endpoint expose these operations. | Reading is not acknowledgment. Admitting a handoff is not accepted execution, code review, publication or completion of the underlying task. No messages are typed into terminal input. |
| Avoid concurrent heavy jobs and schedule waiting participants fairly | Fenced, expiring reservations in `shared_reservations.go` and FIFO admission in `worker_queue.go` support reserve/renew/release and enqueue/acquire/inspect/cancel. `TestWorkerReservationsAreExclusiveFencedAndIdempotent` and `worker_queue_test.go` cover contention, restart, cancellation, expiry and remote/local admission. | The resource is the node's heavy-worker slot. A ticket does not launch a job. Participating workers must honor the current fence and lease; this is not a dependency or priority scheduler. |
| Coordinate across fleet members | Explicit HTTPS federation grants control project snapshots, messages, claims and shared reservations. `peer_claims_test.go`, `shared_reservations_test.go`, `remote_test.go` and HTTP federation controls check isolation, revocation and uncertain outcomes. | Discovery alone grants nothing. Unreachable peers produce incomplete context, not an empty project or permission to duplicate work. |
| Let native agents participate without another manager | `webmux coordinate guide/view/act/mcp` and qualified native aliases expose session-scoped tools. See [the native startup contract](session-coordination.md#native-agent-startup-and-mcp) and its version/policy-specific real-agent receipts. | Existing agents do not automatically gain a new MCP connection. Native approval, sandbox and explicit tool policy remain authoritative. Successful tool provisioning is not successful adoption. |
| Recover state without replaying the wrong task | Native recovery retains transcripts, process identities, task checkpoints and explicit continuation boundaries. `saved_fields_test.go`, `external_tmux_test.go`, `recovery_test.go` and `task_recovery_test.go` cover quarantine, reviewed attachment and bounded recovery. | History recovery, service restart and actual host-reboot task resurrection are different requirements. Full unfinished-task resurrection remains open in [#895](https://github.com/jordanhubbard/webmux/issues/895); completed tasks must remain idle and uncertain outcomes must not be replayed blindly. |
| Share canonical execution authority with MAC-connected projects | [The project coordination contract](mac-project-coordination.md) specifies project/task/attempt/worker/session joins and one execution authority per verified project. | Authenticated projection, admission, roadmap/dependency ordering, review and publication still require [#664](https://github.com/jordanhubbard/webmux/issues/664), [#682](https://github.com/jordanhubbard/webmux/issues/682) and [#848](https://github.com/jordanhubbard/webmux/issues/848). Local advisory claims are not a substitute; preserve existing authority holds. |

## Qualification ledger

[`native-orchestration-ledger.json`](native-orchestration-ledger.json) is the
machine-checked form of the table above. It lists each essential workflow with
the exact native Go tests that qualify it, and each unsupported requirement with
its tracking issue, its responsible authority and the refusal or uncertainty
behavior users see. To produce an exact-source receipt, run:

```bash
python3 scripts/qualify-native-orchestration.py --output receipt.json
```

The runner executes every listed test with `-race -count=1` and records the
source HEAD, whether the tree was clean, the Go version and each test's outcome.
A skipped, missing or failed test leaves its workflow `not-qualified` and makes
the command exit non-zero. Gaps are copied into the receipt unchanged.

The receipt records `realAgentAdoption: false`. These are native tests, not
real-agent runs. `tests/test_native_orchestration_ledger.py` checks that every
named test exists and that every gap keeps an owner, behavior and tracking.
Qualified receipts are in
[`validation/native-orchestration-989-2026-12-16/`](validation/native-orchestration-989-2026-12-16/).

| Workflow ID | Qualified at source by native tests |
| --- | --- |
| `session-lifecycle` | Local stop persistence, uncertainty and lifecycle ownership |
| `owner-scoped-inventory` | Coordination inventory admission |
| `execution-host-project-binding` | Git identity refusal and remote project expiry/isolation |
| `task-descriptions-advisory-claims` | Advisory overlap notices, peer expiry, released-claim refusal |
| `handoff-receipt-states` | Receipt ordering, lost replies and refusals |
| `heavy-worker-admission` | Fenced reservations and FIFO queue restart/cancellation |
| `authorized-federation` | Directory authentication and scoped peer denials |
| `native-agent-tools` | MCP local routes and admission semantics |
| `bounded-task-recovery` | Checkpoint fencing, no retry of uncertain actions, completed tasks stay idle |
| `safe-persisted-state` | Default-provider migration and private unknown fields |

| Gap ID | Tracking | Responsible authority | Current behavior |
| --- | --- | --- | --- |
| `host-reboot-task-recovery` | #895 | Native recovery on the rebooted host | Restart or surviving tmux is not reported as reboot recovery; uncertain actions are not retried |
| `mac-authenticated-joins` | #664, #682, #848 | Host-local MAC service / MAC execution authority | Discovery or registration grants nothing; existing holds stay |
| `handoff-execution-publication` | #989 | Receiver's approval policy and the repository's review policy | Receipts are only message receipts; no dispatcher or dependency scheduler |
| `decision-review-aggregation` | #989 | Product decision | Unsupported |
| `full-text-shared-recall` | #989 | Product decision | Unsupported |
| `semantic-busy-typing-guards` | #989 | Product decision | Unsupported; coordination never types into terminals |
| `attention-escalation` | #989 | Product decision | Unsupported |
| `standing-orders` | #989 | Product decision | Unsupported |
| `normalized-cost-telemetry` | #989 | Product decision | Unsupported |
| `automatic-completion-propagation` | #989 | Product decision; ordering belongs to MAC (#664) | Unsupported; a completed receipt unblocks nothing |
| `native-agent-adoption-matrix` | #989 | Each agent's native policy | Prior receipts remain scoped; tool provisioning is not adoption |

## Other retained product goals

The removed integrations' earlier review also raised automatic completion
propagation, shared decision/review aggregation, full-text recall, busy/typing
guards, an attention queue, standing orders, normalized cost telemetry and
handoff sentinels. These are product requirements to assess individually, not
features supplied merely by deleting an adapter. Current receipt states,
transcripts, presence and FIFO admission cover only parts of those goals.
[#989](https://github.com/jordanhubbard/webmux/issues/989) keeps those gaps visible
alongside real-agent/platform and task-recovery acceptance. This cleanup does not
claim a native autonomous dispatcher, dependency scheduler or billing system.

## Safe persisted-state policy

An unsupported saved session is not migrated into an ordinary command merely
because its old launcher is absent. Unknown fields remain private, ineligible for
ordinary automatic launch and separate from verified coordination membership.
An owner can remove an obsolete saved window without affecting other native
sessions. Native tmux attachment requires a current destination review.

Saved coordination preferences normalize to WebMux as the sole launch provider
and an empty external-provider list. Runtime updates reject unsupported choices.
`TestCoordinationDefaultMigrationAndValidation` and
`TestUnknownSavedFieldsStayPrivateAndCannotBecomeOrdinaryLaunches` retain those
controls. These generic guards support safe upgrades from any unknown schema;
they do not enable or install an external orchestration system.

For operational commands, scoped authorization, retries and native qualification
boundaries, use [the session coordination contract](session-coordination.md).
