# Native Codex runtime delivery

This implements part of the accepted unified session inventory/control scope
(task_d1850a7d23ffcd23446cf87a1c004fa7). It does not implement the separately
requested active/idle execution-status observer.

## Optional common API

WebMux can expose an explicitly enrolled local Codex catalog through the existing
cooperating-sessions/v1 routes:

| Path | Scope and runtime audience |
| --- | --- |
| GET /session-access/v1 | fleet.read and codex |
| GET /session-access/v1/runtimes/codex/sessions | session.read and codex |
| GET /session-access/v1/runtimes/codex/sessions/{id} | session.read and codex |

The same catalog works through the existing one-hop peer routes. No new
phone-specific endpoint, arbitrary RPC or remote socket selector is added.
No existing grant gains Codex access automatically.

The fixed private operator file codex-runtime.yaml contains version: 1,
webmux_owner, explicit native_uid, socket_path and reservations. Reservations is
a list of one to eight required producers, each with application_id and path.
The WebMux owner must match the authenticated receiving account; native_uid
must equal the service OS account. Unknown fields, duplicate producers, malformed
configuration and foreign owners are refused. The socket and files must belong
to the actual enrolled local runtime; do not label an SSH-forwarded socket as
this host's daemon. Configuration is not accepted from HTTP callers.

Every applicable private-context producer must be enrolled and trustworthy
before enabling this runtime. A discovered file, marker or matching username
never grants ownership. Missing or incomplete producer coverage must remain
unavailable; do not create an empty document to bypass it.

An absent enrollment leaves Codex disabled. An unavailable enrolled runtime
contributes runtime_errors without removing other runtimes' successful results.
The built-in runtime ID remains reserved from generic HTTP profiles.

## Native metadata and privacy

The Unix WebSocket transport supports initialization, thread/list with ten
records per native page, and thread/read with includeTurns:false. It never
starts a daemon, resumes/attaches a thread, requests history, answers approvals,
starts a turn or replays a request. There is no TCP or proxy fallback.

The normal daemon socket symlink is supported only through protected owned
directories and a resolved owned non-writable socket. Socket replacement or
identity loss invalidates the connection before requests and after replies.
Each RPC has a maximum five-second deadline, a one-MiB response limit and a
32-notification limit. Requests serialize with cancellable admission. A timed-out
or cancelled dispatched read closes the connection; a later explicit request
can establish a new incarnation without replaying the old request.

Required application reservations must be private owned regular files, opened
without following file symlinks, and must identify the expected application,
codex catalog and a complete bounded exclusion document. Inventory and
individual reads exclude native private markers of every version, ephemeral
contexts, all producers' legacy IDs, lexical roots and resolved private roots.
Resolution failures are unavailable. Native threadSource:null is a supported
legacy value and still requires complete producer exclusions. Missing identity
or privacy anchors are invalid.

Fresh grant/profile checks and producer content revisions fence results.
Revocation, enrollment changes or producer changes while a reply is pending
withhold the reply. Foreign owners cannot invalidate another owner's cached
connection. Disabling the enrolled owner's profile closes its connection;
server shutdown closes native access. The cache retains at most one connection.

Native Thread.id is the conversation identity; Thread.sessionId is never
substituted. Common selections retain the native thread ID, exact host/authority,
owner, runtime connection incarnation, creation-based thread incarnation and
current authority/metadata revision. Reconnection, replacement, credential
renewal or producer changes invalidate prior selections as appropriate.

Native continuation is preserved inside authenticated encrypted tokens, bound
to the original grant, credential, profile, connection and producer revision,
with a thirty-second expiry and the common 512-byte limit. Encryption prevents
a native cursor from exposing a private ID filtered out of the page. An
unrepresentable continuation returns unavailable rather than silently truncating.

Execution status, native notifications, terminal output and transcripts are
not projected. native_status and reachability remain unknown. This metadata
capability is not the proposed execution-state observer. Only session.list and
session.status are advertised; native control remains unfinished.

## Qualification and delivery boundary

The API boundary passes the full HTTP/native-catalog/common-protocol race scope:
616 passed, 14 gated skips, zero failures, with stable production source.
go vet, Darwin arm64 and Windows arm64 HTTP test-binary compilation pass.
The initial broad run used an unintended Node 22 and failed three .mts lifecycle
cases; rerunning with the qualified Node 24 PATH passes without disabling tests.

A subsequent optional interoperability fixture adds a pinned real bridge client
from Codex iOS source 3832eb8. Eleven scoped Codex API checks pass, including
that client reading two filtered pages and exact session metadata through a
separate WebMux controller and receiver. Production bytes are unchanged from
the full regression boundary. Updated vet and Darwin compilation pass.
This proves client interoperability with an owned Unix-socket daemon fixture,
not a physical phone or an actual live private-catalog acceptance check.

The preceding transport/catalog boundary also passes an explicitly opted-in
metadata-only compatibility probe against the real owned Madmax daemon. One
ten-record page succeeds without emitting native records or execution status.
A 100-record page exceeded five seconds in both Go and the existing Node client;
a one-record diagnostic returned in six milliseconds. These are observations,
not a complete performance diagnosis. Ten-record pagination retains continuation.

Ordinary tests do not contact a user's daemon or import another checkout.
The opt-in native probe requires OMNI_CODEX_METADATA_PROBE=owner-read-only and
OMNI_CODEX_METADATA_PROBE_SOCKET. The optional actual-client fixture requires
OMNI_CODEX_INTEROP_NODE, OMNI_CODEX_INTEROP_MODULE and its exact
OMNI_CODEX_INTEROP_MODULE_SHA256. Fixture credentials pass through child stdin,
never command arguments or output.

This source has not been deployed or enrolled on the fleet. Verify every native
owner and private producer before enrollment. Typed native writer/control
admission with durable original-operation/uncertainty handling, disposable
native session qualification, remaining MAC delivery and physical acceptance
are still required for the broader unified-access goal. The execution-status
observer remains proposal-only.

## Typed native queue primitives (not public control routes)

The internal adapter now supports thread/queue/add with exactly threadId,
clientUserMessageId and one text input, plus bounded thread/queue/list evidence.
It accepts no actor, attachment, model, permission or tool-policy override.
It sends no resume or turn-start request and never automatically retries.

Owner/private exclusions and exact ID/creation/cwd pins are checked again.
A mandatory synchronous authority assertion runs inside the transport
serialization gate immediately before mutation dispatch. An authority change
while waiting behind another read prevents the queue write. The metadata
adapters now pass their own fresh assertions into that same dispatch gate.

Failures before possible message dispatch are distinguished from uncertain
outcomes. Native error responses, malformed/lost acknowledgements, a changed
native correlation or authority loss after possible dispatch remain uncertain.
The acknowledgement must match the exact client message ID and text digest.
Queue evidence exposes correlation IDs and a text digest, not input text or
execution status. Absence from the pending queue never proves non-admission.

The installed native binary was also exercised in disposable private fixtures,
with isolated CODEX_HOME/workspaces and a loopback mock provider. A same-server
probe and a separate two-process writer/sender probe both admit queued input.
In the latter, the receiving writer first persists an owned fixture turn; the
foreign process's resume probe is refused, its queue submissions succeed, and
the original writer remains readable. Both owned processes stop afterward;
no remaining fixture-working-directory process was observed. The fixture model
traffic stays on the loopback mock; no existing user's session/daemon changes.

That native test shows canAcceptDirectInput:false for the foreign writer while
queue admission succeeds. That flag must not be used as queue permission or
execution telemetry. The adapter preserves native queue authorization instead
of acquiring the writer or bypassing native restrictions.

Submitting the same native client message ID twice returns different native
queue IDs: it is correlation, not duplicate protection. The existing generic
OriginalAdmission journal must reserve every logical message durably before
the native call. The response-loss fixture repeats an original across Store
instances and reads its receipt while the native queue receives one request.
Known admission remains separate from consumption/execution. Public message
routing and receipt recovery still need this mandatory journal integration.

The final HTTP/native-queue/storage/protocol race scope passes 665 checks with
14 gated skips, including actual bridge-client interoperability; vet and
Darwin/Windows arm64 compilation pass with stable source. This qualifies the
typed primitives and journal composition, not public Codex controls, complete
native receipt recovery, fleet enrollment or deployment. The execution-status
observer remains proposal-only.
