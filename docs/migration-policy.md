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

This branch still requires production intake/driver integration and actual multi-host native acceptance before migration activation. Its configuration UI/API are not evidence that an existing unmanaged CLI can be adopted or moved.
