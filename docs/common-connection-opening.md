# Common connection opening and original native admission

Status: native admission source foundation implemented; general HTTP opening,
peer/provider forwarding, client consent and live credential use remain work.
Nothing in this increment advertises connection.open, adds a common control
route or deploys a runtime.

## Common API direction

Keep saved resources in the general runtime contract. Opening is an explicit
connection.open operation against an exact cooperating-resource/v1 connection
selection, not an iPhone-only saved-SSH API. Reuse the runtime peer routing,
owner mapping, exact audiences, fixed origins and both-hop grants.

The bounded typed operation will include request_id, selection, an explicit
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
Initialization belongs to explicit local owner enrollment. Mutation and receipt
requests never initialize missing authority. Its private required marker is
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
payload digest, safe context, original time and disposition. Callback failure,
process death or lost outcome persistence leaves uncertain. An existing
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

## Verification and next work

Focused race tests exercise original readback across Store instances, concurrent
admission, conflicting payloads, owner/grant separation, actual child-process
death, lock deadlines, cancellation, failed outcome persistence and positive
durable native reconciliation. A real native broker child also exits after
admission; restart retains the receipt and disconnected logical session without
launching another connection. Fake terminal providers are used; no actual SSH,
private key access or live user session is involved.

The complete Go race suite passes 1,673 tests with zero failures and 32 gated
skips, including 26 original admission/broker checks and actual Node/Go common
catalog interoperability. Storage and session tests cross-compile for Windows
amd64 and macOS arm64; those binaries were not executed in that check. Native
macOS filesystem/locking qualification remains pending at this source boundary.
An initial full run caught an overly broad restore-state change affecting a
legacy terminal transfer fixture; private original-admission provenance now
confines the change, and the full regression passes.

Next implement the strict operation/receipt DTOs and scoped
HTTP/provider/peer handlers, wire the common client and normal iOS confirmation
to original references, qualify actual native SSH authentication using owned
fixtures, and complete separately authorized three-host and physical acceptance.
The separately scoped Codex execution observer remains proposal-only.
