# Existing-work migration policy

Migration permissions belong to each authenticated WebMux owner on each server. Configure them in **Settings → Move existing work between hosts**. They are independent of the reviewer model connection, provider keys, operating mode and peer credentials. Only supported managed Codex execution on Linux is eligible. An ordinary terminal, missing process or disconnected session does not prove that work can move.

Sending, receiving and automatic steering are separate permissions, initially off. List approved peer IDs from Manage servers. Each peer also needs the separately authenticated migration grant and pinned node/account/TLS identity. Sending requires a validation policy matching the original task's exact scope. Automatic steering requires sending permission. Saving settings does not launch or migrate a job; Terminal mode keeps migration inactive.

## API

Administrator bearer authentication is required. These endpoints configure the authenticated account only; no owner override is accepted.

- `GET /api/coordinator/migration-policy` returns `allow_source`, `allow_receive`, `automatic`, `peers`, `validation_policies`, `revision`, `managed_linux_supported` and `path`.
- `PUT /api/coordinator/migration-policy` accepts the first six fields, including the revision from GET. A stale revision returns 409; reload before saving. Read-only metadata fields are omitted from PUT.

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

## Receiver worker setup

The optional `worker` object in the policy names receiver-local paths: `binary`, `binary_sha256`, `account_home`, `template_home`, `work_root`, and `runtime_root`. It can be edited under Receiver worker setup in the gear pane. The roots must already exist with protected ownership; the runtime root must be private. Select an official Codex binary and its actual executable SHA-256. The private template contains local `config.toml` and optionally `auth.json`. Authentication/config files must be owned by the service account, regular private files with a single link. Template history, goal stores and other sessions are excluded. Source authentication is never transferred to another host.

Preflight checks the configured executable/paths, Linux cgroup-v2 and user-manager availability and prepares a fresh native home under the receiver's work root. It retains a digest-bound context before source pause. This is configuration/capability preflight; it does not prove provider reachability, launch success, native readiness, source termination or execution custody. Native readiness is observed separately after verified source stop and capsule import. Existing private homes and partial preparations are reconciled without overwriting differing data.

## Migration intake

Authenticated administrator API:

- `POST /api/coordinator/migrations` accepts only `request_id`, `session_id` (the `codex:<native-thread-id>` reference), and `peer_id`. The source derives the original native task and requires an existing supervisor-backed managed ownership claim. A repeated request ID returns the retained proposal without another native probe.
- `GET /api/coordinator/migrations` returns this account's proposals and their original task/handoff state. It is readable while Terminal mode leaves execution inactive.
- `POST /api/coordinator/migrations/{id}/advance`, with `{}`, advances/reconciles the retained workflow. It cannot upload native stop/readiness/completion proof or select new paths, goals or commands.

A separate bounded maintenance loop advances proposals in Coordinator mode, independently of model calls and coordination-message IO. Sending remains subject to current administrator/owner, native enrollment, migration policy, peer/account/TLS route and scope-bound validation. Revocation invalidates in-flight guards. New source pauses first require successful receiver preflight. Custody changes, native activation and final result handling retain their own independently verified once journals.

This draft's automatic-permission flag is not yet wired to evaluator placement. Controlled already-running TWO-HOST native acceptance and the remaining integration are still required before production migration activation. Existing unmanaged coding CLIs cannot be adopted by supplying a PID or claiming a missing process has stopped. Shared/global native-daemon ownership, remote/service-manager escapes and repeated migrations remain unqualified. Local cgroup control covers local descendants; a peer lease is not evidence that external work stopped.
