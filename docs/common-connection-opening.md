# Common connection opening and original native admission

Status: native admission, typed opening and original receipt routes are implemented
in source, including fixed-origin provider and one-hop peer forwarding. Client
consent, actual SSH authentication and fleet/phone acceptance remain work. No
runtime or credential grant is deployed by this source increment.

## Common API direction

Keep saved resources in the general runtime contract. Opening is an explicit
connection.open operation against an exact cooperating-resource/v1 connection
selection, not an iPhone-only saved-SSH API. Reuse the runtime peer routing,
owner mapping, exact audiences, fixed origins and both-hop grants.

The bounded typed operation includes request_id, selection, an explicit
credential choice, and native options. Credential choices distinguish the
configured default, an exact credential-reference selection, and explicit
native authentication defaults. Native options initially permit terminal size;
unknown options and arbitrary commands, paths, passwords, URLs or RPC methods
are rejected. Defaults and chosen references remain bound to the same fresh
catalog snapshot and exact native owner/runtime. The normal phone confirmation
must show the destination and credential choice before admission.

Use the existing original-operation receipt route with a typed session/resource
selection discriminator. Add explicit general operation.read authority where
needed; existing session.read access remains limited to its session receipt
semantics. A connection-only grant must not need unrelated session control.
No old grant gains connection.open or credential access automatically. Shared
client conventions must work independently in WebMux, MAC and Omni.

Resource selections must be checked against fresh native metadata before
admission and again at first launch. Private key paths are captured on the
receiving host, never returned or accepted from the network. A successful
admission means a logical native session was created; it does not establish
SSH authentication, a running Codex turn, worker consumption or task completion.

## Implemented native foundation

The storage layer now reserves the original operation before a native effect.
Initialization belongs to explicit administrator grant enrollment through the
existing server-directory configuration route. The first explicitly supplied
connection.open scope initializes the private journal; existing opening grants
require its current identity. Invalid grants and runtime client credentials cannot
enroll it. Ordinary mutation and receipt requests never initialize missing authority. Its private required marker is
outside the replaceable data directory. Missing,
partial, malformed, duplicated, linked or publicly readable authoritative files
fail closed. Marker/data store identities must agree. At most 256 records,
8 KiB of safe context per record and 4 MiB of total YAML are admitted. There is
no silent eviction, uncertain retry or automatic journal recreation after loss.
Capacity exhaustion is explicit and needs an owner-managed retention policy
before this becomes a complete general opening product.

A file lock serializes the journal across Store instances and native processes.
Unix commits sync the file and containing directory; the Windows implementation
uses native file locking and write-through replacement. Native Windows ACL and
crash behavior require separate qualification; cross-compilation is not that
evidence. Ordinary WebMux multi-server sharing of one application home remains
unsupported; this lock does not change that boundary.

Records retain a stable native ID, actor/grant scope digest, request ID,
payload digest, safe context, original time and disposition. A known rejection
before native creation is durably rejected. Other callback failures, process death
or lost outcome persistence leave uncertain. An existing
original never runs the effect again. A conflicting payload/context is rejected.
Request cancellation after a completed native admission does not erase its
original result.

Broker.CreateOriginal binds the namespace to the receiving owner and generates
the native session ID itself. It uses the existing launcher and authorization
hook, while the journal lock is acquired without holding the broker mutex.
This avoids deadlocking the launcher, which releases that mutex during native
startup. First-launch authorization remains mandatory.

These sessions persist for visibility, but automatic restart reconnection is
disabled: another explicit native reconnect action authorizes another attempt.
Legacy creation retains its existing persistence behavior. After process death,
original-admission terminals reload as disconnected rather than inheriting a saved
connected label. This is terminal connectivity, never Codex execution status.

A private non-JSON admission marker confines these restore changes to originals;
legacy persisted terminal fixtures and behavior retain their previous semantics.
OriginalCreation recovers only from positive exact native identity and matching
admission provenance in the saved
session document. An in-memory row, missing session document or absent native
identity cannot convert uncertainty into success. The recovered outcome is
persisted before it is returned as admitted. Deleting a session does not delete
its original receipt or authorize another creation with that request ID.

## Typed routes and forwarding

POST /session-access/v1/runtimes/{runtime}/connections/{id}/open requires
connection.open. Its strict body is request_id, selection, credential and options.
credential is exactly {mode:default}, {mode:native-defaults}, or
{mode:reference,selection:<credential selection>}. options is
{terminal:null} for native size defaults or
{terminal:{columns:80,rows:24}}; columns are 1..500 and rows 1..200.
Unknown fields, duplicate keys, unsafe numeric values, malformed Unicode,
arbitrary commands, credential material and paths are rejected. Bodies are
bounded to 32 KiB. The shared conformance corpus is
docs/protocol/cooperating-connection-open-v1.json.

GET /session-access/v1/runtimes/{runtime}/operations/{request}?kind=connection.open
requires operation.read. Omit the kind query for the existing session operation
receipt contract; a session.read grant alone cannot read resource operations.
The equivalent routes beneath /session-access/v1/peers/{peer} use existing
sealed peer selections. Both hops enforce their own native owner, runtime,
credential and scope. Runtime capabilities are intersected with each explicit
grant; no existing grant silently gains opening or original-resource read access.

Creation and first launch both re-read the versioned saved-connection/credential
snapshot. The captured endpoint and private key path must match; no host or key
ID is resolved again to a newer object by the broker. Only native WebMux SSH
connections with a configured username are currently supported locally.
An explicit reference must belong to the same owner, authority, host and runtime
as the connection. Native-defaults bypasses a configured key only when explicitly
chosen. Neither metadata listing nor opening exports key contents or paths.

Successful admission returns HTTP 202 with contract and a receipt containing
request_id, disposition, safe typed context, and id only for admitted creation.
A receipt read returns HTTP 200 with the same schema. Disposition is admitted,
rejected, or uncertain. Uncertain outcomes expose no inferred native ID and do
not permit automatic POST replay. Exact original readback remains available
after selection expiry or native runtime restart, subject to current authority.
Missing original history is unavailable, never proof that execution did not occur.

Provider and peer forwarding use fixed configured origins and typed routes only,
refuse redirects and proxies, and send mutations on a fresh connection with a
non-replayable body. Each native hop derives a stable operation namespace that
separates connection creation from existing message operations. Alias paths to
one native target converge on the original admission. Lost responses, provider
5xx responses, malformed/context-mismatched receipts and changed authority after
dispatch produce uncertain results. Readback never issues a POST. Responses are
projected to typed safe metadata; extra provider fields cannot expose secrets.

## Verification and next work

An opt-in production-binary SSH check is gated by a private owned fixture manifest.
It builds the actual server and uses its HTTP opening route, broker, PTY launcher,
browser-connect child and system OpenSSH client against an ephemeral loopback SSH
server. Generated client and host keys are private disposable fixtures. A trusted
qualification wrapper selects an empty SSH configuration and a fixture-only
pinned known-hosts file; the account's own SSH files are not modified. File-key
mode disables the agent. Native-defaults mode uses only an owned ephemeral Unix
SSH agent, deliberately configures an incorrect saved default key, and refuses
launcher-supplied identity-file arguments. Successful authentication therefore
proves use of that owned agent rather than the configured saved key. The server verifies a real client signature and records a shell
channel rather than inferring authentication from terminal text. Recovery/browser
probes are denied without executing commands. Duplicate original admission and
post-restart receipt GET retain one native ID and exactly one SSH shell. The
Linux production check passes for both credential modes. The saved file-key
path also passed native macOS execution; the expanded agent-mode check needs
its own native macOS execution.


Focused race checks cover local selection, explicit credential capture, unsupported
or stale resources, owner/host/revision changes, missing enrollment, scope denial,
administrator-only enrollment and missing-journal refusal. Actual peer HTTP
fixtures cover alias deduplication and receiving-hop scope denial. Native HTTP
provider fixtures cover encoded resource identities, lost responses, readback
without another POST, safe metadata projection and mismatched receipt context.
Storage and broker checks additionally exercise concurrency, process death,
native restart, known rejection retention, lock deadlines, cancellation, failed
outcome persistence and exact durable native reconciliation. Fake terminal
providers are used; these checks do not establish real SSH authentication.

The expanded HTTP increment passes the complete Go race suite: 1,727 passed,
zero failed, 32 gated skips, including actual Node/Go catalog interoperability.
The 80 focused operation/admission checks also pass with the race detector.
The prior native foundation passed 27 native macOS race checks; the expanded
HTTP surface still needs native macOS qualification. Windows amd64 and macOS arm64 storage/
session binaries cross-compiled at the foundation boundary; native Windows
filesystem/ACL behavior remains unverified.

Common phone and voice clients now capture original references and require
normal foreground confirmation in the private integration branch. Finish the
native-defaults macOS fixture, establish an explicit owner retention policy for
the bounded journal, and complete separately authorized three-host and physical
acceptance. The separately scoped Codex
execution observer remains proposal-only.
