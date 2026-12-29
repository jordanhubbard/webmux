# Managed Codex review after losing its supervisor (#1510)

## Production state (Meateater, #1427)

Two registered managed Codex panes were left disconnected. Their independently
supervised app-servers had disappeared. The native journals were retained, but
the provider sockets and host recovery-cache records were gone. One journal ends
with `task_complete` and the other with `turn_aborted`. Neither has a signed
checkpoint.

## Gap

`replaceIdleManagedWorker` required one of two proofs of loss. Either the
supervisor came from a previous boot (`PreviousBoot`), or the original supervisor
was still live and attested the exit (`VerifyWorkerExit`). On the same boot with
the supervisor gone, neither proof was available. Reconnect returned 503
permanently, even though the original journal and registration were intact.

## Change

`workersupervisor.VerifyLostWorker` is the same-boot fallback. It applies only
when `VerifyWorkerExit` fails. It accepts only when every one of these holds:

- The retained `launch.json` matches the exact spec and executable pin.
  `state.json` records the claim's domain as `running`, with no handoff
  binding, no input fence and no stop receipt. Supervisor intent is persisted
  before any freeze, fence or stop, so this proves no handoff began.
- The boot ID equals the domain's boot.
- No listener answers the supervisor's abstract socket, the native app-server
  socket or the input-proxy socket. Only ECONNREFUSED and ENOENT count as
  absent. Endpoint reuse or an unreadable endpoint refuses.
- The supervisor unit is collected, or stopped with no control group.
- The worker unit is collected or stopped with no group. Or it is the original
  invocation, exited, with an unpopulated cgroup. A different invocation under
  the same unit name refuses.
- The exact app-server PID and start time are absent.

The existing guards are unchanged and still apply: owner policy and profile
revision, repository verification, `CodexManagedGoalPreventsReopen`, the
idempotent admission ledger and `ReplaceIdleManagedExecution`. The guard
re-runs the same loss proof before publication. Completed and aborted turns
reopen idle. Active or queued work still refuses, and nothing is continued
without the #895 signed checkpoint.

## Qualification on a real user systemd manager (codex-cli 0.174.0)

The `TestManagedReviewAcrossLinuxReboot` phases ran against a single boot:

1. `seed`, then SIGKILL the supervisor and worker units, then
   `lost-supervisor` with `WEBMUX_MANAGED_REVIEW_MISSING=1`. With the journal
   moved away, reconnect refused. Pane, claim and model were unchanged, and the
   provisional review worker was stopped.
2. A fresh `seed`, then SIGKILL both units, then `lost-supervisor`. The test
   passed: the same pane and thread, one replacement claim on the same boot,
   original custody kept as predecessor, and zero inference requests.
3. A fresh `seed`, then SIGKILL only the supervisor, then `lost-supervisor`.
   Reconnect returned 503. No `review-*` directory was created, and the original
   worker unit stayed active.

## Follow-up

After a refused attempt, the discarded `review-<revision>` directory stays in
place. A later `os.Mkdir` then fails for the same claim revision, so recovery
stays blocked even after the journal is restored.
