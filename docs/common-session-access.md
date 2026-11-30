# Common session access in WebMux

The versioned /session-access/v1 API implements cooperating-sessions/v1.

The optional [native Codex catalog](native-codex-runtime.md) now implements owner/private-filtered metadata reads through these common runtime paths. Explicitly enabled queued messages and original receipts are implemented and source-qualified through the same common routes. Fleet enrollment and deployment remain unfinished; execution-state reporting remains a separate proposal. The qualification entries below retain their original source boundaries.
It is independent of the iPhone bridge. Session-client grants require explicit
scopes, exact runtime audiences and expiry. Existing server and native-bridge
grants gain no new capabilities.

The WebMux implementation currently provides its own terminal runtime:

| Method and path | Required scope |
| --- | --- |
| GET /session-access/v1 | fleet.read |
| GET /session-access/v1/runtimes/webmux/sessions | session.read |
| GET /session-access/v1/runtimes/webmux/sessions/{id} | session.read |
| GET /session-access/v1/runtimes/webmux/sessions/{id}/terminal | terminal.observe |

The terminal path upgrades to the existing WebSocket protocol. It requires one
X-Session-Selection header containing a fresh JSON selection from inventory or
status. Input, resize and focus frames additionally require terminal.input.
Other native frames, query credentials and arbitrary configuration controls are
rejected. Streams retain existing broker-generation checks, fresh grant/role
checks, four streams per credential and 32 globally. The selection expiry gates
attachment; the admitted stream continues only while native ownership,
generation and grant remain current. No input is replayed after transport loss.

Inventory uses the existing owner-filtered native broker and authenticated
100-record pagination. The runtime host name comes from the OS. Host identity is
the persistent WebMux node identity; runtime incarnation is process-bound.
Account subjects are account: followed by the lowercase hex SHA-256 of the
UTF-8 native account name. These opaque subjects are not inferred to match MAC
human IDs. Session descriptors do not confer authorization.

Native terminal status is reported separately from reachability: an inventory
record, active bridge or saved SSH host never establishes that a remote
execution host is reachable.

The common protocol also reserves cooperating.private. native threadSource
metadata for private Codex contexts, across all marker versions. Configured
application reservation producers use cooperating-session-reservations/v1:
contract, application_id, catalog, complete, excluded_session_ids and
private_roots. These are private exclusion documents, never access grants.
Required producer evidence must be complete, bounded and obtained from trusted
private files. Native consumers must apply legacy ID, lexical-root and real-root
exclusions as well as atomic private markers. Missing or ambiguous evidence
keeps the provider unavailable.

Migrated producers can explicitly enroll cooperating-session-reservations/v2.
It preserves those six fields and adds a required nonempty bounded
excluded_path_prefixes array for historical namespaces that may no longer exist.
The receiver pins the producer contract exactly (v1 when omitted) and refuses
version changes, including downgrade. Historical prefixes are denial-only,
component-boundary checked against lexical and resolved cwd; current live roots
keep their existing identity checks. See [native enrollment](native-codex-runtime.md).
No per-phone endpoint, daemon, credential export or control scope is added.

The Go reservation decoder and exclusion matcher are implemented. Codex providers, cross-host aggregation and iPhone integration remain
separate work. This source increment is not a deployed fleet acceptance claim.


## General HTTP runtimes

The same runtime/session paths can delegate to an explicitly enrolled compatible
HTTP provider. This connector is application-independent; MAC implements the
same contract and does not need WebMux to operate.

Operator configuration is private session-access.yaml. Each profile binds one
WebMux account and exact runtime ID to a fixed origin, authority/host identity,
native runtime owner and authenticated native principal. Credentials are saved
privately or referenced by an environment-variable name; no discovery response
returns them. HTTPS uses normal certificate verification. Explicit HTTP is
limited to IP-literal loopback origins. Redirects and environment HTTP proxies
are disabled. Callers cannot supply an origin, socket path, credential or actor.

A profile has version: 1 and a providers array with fields runtime_id,
webmux_owner, url, allow_http, authority_id, host_id, native_owner
(authority_id/subject_id), native_principal (authority_id/subject_id), and exactly
one of credential or token_env. At most 16 profiles are accepted. The built-in
webmux/codex runtime IDs cannot be shadowed by HTTP profiles.

The native root is checked against the enrolled identities before each
operation. Returned metadata is projected to the documented common fields;
unknown native fields and capabilities are not forwarded. Read capabilities
are intersected with the caller's scopes. native_status retains its producer
meaning (for example MAC agent status) and is never presented as Codex execution
telemetry. The separately scoped read-only Codex execution-status enhancement
is not implemented by this connector.

The common API additionally supports:

| Method and path | Required scope |
| --- | --- |
| POST /session-access/v1/runtimes/{runtime}/sessions/{id}/messages | session.message |
| GET /session-access/v1/runtimes/{runtime}/operations/{request_id} | session.read |

Messages require exactly request_id, selection and message. The JSON envelope is
limited to 32 KiB and five seconds; text is limited to 16,000 UTF-8 bytes.
Duplicate fields, actor claims and ambiguous native selections are rejected.

Native operation IDs include the persistent forwarding WebMux node, original
WebMux owner/client grant, receiving authority/host/runtime and caller request
ID. Different forwarding hosts do not collide when sharing a native credential.
The namespace survives credential renewal and process restart; identities are
not silently remapped. The native provider remains responsible for atomic
admission and durable idempotency under its own authenticated principal.

Writes are never automatically retried. Lost responses or authority changes
after native dispatch return an uncertain receipt with the original request
reference. A separate receipt GET observes the original native operation
without publishing again. Receipt projection includes the original selection
and disposition, never message text. Admission is not delivery or consumption.

Requests share bounded native access capacity (four per grant, 32 globally);
streams retain their existing limits and generation checks. A slow or failed
HTTP provider contributes an explicit runtime_errors entry without erasing
other runtimes' successful inventory.

## Qualification boundary

Focused race checks exercise owner/principal pins, credential non-disclosure,
scope intersection, actor rejection, lost-response recovery, conflicting
request IDs, revocation after admission, and bounded request capacity.
An explicitly owned native test also runs the Go adapter against the real MAC
API, an issued/revocable native client registry credential and isolated
PostgreSQL AgentBus state. Two deliberate identical submissions and readbacks
retain one native stream/chunk; changed content is rejected. This is native
publication-admission evidence, not worker consumption or power-loss evidence.

The optional Go test TestCommonHTTPNativeMACFixture requires a private
OMNI_NATIVE_MAC_FIXTURE_FILE identifying a deliberately owned fixture. Normal
test runs skip that test rather than contact a live MAC installation. Never
point it at a user's existing agent or production credential.

This source is not deployed. Peer aggregation, native Codex providers and
client integration remain separate work.


## Owner-bound cooperating peers

The read side of the common API now supports fixed one-hop peer requests:

| Method and path | Required scope |
| --- | --- |
| GET /session-access/v1/peers | fleet.read |
| GET /session-access/v1/peers/{peer} | fleet.read |
| GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions | session.read |
| GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id} | session.read |

Peer-specific requests require X-Peer-Selection from the owned directory. The
selection binds the caller grant, exact peer configuration, credential and
recipient enrollment. A changed owner, runtime audience, credential or target
invalidates the selection. Late replies are withheld after authority changes.

Each servers.yaml peer explicitly enrolls session_owner (the local account),
session_principal (the receiving authority_id/subject_id), and
session_runtimes (exact runtime IDs). A legacy peer gains no common-session
access automatically. Omitting these fields during an ordinary metadata edit
preserves an existing enrollment; changing its owner requires deliberate
reenrollment. Clearing session_owner removes the principal and runtime mapping.

Only the server-owned peer origin/credential is used. Cookies and the incoming
client credential are not forwarded. Existing pinned-node TLS handling is reused;
redirects and environment proxies remain disabled. Native root identity is
verified before reading a runtime catalog. A caller cannot request another
proxy hop, arbitrary path or endpoint.

The directory reports configured names, enrollment and credential readiness;
reachability stays unknown. Prefer the verified native runtime's display name
and stable host identity when presenting a host. A directory entry or successful
WebMux API read does not establish Codex execution or saved-SSH reachability.

Returned sessions retain their native authority, host, owner, runtime and session
selection. Peer replies carry the original observation time and controller
receipt time. Runtime audiences and read capabilities are intersected at both
ends. Concurrent requests retain independent peer selections, rather than a
single mutable current-host setting.

Peer paths additionally provide POST
/session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/messages
with session.message and GET
/session-access/v1/peers/{peer}/runtimes/{runtime}/operations/{request_id}
with session.read. Message capabilities are advertised only when both the
native runtime and caller permit them. Native Codex providers and client integration remain separate unfinished work.

The controller qualifies request IDs with its persistent node identity,
receiving enrolled principal, native authority/host/runtime, original caller
owner and grant ID. A receiving WebMux further qualifies the request before
native admission. Different controllers or callers sharing the receiving
credential cannot collide. The original caller request ID is restored in
receipts; credential renewal on the same grant and peer alias changes do not
invent a new request. A caller's selection remains the native target selection.

Before POST the controller checks current peer/caller authority and exact
runtime identity. Lost or malformed replies and authority loss after possible
admission return an uncertain receipt. There is no automatic POST retry.
Receipt GET reconstructs the original operation identity and never publishes.
Receiving providers remain responsible for atomic deduplication and conflict
rejection. Admission is not worker consumption.

Qualification includes concurrent two-peer terminal inventory, owner/audience
denial, recipient identity mismatch, stale selection, held-reply revocation and
management preservation. The expanded suite passes 452 HTTP/protocol race tests
with 10 skips. The owned native MAC fixture additionally verifies a separate
WebMux controller reads the real MAC catalog through an enrolled WebMux receiver,
without obtaining the MAC credential or exposing foreign private agents.

Peer message forwarding qualification (2026-11-29): 457 HTTP/protocol race tests
passed, 10 skipped, zero failed, with stable source and pinned Go/Node tools.
Focused tests cover post-admission response loss, caller revocation, wrong
target/scope, conflicting repeat content, independent caller/controller
namespaces and readback without replay. The separately invoked real MAC API
fixture now performs its two identical submissions, conflict and original
receipt reads through the controller-to-receiver hop. PostgreSQL retains one
AgentBus stream and one chunk. Its credential was revoked and fixture services
stopped. Disposable database settings do not qualify power-loss durability.
These changes are not deployed to the fleet or phone.

## Peer terminal streams

GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/terminal
requires terminal.observe, X-Peer-Selection and X-Session-Selection. The
receiving native terminal broker checks the exact session incarnation/revision
before upgrading. The controller validates enrolled runtime/host/owner and
checks caller and peer authority again after the upstream handshake.

Forwarding reuses the existing federation WebSocket lifecycle, pinned-node
transport, read/write deadlines and shutdown tracking. It forwards only the
enrolled peer credential, exact native selection and bounded snapshot_profile
option. Input, resize and focus additionally require terminal.input at both
ends; arbitrary configuration and binary input frames are rejected. Authority
is checked before every forwarded frame and during heartbeat. The shared
four-per-grant/32-global capacity includes these streams. No input is replayed.

This source boundary passes 467 HTTP/protocol race checks, with 10 skips and
zero failures. Focused fixtures cover observer frame rejection, caller/peer
changes after attach, stale/foreign selections, native broker revision
rejection, shared quota and a WebSocket wire check of the enrolled credential,
native selection and exact allowed input bytes. The latter uses an owned wire
fixture, not a user's shell. The real MAC HTTP/PostgreSQL admission fixture
also passes against the same source. Phone, real terminal interaction and
three-host deployment remain unverified for this source.

## Bridge consumer interoperability

Common HTTP responses and WebSocket upgrades carry the same
X-WebMux-Native-Account receiving-account binding as the existing WebMux native
client interface. This identifies the authenticated controller account, not a
downstream runtime owner and never a caller-supplied assertion. Native runtime
owners remain qualified by their own authority. Root descriptions include an
observation time, including the local peer description.

The source boundary passes 468 HTTP/protocol race checks with 10 skips and no
failures. The separately invoked native MAC fixture can additionally execute a
pinned Node client module supplied by explicitly owned private fixture metadata
(node_binary, node_sha256, client_module). No production WebMux Node dependency
is added. The child gets private fixture credentials through stdin and emits a
fixed success envelope; child output is not dumped on failure.

This integration test runs the bridge's actual common client, private portal
and voice proposal broker through a WebMux controller and receiver to the real
MAC API and isolated PostgreSQL AgentBus. It verifies native owner filtering,
duplicate message admission and original receipt reads, then uses an owned,
non-executing terminal fixture to attach/poll/detach a common viewer. Go and Node
duplicate submissions leave one stream/chunk. Fixture services stop and the
native client credential is revoked. This is not worker consumption, physical
phone proof, shell execution or a deployed three-host acceptance claim.

## Confirmed native voice recovery qualification

The optional bridge fixture now verifies a second, distinct native operation
through the foreground voice proposal broker. Confirmation binds the exact
native identity and message. The HTTP controller reply is deliberately lost
after real MAC admission. A separate Node process reads the private retained
operation reference and recovers the original receipt with GET only.

Go/Node duplicates of the first logical request still yield one admission.
The separately confirmed voice message yields one additional admission:
two native streams/chunks for two distinct operations, and exactly one POST
for the new voice request. Registry credentials are revoked and owned fixture
services stop afterward. This qualifies original admission/readback and private
process-restart recovery, not real phone proof, worker consumption or power-loss
durability. The terminal and private API fixtures remain non-production.


## Saved connection resource catalogs

The separately scoped [common connection catalog](common-connection-access.md) adds explicitly granted connection.list reads for local, enrolled HTTP and one-hop peer runtimes. It uses cooperating-resource/v1 selections for saved connections and credential references, preserving the existing session-selection wire format. This read foundation is not deployed; common connection opening and consumer adoption remain open.
