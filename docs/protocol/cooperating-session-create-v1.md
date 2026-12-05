# Independent native session creation

An explicitly enrolled Codex runtime can advertise `session.create`. The current
receiver requires both the grant's `session.create` scope and the operator's
`allow_create: true` in `codex-runtime.yaml`. `work_inbox` names an existing,
canonical, private application work root outside the WebMux credential home.
The operator provisions that directory with mode 0700. Callers supply no path,
command, model, sandbox, approval policy or credential override.

POST `/session-access/v1/runtimes/codex/sessions` accepts exactly:

```json
{
  "request_id": "owner-original-1",
  "target": {
    "authority_id": "webmux:authority",
    "host_id": "host",
    "runtime_id": "codex",
    "runtime_incarnation": "observed-generation",
    "owner": { "authority_id": "webmux:authority", "subject_id": "account:owner" }
  }
}
```

Use the exact authenticated runtime descriptor. The receiver checks the current
grant, runtime and private exclusions, durably reserves the original, allocates
one private child directory, and sends native `thread/start` with only `cwd`.
Directory identity remains pinned from allocation through dispatch. Creation
creates an empty thread; it sends no task, seed message, resume or model turn.
A subsequent explicit `session.message` uses the existing native queue and
native approval/question transport.

The 202 response contains `contract: cooperating-sessions/v1` and a `receipt`:
`request_id`, `operation: session.create`, original `target`, and `disposition`
(`admitted`, `rejected`, `uncertain`). A positively observed and currently visible
native creation includes the exact `id` and `native_acknowledged: true`.
Admission and creation do not establish task execution. A valid ACK can retain
its ID with uncertain durable settlement; it must not be repeated.

GET `/session-access/v1/runtimes/codex/creations/{request_id}` reads that original.
Duplicate POSTs and reads never invoke native creation. Changed content under an
original conflicts. Lost, malformed or unavailable replies remain uncertain;
there is no automatic retry, retargeting, alternate host or guessed catalog match.
Every ID publication applies current native private visibility to the original
ID and receiver-chosen directory. Publication loss returns a content-free
uncertain result, not a definitive claim that nothing was submitted.

The corresponding `/session-access/v1/peers/{peer}/runtimes/codex/...` routes
preserve the explicit destination and qualify original IDs across the hop.
Creation uses `session.create`; original readback uses `operation.read`. Existing
runtime audiences remain in force. Generic HTTP profiles and terminal runtimes
do not gain native creation from the new scope.

The native original journal remains schema 1. Known returned IDs are latched in
bounded process custody before fallible settlement and matched to the exact
valid durable reservation; contradictory evidence fails closed. Restart after a
failed settlement retains uncertainty, not an invented positive result. Receipt
publication requires current native visibility, and peer/client receipt reads
currently also require runtime discovery: native outages can make readback
unavailable without permitting any replay. Old runtimes preserve the opaque
native journal, but cannot execute this new endpoint. Bridge reference-record
rollback availability is documented by its owning client.
