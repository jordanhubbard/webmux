# One accepted result closes the original task

The #1049 backend now separates native completion, stopped/sealed result and
independent acceptance. It retains the same original task ID and Spec throughout.
A native complete declaration, quiet logs, worker report or missing PID cannot
alone close that task.

The destination finalizer obtains fresh exact goal/incarnation/scope/budget and
managed-background observations. After positive native completion and idle state,
it freezes its original dedicated execution domain, captures the final workspace,
selected rollout and cumulative accounting, seals them through the independent
supervisor, and obtains a verified frozen stop receipt. Its private synced result
record allows restart/lost-reply reconciliation without rerunning coding work.
The source authority checks the admitted continuation, original custody/fence,
accounting totals and destination stop identity before retaining `result-ready`.
Native completion can reconcile even if its start acknowledgement was lost.

Final capsules explicitly carry `purpose: result` with actual complete goal
status. They are refused by native continuation preparation and accounting-next
paths. Normal handoff capsules still require paused current goals. No fictitious
paused status is substituted for a completed goal, and completed results cannot
silently become new work.

The owner-selected acceptance policy is fixed at the original handoff boundary,
without changing the original task Spec. It binds the original scope and exact
validation argv, binary checksums and bounded runtime. Validation runs on a
separately imported, fully checked result AFTER the coding domain has stopped.
It gets a private HOME/TMPDIR and bounded output; service credentials are not
forwarded through its environment. Command exits/output hashes and the exact
policy/result/scope are retained in a synced receipt. Unknown attempts are not
silently rerun. A successful saved receipt reconciles a lost reply without
executing commands again; changed policy, executable, workspace or authority
cannot produce acceptance. These are owner-configured validation commands, not
an OS isolation boundary for adversarial same-account code.

Only the trusted validation adapter may submit the exact acceptance receipt for
the pinned policy/result. Acceptance is a once transaction on the ORIGINAL task.
Replaying lost result/acceptance replies returns retained state; another accepted
result cannot replace the first. The ledger preserves original scope, native
lineage, source and destination stop evidence and cumulative token/time usage.
Failed validation leaves the original task unaccepted. Production policy and its
repair/retry workflow still need integration; no new universal release gate is
introduced here.

## Actual native qualification

Official unmodified Codex 0.174.0 passes the complete local lifecycle fixture on
Meateater. A synthetic local provider gives the source nonzero native usage and
partial assistant history before its active turn is checkpointed and stopped.
The destination restores that context and remaining budget, waits for durable
original-task custody/start permission, and executes native `exec_command` file
work followed by native goal completion. This uses the official goal tool, not a
WebMux goal-completion editor; see the pinned [native goal tool definitions](https://github.com/openai/codex/blob/2d42293d1d32079068f1e4ed8aa70fdbf146ec01/codex-rs/ext/goal/src/spec.rs#L55).

The finalizer seals the actual completed workspace and verifies destination
termination. An independently configured Python check verifies required output
and preservation of unfinished source content from an imported final capsule.
Result/validation replies are reconciled after reopening the ledger/observer,
then one accepted result closes the unchanged original task. Source progress
remains intact, only one task exists, and usage includes source plus destination.
The fixture uses two native services on ONE physical host, no production
credentials, no existing user session and no external model inference. Its
intermediate destination-stage log is shared with the earlier fixture; the
completion variant additionally asserts and reports final accepted completion.

Validation fault tests pass on Meateater: nonzero command exit, changed policy,
changed binary digest, redirected worktree, unknown prior attempt and revoked
permission all refuse acceptance. A successful validation command runs only once
across reply reconciliation. Actual Linux AMD64 race tests for validation and
handoff/result transactions pass on Madmax with pinned Go 1.27.4. Development-host
checkpoint/continuation/result and handoff race tests, Linux vet and Windows
AMD64 coordination compilation pass. Hashes and qualification boundaries are in
receipt.json. These scoped tests are not additional universal release gates.

## Remaining integration

This completes the one-host native original-task result lifecycle, not the full
#1049 acceptance. Production remains disabled/undeployed. Still required are the
destination reservation/journal/original-task alias and routing publication,
authenticated peer checkpoint/authority/result transport, interactive input
fences/source-pane retirement and recovery, activity fan-in, linked-worktree
portability, persistent policy/UI/API and evaluator integration, and actual
multi-host failure/restart/no-overlap acceptance before merge/release/rollout.
Legacy/shared native daemons and remote/service-manager work still need explicit
eligibility and qualification. Production migration is already approved.
