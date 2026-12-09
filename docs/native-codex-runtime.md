# Native Codex runtime delivery

This implements owner-bound native inventory, queued-message execution and explicit
owner questions for the accepted unified session inventory/control scope
(task_d1850a7d23ffcd23446cf87a1c004fa7), including a fresh per-session daemon
status read. It does not continuously observe execution or inspect isolated
Codex processes.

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
An optional producer field contract pins the exact expected reservation format;
omitting it preserves cooperating-session-reservations/v1. A migrated producer
must explicitly select cooperating-session-reservations/v2 before using the
historical exclusions described below. Unsupported contracts and a producer
publishing a different version are unavailable; no downgrade or automatic
adoption is allowed.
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

The metadata-only Unix WebSocket connection supports initialization, thread/list with at most 100
records per native page, and thread/read with includeTurns:false. It never
starts a daemon, resumes/attaches a thread, requests history, answers approvals,
starts a turn or replays a request. The explicitly enabled owner connection below
has a separate control contract. Neither connection has a TCP or proxy fallback.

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
The v2 reservation document adds the required excluded_path_prefixes array,
containing one to sixteen absolute normalized non-root path prefixes (each at
most 4,096 bytes). These deny historical private namespaces even when their
original directories no longer exist after migration. Check lexical cwd before
filesystem resolution, with component boundaries, and resolved cwd to catch
aliases. Existing private_roots still identify live roots and retain physical
identity checks. V1 rejects the extra field. These exclusions do not establish
ownership, add control authority or replace any required producer. A source
version change or exclusion change still invalidates pending reads/cursors.
Publishers must preserve historical IDs/prefixes; an older publisher writing v1
to an enrollment pinned to v2 withholds the catalog. This receiver implementation
does not create missing application registries, invent an empty producer, or
enroll any host. A passive producer/export and actual fleet enrollment remain
separate prerequisites.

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

Catalog pages retain unknown native_status. An individual session.status read now
projects only the native daemon's recognized thread/read status type: active,
idle, notLoaded or systemError. Missing, malformed and future status types remain
unknown. The existing includeTurns:false read, owner/private exclusions, exact
thread identity, socket incarnation and fresh grant/producer checks apply. Status
does not enter catalog membership or selection revisions. This is a point-in-time
observation scoped to that daemon; it does not establish CPU progress, queued
message execution, another isolated process's state or an attached terminal.
Native notifications, terminal output and transcripts are not projected.
Reachability remains unknown. session.list and session.status are advertised for reads. Explicitly enabled
queued-message control additionally advertises session.message; see the current
message/receipt boundary below.

## Explicit owner execution and questions

Setting the private operator profile's `allow_messages: true` selects the typed
owner execution/review connection. The caller still needs the Codex runtime
audience and the applicable receiving-account grant. A new `session.message`
can attach the exact saved target when needed, submit its one new instruction,
and request native execution of only that positively acknowledged queue item.
Native identity, permission and active/idle rules remain authoritative. Attachment,
queue admission and start outcomes are reported separately; an unknown later
observation never erases a known admission. No model, permission or tool-policy
override is accepted from the caller.

Attachment can let the native daemon continue previously admitted queued work.
The adapter never reconstructs or retransmits that input. Duplicate originals,
status, receipt and reconciliation reads never request a new start. A queue/start
acknowledgment identifies a native turn; it is not completion evidence.

The owner connection also supports these fixed routes, including their existing
one-hop peer equivalents:

| Path | Required grant and runtime audience |
| --- | --- |
| GET /session-access/v1/runtimes/codex/sessions/{id}/reviews | session.read and codex |
| POST /session-access/v1/runtimes/codex/sessions/{id}/reviews/{review}/response | session.respond and codex |

Replies require the separate `session.respond` scope; message authority does not
supply it. Questions belong to an exact tracked target and native connection.
Responses must match that observed binding and an offered supported result.
A consumed response cannot be sent again or changed. Socket submission and a
native resolved event remain separate observations, neither proving execution
success. Changed owner, grant, producer, private context or socket authority
withholds question content and rejects stale replies. Unknown question schemas
expose no unreviewed parameters and require the native client.

Human questions may outlive the ordinary caller/RPC budget. Only the already-sent
request and its exact correlation slot remain pending until its native reply or
connection loss; other RPCs cannot reuse that slot. Public request deadlines and
ordinary metadata cancellation/refusal bounds are unchanged. Review registration
state is bounded; exhausted unresolved capacity retires the connection. This
owner path is separate from ordinary metadata connections, which retain their
notification opt-out and native server-request rejection.

Source/native qualification and remaining consumer/integration limits are
recorded in [the961 port evidence](validation/native-owner-reviews-961-2026-12-04/README.md).
Physical phone approval, productive work, full recovery and fleet enrollment
remain separate acceptance requirements.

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
owner and private producer before enrollment. The later queued-message boundary
below adds native control and durable original handling. Remaining MAC delivery,
fleet enrollment and physical acceptance are required for the broader goal. The execution-status
observer remains proposal-only.

## Earlier typed native queue primitive boundary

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

## Common queued-message and original-receipt routes

The source now also implements:

| Path | Required capability |
| --- | --- |
| POST /session-access/v1/runtimes/codex/sessions/{id}/messages | session.message, codex audience and explicit allow_messages:true |
| GET /session-access/v1/runtimes/codex/operations/{request_id} | session.read and codex audience |

The same operations work through the existing one-hop peer paths and the
unchanged bridge client. allow_messages defaults to false independently of
metadata enrollment and caller scopes. Changing that configuration invalidates
old runtime selections. No existing production grant or profile was changed.

Messages use the existing strict request_id/selection/message envelope, bounded
to 32 KiB and five seconds. Exact native ownership, private exclusions, creation,
cwd and the complete fresh selection are checked before admission and again
inside the original-operation callback. Native queue authorization is retained;
the direct-input flag is not used as queue permission. No writer is acquired,
no turn is started by this adapter, and no model/permission override is accepted.

The existing generic OriginalAdmission store reserves uncertainty durably before
native dispatch. This introduces no new journal format, reset or ordinary-request
initialization. Administrator enrollment is required; missing/lost history and
capacity failure block a new send. The original namespace binds the persistent
WebMux node, receiving owner and original grant, independently of process keys,
credential renewal or native reconnects. A repeated body returns its original
receipt without another send; reusing its request ID with different content
conflicts. A final pre-dispatch rejection is retained as not admitted.

Native acknowledgements correlate the exact client reference and text digest.
The private journal retains typed provenance and hashes, never message text.
Receipts return only the original selection, correlation reference and admission
disposition. Admission is separate from execution/consumption. A possible write
followed by transport, authority or persistence uncertainty is never replayed.

Receipt reads retain known originals after native loss, missing private producers
or process replacement. An uncertain original can gain positive admission
evidence only from the same enrolled native identity, exact creation/cwd and
matching pending client reference/text digest. At most four 100-item pages are
read; missing, consumed, mismatched or unavailable evidence remains uncertain.
Neither receipt reads nor original repeats send another native message.

The final source passes 683 HTTP/native/storage/protocol race checks with
15 gated skips, vet and Darwin/Windows arm64 compilation. The separately opted-in
actual-native test also passes: the unchanged C3832 bridge client traverses a
WebMux controller and receiver to installed native binary 399ff69, queues to a
thread held by a separate native writer, repeats the original and reads its
receipt. The native fixture uses isolated CODEX_HOME/workspaces and a loopback
model stub. The foreign writer probe is refused; both native processes remain
alive through the test and all owned fixture processes stop afterward.

The first complete fixture attempted metadata before history materialized.
A bounded metadata-only wait corrected the fixture; no mutation was retried.
Ordinary test runs skip this actual-native fixture. It requires explicit private
OMNI_CODEX_OWNED_MESSAGE_FIXTURE metadata, validates separate kernel processes
and their isolated home/exact sockets, and requires the pinned bridge module.

Public common control is now implemented and qualified in source. This is not
fleet enrollment, a production deployment, native acceptance on the other
architectures, worker execution proof or phone acceptance. Complete applicable
private-producer coverage and explicit runtime/control grants remain enrollment
prerequisites. The separate execution-status observer remains proposal-only.

## Complete native inventory membership fence

The native continuation token is an anchor rather than a membership revision.
The common adapter now collects complete bounded native catalogs before serving
a page and validates that membership again on continuation. Encrypted common
tokens carry a page index and complete visible-membership digest, still bound
to the grant, credential, profile, connection and private-producer revision.
A changed native membership returns 409 selection_changed and requires a new
inventory. Native cursors stay inside the adapter.

Both native thread/list views are required: ordinary and useStateDbOnly:true.
Every request includes empty modelProviders, explicit known sourceKinds and
created_at ordering. The source kinds are cli, vscode, exec, appServer, subAgent,
subAgentReview, subAgentCompact, subAgentThreadSpawn, subAgentOther and unknown,
matching the installed Madmax schema. An empty sourceKinds list was previously
assumed to mean all sources, but that schema describes the interactive default.
The adapter no longer relies on that default. This is a query for the supported
known protocol kinds, not a guarantee about future native enum extensions. The adapter unions the views by exact native ID and
includes indexed-only entries after the ordinary native pages. It retains native
page boundaries for the ordinary view and bounds added pages to ten records.

A private projection in either view excludes the ID from the result. Conflicting
creation/cwd identities require an exact metadata-only thread/read; its returned
ID and current private eligibility are validated. Failure to resolve a conflict
makes the inventory unavailable. Titles or paths do not identify another session.

Two complete collections must agree on the ordered visible membership and
identity anchors. These are bounded native observations, not an atomic daemon
transaction. Actions still check a fresh native selection independently.
The shared inventory gate limits materialization concurrency; each collection
allows at most 1,024 pages per native view, 20,000 combined raw records and 8 MiB
of decoded metadata. The five-second request deadline and private-authority
checks remain in force. An incomplete, cyclic, conflicting or over-capacity scan
returns unavailable/selection_changed instead of issuing a partial continuation.

Read-only operator observations against the existing Madmax daemon found
41 ordinary entries and 109 indexed entries, with a 109-ID union. Two bounded
collections had stable membership and three identity disagreements. These are
aggregate capability observations only, without exported native records or an
owner/private acceptance claim. The implemented conflict resolver obtains
authoritative per-ID metadata rather than choosing one view's identity.

The source boundary passes 688 full HTTP/native/storage/protocol race checks,
15 gated skips, vet and Darwin/Windows arm64 compilation. Fixtures cover
indexed-only inclusion, all-provider/source query fields, private projections
across views, membership change during collection, exact-ID conflict resolution,
unavailable indexed views and old-cursor rejection after indexed-only additions.
The actual installed native two-process writer/sender plus two WebMux services
and unchanged C3832 bridge message/receipt test passes again with this snapshot
path. All owned fixture processes stop afterward.

This closes the missing native membership-fence implementation in source.
Production producer coverage, architecture-specific native acceptance, fleet
enrollment/deployment and phone acceptance remain open. The execution-state
observer is still proposal-only.


## Explicit partial classification source boundary

Real Puck producer evidence passed validation, but the previous implementation
refused the whole catalog for historical sessions whose working directories no
longer exist. Aggregate first-page diagnostics found one ordinary-view and
66 indexed-view path resolution errors. No native identity was exported.

The source now implements the negotiated common catalog-coverage convention in
common-fleet-session-contract.md. Complete bounded native views can return only
independently verified sessions with an explicit partial warning. Unverifiable
IDs/paths/names/counts remain withheld; private evidence in either view hides
that identity entirely. Internal membership anchors also cover unverifiable
records, so changes still invalidate continuations. Old clients receive
unavailable instead of an unlabelled subset. Missing private producer roots
remain a whole-catalog failure, with resolved root paths and directory identity
included in the producer revision and rechecked around reads and messages.

This source boundary passes 694 full HTTP/native/storage/protocol race checks,
15 gated skips, vet and Darwin/Windows arm64 compilation. The bridge's 93 focused
checks, 365 native value checks and production SwiftUI SDK typecheck pass.
These are scoped source checks, not a full new bridge regression/app release.

The repeated real Puck complete-catalog probe still reaches its five-second
deadline. Successful first pages do not establish whole-catalog performance.
Investigate native pagination and classification timing before enrollment;
do not claim this source is production-ready or widen the deadline silently.
Peer reservation evidence remains absent at the checked standard locations.
No production runtime, enrollment, permission, daemon or phone was changed.


### Native pagination and filter audit

A separate bounded read-only Puck probe collected ten ordinary pages/100 records
before its six-second observation bound expired. A fresh independent indexed
read completed two pages/198 records in 157 ms. It emitted no native IDs, titles,
paths or execution state. This is a timed-out read, not a terminal daemon failure
or authority to restart Codex. No timed-out mutation was retried.

The generated schema from installed Madmax binary 399ff69 describes
useStateDbOnly as returning indexed metadata without JSONL scan-and-repair.
It also describes empty/omitted sourceKinds as defaulting to interactive sources.
The nearby native source is newer than that installed binary, so its behavior
cannot establish installed Puck semantics. Do not silently switch to a narrower
catalog or call the current queries an all-source native snapshot.
Explicit source filters, native view coverage and bounded full-catalog timing
remain delivery gates. The partial-classification feature and successful
disposable native message/receipt fixture do not close those gates.


### Explicit source-kind selection qualification

The fixed ten-kind source filter passes the same 694 full HTTP/native/storage/
protocol race checks, 15 gated skips, vet and Darwin/Windows arm64 compilation.
Actual native Puck and Sparky ordinary/indexed first-page compatibility probes
also pass with this filter. A separate race-enabled root-replacement test passes:
replacing a private root while native metadata is pending withholds the reply.
Production source is unchanged from the 694-check boundary except for the
already-qualified explicit source filter; that extra root test adds no runtime
behavior.

A final Puck probe removes all diagnostic pre-reads and performs just one
owner-operated complete catalog request with the real producer and a five-second
budget. It still returns unavailable at 4,998 ms. The ordinary pagination
bottleneck therefore remains a release gate; do not label the complete native
Puck catalog qualified or silently omit that source. This is not an execution-
state observer, production enrollment or deployment.


### Migrated reservation receiver qualification

The v2 receiver increment passes 681 race checks across the complete three
changed Go packages (17 gated skips), go vet, and Darwin arm64 compilation of
the protocol, native adapter and HTTP API tests. Windows arm64 protocol and HTTP
API test compilation also pass. The native Codex package remains Unix-only;
requesting its Windows test build reports that all source files are excluded,
and does not establish a Windows native daemon implementation. Negative checks
cover malformed/duplicate/unsupported prefix documents, lexical and resolved
aliases, component-boundary neighbors, unresolved cwd, exact profile forwarding
and refusal when a pinned v2 producer publishes v1. These are source/fixture
checks only; real migrated producer publication and fleet enrollment are pending.


### Native page batching

Ordinary and indexed native reads now request at most 100 records per page, within
the existing daemon maximum. The one-MiB reply cap, eight-MiB/20,000-row catalog
bounds, full ordinary/indexed union, double collection, private/owner fences and
five-second request/RPC limits remain unchanged. Larger batches reduce repeated
native scans; incomplete scans and timeouts still withhold the entire result.

A controlled 10/100/10 comparison against real owner catalogs made35 Madmax
records available in 229/110/197 ms. Sparky's 100-record read completed 197 verified
records in 3,122 ms while both 10-record controls reached5s. Puck still timed out
in that comparison. A separate longer diagnostic allowance then completed
Puck's 85-record read in 1,455 ms, demonstrating variable latency rather than a need
to consume the larger allowance. The product deadline is not increased. These
operator metadata observations do not prove fleet routing, execution state or
physical phone acceptance.


The page100 source passes684 full changed-package race checks (17 gated skips)
and vet, including accepting exactly100 native rows and refusing101 without
replay. Uninstrumented real catalog reads pass on Sparky in3,688ms and Madmax
in398ms; Puck still reaches5s. All results retain explicit partial coverage.
Increasing only correlation IDs in a diagnostic did not cure Puck's timeout;
that experiment is not a production change. Complete Puck/fleet/phone acceptance
remains unverified.


## Complete-catalog read allowance

A phase-instrumented read against the installed Puck daemon completed the full
208-record ordinary/indexed views twice in 7,881 ms, yielding 85 verified visible
records. An earlier 10s diagnostic still timed out, so an 8s product allowance is
not sufficient evidence-backed headroom. Installed daemon 0.172 schema confirms
ordinary reads scan rollout files for repairs; indexed reads omit these repairs.
Both complete views and the double-collection membership fence remain required.

The revised native complete-catalog budget is 20s. General typed session and
connection catalog forwarding and SDK reads allow 25s; no new endpoint, daemon
permission or control grant is introduced. Individual native RPCs and native
status/mutation limits remain 5s. Other forwarding remains 10s and SDK reads/
mutations remain 5s by default. An explicit SDK timeoutMS still applies to all
requests unless catalogTimeoutMS is separately supplied (20..25000ms). Caller
cancellation and earlier deadlines remain authoritative. All byte/page/row,
privacy, fresh ownership, source revision, membership and uncertain-write fences
remain. Overflow, stale authority or incomplete scans still withhold results.

The full host regression begun at 8c3e68c qualifies that baseline only; these
subsequent production SDK changes need their own verification. Source edits are
not an installed release, fleet native enrollment or physical-device acceptance.

Verification:686 Go HTTP/native/protocol race cases pass,17 gated skips, and
vet passes.87 focused bridge/portal/voice checks pass, including the default
catalog read exceeding5s, separate saved-connection catalog allowance,
preserved explicit caller timeouts, status timeout, cancellation and revocation.

Private read-only qualification against the actual owned daemons and required
real exclusion files passes on all three hosts. Both direct and one-hop handlers
return every visible page: Puck85 records/3 pages (25.2s direct total,23.5s peer
total), Sparky197/3 (7.9s/7.6s totals), Madmax35/2 (0.33s/0.22s totals).
These totals span multiple separately bounded requests. All retain explicit
partial coverage and unknown Codex execution/reachability. Test credentials,
WebMux identities and configurations are disposable fixtures; this verifies
actual daemon/HTTP composition, not production fleet routing, enrollment,
control permissions or the physical phone. No native mutations were performed.

## Shared CLI backend bootstrap and browser requests

The Codex wrapper removes ambient WebMux bootstrap variables, native conversation
selectors and tmux pane selectors at both tracked and fast exec boundaries. A
shared backend can outlive its first CLI and serve several conversations. Its
first pane's recovery key, coordination grant or controlling terminal cannot
identify a later caller. Owner arguments, provider configuration, HOME,
CODEX_HOME, PATH and explicit per-conversation MCP grants retain their existing
semantics.

The wrapper supplies one noncredential denial marker,
`WEBMUX_BROWSER_UNBOUND=1`, after filtering. This is not a retained source grant:
it prevents WebMux URL helpers from falling back to another pane's tmux or TTY.
It is separate from `WEBMUX_BROWSER_CONTROL`, whose zero value is also used by
ordinary terminal shells and must retain their existing browser handoff.
An unbound browser request returns a visible instruction to open the printed
sign-in link manually, without echoing the URL's private state. Ordinary non-URL
file/application opening searches the owner's PATH while skipping WebMux's own
shim, even when the source's original-PATH bootstrap variable is absent.

An independently scoped terminal with its own authenticated browser context
continues using the sealed browser-request path. Shared-backend automatic URL
routing and nested recovery require a separately authenticated conversation
context; this change does not provide that bridge or infer it from CWD, pane
focus, a process name or a discovery result. Owner CLI flags are not rewritten to
force embedded execution. Tracking #1051 and #1053 remains open for native
multi-conversation, restart, revocation and baseline integration acceptance.

### Scoped MCP catalog notifications in official Codex

WebMux uses official releases of Codex, Cursor, Claude, OpenCode and Pi.
Integrations must not require forks or patched coding CLI binaries.
Official Codex 0.174.0 defaults `features.mcp_tool_list_changed` to false.
With that default, an ordinary MCP server's `notifications/tools/list_changed`
notification does not update the tools subsequently sent to the model.

The managed Codex bridge enables this feature in the conversation's private
`thread/start` or `thread/resume` configuration alongside its existing scoped
MCP registration. It leaves the user and daemon configuration files unchanged.
An explicit feature table or feature path in the native request is preserved,
including an explicit false value. CLI restrictions that already disable the
managed bridge retain their existing behavior. Sandbox, approval, model and
prompt fields are unaffected, and the feature does not grant coordination
access to another conversation or enable coordinator mode.

This enables catalog notifications for newly configured conversations. It does
not replace an already-loaded conversation's launch specification, enable a
feature that the runtime ignores on a loaded resume, or restart any coding job.
Those remaining cases stay tracked in #1048. The other coding CLIs use their
own official interfaces; this Codex-specific feature is not applied to them.

Install the repository's Node development dependencies before running the
qualifier. For a worktree sharing an existing dependency tree,
`WEBMUX_QUALIFICATION_PACKAGE` may name that checkout's `webmux/package.json`.
Use a Node build with TypeScript stripping, or transpile the qualifier with the
repository's TypeScript compiler and run the resulting JavaScript. Use the
complete official Codex package: a bare executable cannot start its packaged
daemon.

The opt-in qualifier below uses an isolated native daemon and a local synthetic
provider, with no production credentials or paid inference. Run both cases:

```sh
node --experimental-strip-types scripts/qualify-private-mcp-notifications.mts /absolute/path/to/official/codex off /new/private/control-output
node --experimental-strip-types scripts/qualify-private-mcp-notifications.mts /absolute/path/to/official/codex scoped /new/private/scoped-output
```

Only conversation A receives the scoped feature flag. Both cases issue the same
A-only notification while an A tool call is pending. The qualifier checks actual
native model requests and tool calls, A's existing goal and pending-call
continuity, B's unnotified catalog, an unrelated server, ungranted access,
private credential separation, unchanged global configuration, and cleanup of
only its disposable daemon and helper processes.
