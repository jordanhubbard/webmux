# Native Codex runtime delivery

This is implementation work for the accepted unified session inventory/control
scope (task_d1850a7d23ffcd23446cf87a1c004fa7). It does not implement the separately
requested active/idle observer enhancement.

## Metadata transport foundation

internal/codexruntime currently provides one bounded Unix WebSocket connection
to an operator-supplied local daemon socket. It supports initialization,
thread/list (10 records per native page, non-archived) and thread/read with includeTurns:false.
It never starts a daemon, resumes/attaches a thread, requests history, answers
approvals, starts a turn or reconnects/replays a request.

The normal daemon socket symlink is supported only through checked owned
directories and a resolved owned non-writable socket. Socket replacement or
identity loss invalidates the connection before the next request and after a
reply. Each RPC has a maximum five-second deadline, a one-MiB response bound,
a 32-notification bound and serialized access with cancellable admission.
Cancellation during a read closes the connection. Ambiguous JSON identities,
wrong response IDs, unsolicited server requests, oversized replies and invalid
Unicode fail closed. Native error text is not returned to consumers.

The typed projection retains Thread.id, creation time, cwd, name and
threadSource. Required native identity/privacy anchors cannot be synthesized
from missing fields. Thread.sessionId is not a conversation identity. Execution
status, terminal output and transcript/turn contents are not projected. Ignored
notifications provide no execution-state evidence.

## Qualification and remaining integration

At the first qualified boundary, 23 isolated Unix-socket fixture checks pass
with Go's race detector; go vet and Darwin arm64 test-binary compilation pass.
The fixture exercises actual HTTP WebSocket upgrades over owned Unix sockets.
It is not a real daemon, native Darwin execution, peer integration or phone
acceptance claim.

This package is not registered in the common API and receives no production
credentials or grants. Before advertising a Codex runtime, delivery still needs:

- Explicit receiving owner/OS-account binding, exact runtime audiences and native
  daemon incarnation, integrated with current common grant checks.
- Complete trusted application reservations, atomic private markers, legacy IDs,
  ephemeral/private exclusions and lexical/real workspace-root exclusions.
  Missing or ambiguous evidence must make the provider unavailable.
- Authenticated bounded pagination and fresh authority-qualified selections for
  exact Thread.id and creation/runtime incarnations.
- Typed native interaction admission that respects the daemon's actual writer
  ownership, durable original-operation receipts and uncertain-write fences.
  The current transport deliberately cannot send those operations.
- Disposable native fixtures and cross-host/physical-phone acceptance. No
  existing user's conversation is an integration-test target.

Use the established cooperating-sessions/v1 and original-operation conventions.
Do not add arbitrary RPC, URL/socket selection from callers or a phone-specific
endpoint. Keep each product independently usable. The execution-status proposal
remains a separate investigation and requires its own implementation authority.

## Explicit owner and private-catalog boundary

AuthorizedCatalog now requires an explicit receiving WebMux owner, the current
service OS UID and one to eight required application reservation producers.
The request must supply a fresh grant assertion. Foreign owners, a missing
assertion and revoked grants are rejected before native catalog reads.

Each producer must be an owned private regular file in protected directories,
with the expected application identity, codex catalog and complete reservation
document. Symlink files, unsafe modes, missing/incomplete/oversized documents
and ambiguous JSON make the catalog unavailable. Reads use no-follow,
nonblocking file opens and compare the opened file identity before decoding.

Inventory and individual metadata reads exclude native private markers of every
version, ephemeral contexts, all producers' legacy IDs, lexical private roots
and resolved private roots. Resolution failure is unavailable. Explicit native
threadSource:null is a supported legacy value, and still requires complete
producer exclusions; absent identity/privacy anchors remain invalid.
A producer content revision and fresh grant/socket checks fence each result.
Changing a producer or revoking a grant while the daemon reply is pending
withholds the reply. Caller mutation cannot change the enrolled producer list.

The qualified source passes 166 combined transport/catalog/common-protocol
race checks, with one gated native probe skipped in the ordinary fixture run.
go vet and Darwin arm64 test-binary compilation pass. The separately opted-in
read-only probe initializes the actual owned Madmax daemon and reads one
ten-record metadata page, without emitting native records or execution status.

During qualification a 100-record native page exceeded five seconds in both
the new Go transport and the existing Node client. A one-record diagnostic
returned in six milliseconds; the bounded ten-record native probe passed.
These are observations, not a full performance diagnosis. Native pages now
contain at most ten records and retain continuation rather than extending the
deadline or silently truncating inventory.

This is still not common API registration, production enrollment, a complete
live owner/private-catalog acceptance check or native interaction delivery.
The explicit owner/private boundary is implemented; HTTP configuration and
lifecycle, authenticated cursors/selections, supported native writer/control
admission, peer fixtures and physical acceptance remain unfinished. The
execution-status observer remains proposal-only.
