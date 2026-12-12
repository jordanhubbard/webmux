# Existing-work migration policy

Migration permissions belong to each authenticated WebMux owner on each server. Configure them in **Settings → Move existing work between hosts**. They are independent of the reviewer model connection, provider keys, operating mode and peer credentials. Only supported managed Codex execution on Linux is eligible. An ordinary terminal, missing process or disconnected session does not prove that work can move.

Sending, receiving and automatic steering are separate permissions, initially off. List approved peer IDs from Manage servers. Each peer also needs the separately authenticated migration grant and pinned node/account/TLS identity. Sending requires a validation policy matching the original task's exact scope. Automatic steering requires sending permission. Enabling automatic migration permits the reviewer to enqueue eligible moves during later reviews; the separate driver preflights and advances them. Terminal mode keeps migration inactive.

## API

Administrator bearer authentication is required. These endpoints configure the authenticated account only; no owner override is accepted.

- `GET /api/coordinator/migration-policy` returns `allow_source`, `allow_receive`, `automatic`, `peers`, optional `worker`, `validation_policies`, `revision`, `managed_linux_supported` and `path`.
- `PUT /api/coordinator/migration-policy` accepts the editable policy fields and the revision from GET. A stale revision returns 409; reload before saving. Read-only metadata fields are omitted from PUT.

A disabled policy can be saved as:

```json
{
  "allow_source": false,
  "allow_receive": false,
  "automatic": false,
  "peers": [],
  "validation_policies": [],
  "revision": "COPY_THE_CURRENT_REVISION_FROM_GET"
}
```

Each validation policy has contract `webmux-handoff-validation-policy/v1`, an exact `scope_sha256`, `timeout_seconds` (1–600), and `checks`. Every check has a `command` argv array whose first element is an absolute Linux executable path, plus that executable's `binary_sha256`. Commands execute as the service account in an independently imported completed result, after verified coding-worker termination. Select commands according to the original task's required validation; the completing coding agent cannot supply acceptance proof.

The private file is `config/handoff.yaml`. API updates atomically retain validation policies by their digests before they can be bound to a task. Editing or deleting a current policy preserves the exact historical policy for in-flight acceptance. Keep retained validation history when editing the file directly. Corrupt or unknown policy data fails closed; current job execution and terminal services do not become stopped merely because policy is unavailable.

## Local managed worker setup

The optional `worker` object in the policy names host-local paths: `binary`, `binary_sha256`, `account_home`, `template_home`, `work_root`, and `runtime_root`. It can be edited under Local managed worker setup in the gear pane. The roots must already exist with protected ownership; the runtime root must be private. Select an official Codex binary and its actual executable SHA-256. The private template contains local `config.toml` and optionally `auth.json`. Authentication/config files must be owned by the service account, regular private files with a single link. Template history, goal stores and other sessions are excluded. Source authentication is never transferred to another host.

Preflight checks the configured executable/paths, Linux cgroup-v2 and user-manager availability and prepares a fresh native home under the receiver's work root. It retains a digest-bound context before source pause. This is configuration/capability preflight; it does not prove provider reachability, launch success, native readiness, source termination or execution custody. Native readiness is observed separately after verified source stop and capsule import. Existing private homes and partial preparations are reconciled without overwriting differing data.

## Migration intake

Authenticated administrator API:

- `POST /api/coordinator/migrations` accepts only `request_id`, `session_id` (the `codex:<native-thread-id>` reference), and `peer_id`. The source derives the original native task and requires an existing supervisor-backed managed ownership claim. A repeated request ID returns the retained proposal without another native probe.
- `GET /api/coordinator/migrations` returns this account's proposals and their original task/handoff state. It is readable while Terminal mode leaves execution inactive.
- `POST /api/coordinator/migrations/{id}/advance`, with `{}`, advances/reconciles the retained workflow. It cannot upload native stop/readiness/completion proof or select new paths, goals or commands.

A separate bounded maintenance loop advances proposals in Coordinator mode, independently of model calls and coordination-message IO. Sending remains subject to current administrator/owner, native enrollment, migration policy, peer/account/TLS route and scope-bound validation. Revocation invalidates in-flight guards. New source pauses first require successful receiver preflight. Custody changes, native activation and final result handling retain their own independently verified once journals.

## Evaluator placement

With source and automatic permissions enabled, the reviewer can select `migrate_work` only for a server-authored `migration-placement` observation. This action retains a proposal for the existing original task; it cannot send advice as a substitute for migration, create independent replacement work, choose new commands or supply native lifecycle proof. The audit records the exact bound proposal input and the model's rationale before dispatch, followed by its receipt. Model questions remain explanatory and do not change these permissions.

Candidates require a currently visible, supervisor-owned native Codex goal, a matching saved scope validation policy, a current approved pinned peer, an unchanged peer authorization generation, and fresh known comparable Linux/architecture hardware. The opportunity filter currently selects CPU pressure (source at least 80%, destination at most 50%, destination with at least as many logical CPUs) or memory pressure (source under 20% available, destination over 40% and more than twice the source's available bytes). The model must still consider checkpoint cost and original platform constraints. These observations do not reserve CPU/memory, prove provider health, establish GPU suitability, or measure the receiver's configured work filesystem. All bindings and current hardware/policy are checked again before proposal; the driver performs receiver preflight before source pause.

Selection rotates over at most two eligible claims within the current visible native review window, under a shared three-second probe budget. It does not independently scan a large claim list in a rotation that might take days to intersect the visible window. Sampling timestamps do not create new proposal identities. Already-retained plans are omitted from new migration suggestions; deterministic maintenance advances them without additional model calls.

An otherwise empty receiver can advertise `migration_receiver_configured` and read-only hardware through its project summary only with Coordinator mode, Linux managed-profile version 3, local receiver worker settings, reciprocal scoped handoff permission, owner peer approval, and an explicit project authority pin selecting that source. An unrelated project or terminal-only grant receives no such idle-host hardware. The flag describes configured intake, not native readiness or capacity admission.

Actual already-running TWO-HOST migration, server-instance restarts, lost receiver replies, abrupt managed-source controller death and abrupt prepared-receiver controller death are qualified. See `docs/validation/handoff-process-crash-2026-12-08`. OS reboot and other failure boundaries are not implied by those results. Existing unmanaged coding CLIs cannot be adopted by supplying a PID or claiming a missing process has stopped. Shared/global native-daemon ownership, remote/service-manager escapes and repeated migrations remain unqualified. Local cgroup control covers local descendants; a peer lease is not evidence that external work stopped.

## Starting an eligible new source job

`POST /api/coordinator/managed-sessions` is an administrator-only Coordinator API for a **new user-requested job**. It requires version-3 managed Linux enrollment and saved local worker setup. It does not adopt an existing unmanaged session or turn an independent new job into a migration.

```json
{
  "request_id": "my-stable-request-001",
  "source_directory": "/home/example/Src/project",
  "goal": "Implement the requested project change and run its required checks",
  "token_budget": 100000
}
```

The token budget is optional and must be positive when supplied. The goal is required, limited to 4,000 bytes and remains the exact user objective. The server captures the repository commit, creates a private independent checkout under its configured work root and uses only the local provider template. Dirty and untracked files in the selected original checkout are neither changed nor copied into this new job. Existing project authority is respected; an authority pinned elsewhere prevents creation. A previously unknown project is explicitly pinned locally by this administrator request.

The journal records admission before launch. The official native worker creates the user goal paused, registers its owned conversation, then performs one initial resume. Goal materialization precedes binding the stable native thread metadata. No model, approval or sandbox override is supplied. Provider authentication remains local. Git cloning strips inherited Git configuration environment variables, disables hooks and global/system configuration, uses no shell and sanitizes origin credentials.

An identical request ID returns the retained outcome; changing its input returns 409. An uncertain result consumes that request rather than launching again. `GET /api/coordinator/managed-sessions/{request_id}` reads retained status after restart without launching work. The response includes official CLI attachment arguments only while the exact retained worker passes live kernel/executable ownership checks and its input is unfenced. Terminal mode retains status without attachment. Settings → Move existing work between hosts → Start or inspect a managed job starts the same explicit request and checks retained status. The tab stores only the request ID, excluding goal/path text. After sending creation it offers status reads rather than repeating the launch. Using a different request clears the form without affecting existing work. Starting is disabled without Coordinator mode, Linux support and saved worker setup; status remains readable. The **Open in session grid** button attaches the official TUI to that existing job, reusing and revealing its pane. After a server restart, click **Recover** to reconnect the view to its managed job. Saved argv never authorizes automatic launch. Live native ownership and the supervisor input route must still verify.

## Early workspace eligibility

Before offering or proposing a move, and again before a source pause, metadata preflight rejects unsupported workspace entries and current file/total-byte/entry limits. This includes ignored/untracked files, links, special files, conflicting case-folded paths, privilege bits, linked Git metadata and external object stores. Preflight reads metadata only, is context-bounded and creates no checkpoint or lease. The final frozen capture repeats checks and hashes contents. A live job can change its files after preflight; rollout/accounting and capsule framing also consume space, so early workspace acceptance cannot guarantee a later capture succeeds.

## Live managed-worker activity

Bounded native activity subscriptions listen to both the account daemon and independently owned managed peers. Registration and read-only reattachment refresh the subscribed channels; registry shutdown and request cancellation release the subscription. Hints contain no session identifiers or text, and only matching owner/profile worker channels are consumed. Closed channels are disabled rather than repeatedly triggering samples. Every wake still reads a fresh authorized activity snapshot; hints never grant input or execution authority. The existing two-second resync remains a fallback for lost or omitted notifications.

## Managed input fence

New supervised workers expose a separate local input socket for interactive clients. The source creation API's attachment arguments refer to this socket, never its native controller endpoint. The persistent supervisor owns the socket independently of the HTTP server. It requires the service OS UID, uses a private directory/socket and checks that the upstream peer belongs to the original worker cgroup. Long native listener symlinks resolve to their protected short socket before connection. No network fallback, bearer forwarding, inference or request replay occurs.

Before native pause, the supervisor binds the input fence to the same immutable handoff/task/scope/incarnation/fence used by capture. Fence intent is persisted before acknowledgement. Admission stops, outstanding client requests wait for native replies, and submitted approval responses wait for native `serverRequest/resolved` notifications. Only a positive drain permits freeze. Connections close after drain; later connections and input are refused. A lost possibly mutating response stays uncertain; losing a browser, native socket or client process does not manufacture acknowledgement. Explicitly read-only abandoned requests do not invent mutation uncertainty. The completed-result path also fences input and rechecks native completion/scope after draining before it freezes result files.

The short viewer socket lives in an owner-private temporary directory retained by the launch record. This directory contains no native configuration, authentication, conversation history or work files. Graceful supervisor retirement removes it. Controller authentication still uses its separate private bearer capability plus same-UID transport. The viewer socket itself uses local OS access, not an HTTP session token; remote callers need authorized host access such as SSH, or a separately authenticated WebMux surface. The browser deployment's HTTP/TLS security remains a separate configuration concern. Same-UID host code remains within the existing trust boundary.

An earlier unproxied worker cannot expose interactive arguments through this API or enter a new handoff through the production source preflight. It is not silently upgraded or relaunched. This input receipt proves the native protocol boundary, not termination of arbitrary work launched outside the owned worker. Official CLI interactive attachment and checked pane recovery are qualified through the production broker on Linux; see `docs/validation/handoff-managed-pane-2026-12-08`. Source handoff and destination finalization retire the corresponding TUI clients while retaining pane/log history. Direct unmanaged/background/SSH execution remains outside migration eligibility.

### Execution and reviewer fences

`TaskHandoff.Fence` is the immutable generation of the admitted move. Source stop receipts, destination supervision, capsules and final acceptance use it. `CoordinatorTask.Fence` controls reviewer leases and may advance after the continuation is verified running. Retained receiver snapshots reject control-fence rollback. A reviewer generation cannot authorize another migration start or change the original task or scope. Remote steering now uses this separation; see `docs/validation/handoff-continuation-steering-2026-12-08` for current qualification scope.

### Reviewing work after a move

The receiving server reviews the local admitted continuation, while its original server retains task authority. A steering request obtains an original-authority reviewer lease and a one-attempt dispatch bound to independently pulled native goal/turn evidence. The receiving server records its attempt before sending through the official native adapter. An uncertain send is reconciled by native outcome/history, never replayed. The original task ID, required validation and cumulative accounting survive steering and later completion.

Both servers require Coordinator mode, their current source/receive policy and the separately scoped migration peer grant over pinned HTTPS. Native message permission is also required on the execution host. Paused-goal resumption additionally requires the explicit resume setting on both servers and the exact observed paused goal. Public API callers cannot provide native identity, receipt or launch proof. The private peer protocol is not an account-bearer execution API. Terminal mode remains inert.

A changed/unavailable grant, policy, native worker or authority leaves input unattempted or retained as uncertain; it cannot select a replacement worker. Original-authority receipt maintenance continues without LLM credentials. Qualification includes actual physical two-host native steering, owner-paused goal resumption, and steering after Server-instance restart with a lost preparation reply; see `docs/validation/handoff-twohost-steering-2026-12-08`. Abrupt managed-source and prepared-receiver controller recovery are separately qualified in `docs/validation/handoff-process-crash-2026-12-08`; OS reboot and other failure boundaries remain separate.
