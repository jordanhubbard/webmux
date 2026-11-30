# Common fleet session contract

Status: implementation design; not a claim of deployed support.
Owner-directed scope: WebMux, MAC and Omni Codex remain independent products,
with unified live discovery and interaction across cooperating hosts.
MAC investigation: task_61363a56fe48e708f99662feb3386c4e.
WebMux foundation: issue #803. Existing terminal endpoints remain compatible.

## Shared model

The versioned contract is `cooperating-sessions/v1`. It has no dependency on a
particular application, fleet controller, transport or credential database.

* An authority is an opaque issuer ID and a current authorization epoch.
* A principal is the pair (authority ID, subject ID), plus human/service/device
  kind. Display names and OS user names never establish equality.
* A host is a persistent opaque ID plus display name and aliases. Host identity
  is distinct from a runtime, installation, peer alias and network address.
* A runtime is (authority ID, host ID, runtime ID, incarnation). Its adapter kind
  identifies supported semantics; its owner is an authoritative principal.
  A process restart or loss of continuity changes incarnation. A new address
  alone does not create a new host.
* A session is (runtime identity, session ID, session incarnation), with an
  opaque selection revision. Native IDs remain opaque; do not infer identity
  from titles, directories, persona names or saved deployment reports.
* A selection includes the full target identity and revision. It is never
  silently resolved against a replacement runtime or owner after dispatch.
* A credential descriptor contains issuer, subject, audience, scopes, expiry
  and revision. It contains no secret. Credential references resolve only at
  their owning authority, and have no meaning to a peer without an explicit grant.

Common conventions do not replace existing authentication. App Attest proofs and
installation keys, MAC principals, WebMux account sessions and peer grants remain
validated by their respective servers. The authenticated principal is constructed
server-side. No request body may nominate an actor, owner, proof level or scope.
An unavailable authoritative registry fails closed. A voice maintenance grant
cannot become ordinary session authority.

## Capabilities and operations

Capabilities describe the exact authenticated principal's current access.
Unrecognized capabilities grant nothing. Providers cannot advertise support
merely because a transcript, terminal, saved record or personality exists.

| Capability | Meaning |
| --- | --- |
| session.list | Bounded native inventory with owner and fresh runtime identity |
| session.status | Current native state, including unknown and unavailable |
| session.items | Bounded native transcript items, without turn-wide hydration |
| session.message | Submit a new conversational message with a receipt |
| session.steer | Direct an already identified active turn |
| session.interrupt | Interrupt an exactly identified active turn |
| session.events | Bounded resumable native event stream |
| terminal.observe | Read a selected terminal stream |
| terminal.input | Write input to the selected terminal |
| connection.list | Read saved connection descriptors without keys or secrets |
| connection.open | Open an explicitly selected saved connection |

Terminal input, MAC human directives and Codex message operations preserve their
native semantics and delivery guarantees. Neither terminal keystrokes nor task
acknowledgment count as an assistant answer. MAC worker directives must name the
task when they target a task executor; persona conversation is a different
channel. Codex never steals an existing writer or replays an uncertain mutation.

Read APIs are pageable, at most 100 sessions or 1,000 items and 8 MiB per response.
A provider may impose tighter limits. Cursors bind authority, owner, runtime
incarnation, query and membership snapshot; a changed snapshot returns
selection_changed and requires a new inventory. No global cursor crosses hosts.

Discovery distinguishes configured, saved and observed records. Reachability is
unknown until a fresh authenticated exchange succeeds; local capacity, expired
authority, unsupported API and timeout are distinct results. One peer failure
does not erase successful peers. Cached rows show observation time and stale
state. Never label a saved deployment record as live session visibility.

## Mutation admission and receipts

A mutation names a caller-generated request ID, full selection, operation and
expected state/turn revision. The server rechecks principal, grant epoch,
capability, owner and native incarnation immediately before execution. Reads
may be scheduled with bounded concurrency; mutations are never queued for
automatic replay after voice, network, runtime or authority changes.

Receipts contain request ID, exact target and disposition:
rejected, admitted, delivered, acknowledged, completed or uncertain. These are
not interchangeable. Provider-native correlation IDs identify subsequent
observations. Failure after dispatch yields uncertain unless native evidence
proves otherwise. Reconnection observes the original operation; it never
creates a replacement mutation. Any durable deduplication key binds the entire
principal, operation, payload and target identity, not just the request ID.
A read of an operation receipt cannot expand write authority.

## Runtime adapters and standalone operation

WebMux provides local terminal and explicitly configured native runtime adapters,
then federates those typed operations using existing owner-scoped peer trust.
One controller can address multiple peers concurrently; extra Omni bridges are
not required just to reach another WebMux host.

MAC exposes its real live agent/task channels through its existing authenticated
control plane. Persona catalog rows do not become fabricated sessions. Native
human directives retain human identity and task-versus-persona delivery receipts.
MAC permissions, execution policy and sandbox lifecycle remain MAC-owned.

The Codex adapter connects to the existing per-user shared daemon; it never
starts or restarts it. Thread inventory, item reads, fresh idle/turn checks,
writer conflicts, hidden coordinator exclusions and uncertain-write fences
remain enforced at the owning runtime. A bridge on another host is optional:
an explicitly authorized runtime adapter can serve the same contract.

No application requires either of the other two to start or serve its own
native functionality. Missing optional providers are reported unsupported or
unavailable. Installation/runtime manifests declare contract versions, SDK
provenance, security floor and native dependencies; portable descriptors do
not copy credentials, signing identities or private state.

## SDK extraction decision and measurement

Evaluate maintained production source, operational helpers, tests, generated or
vendored bytes, installed dependencies and deployed runtime bytes separately.
Report original size, retained adapter size, removed source, SDK/dependency
addition and net change. Moving application-specific code or retaining a vendored
copy is not a demonstrated footprint reduction.

The November 29 preliminary tracked inventory classified production source as
7,520,303 bytes for MAC, 2,530,823 for WebMux and 5,235,745 for Codex iOS.
These are classification baselines, not final runtime closures. Normalized
20-line comparisons found no MAC/common source and only 11 overlapping windows
between WebMux and Codex iOS. Window byte counts are not unique removable bytes.

No evidence currently establishes a 10 percent per-product reduction. Do not
create a fourth repository solely to meet a percentage on paper. Extract shared
SDKs when implemented adapters establish a coherent shared implementation and
measurements justify it; use one canonical schema and conformance corpus with
version-pinned Go, Python, JavaScript and Swift consumers as appropriate.
Shared credential/ownership semantics can be standardized before secret stores,
native lifecycle engines or transport security code can safely be extracted.

## Delivery and acceptance

1. Commit contract, threat/ownership boundaries and reproducible measurements.
2. Implement bounded provider interfaces and shared conformance cases.
3. Connect WebMux terminal, native Codex and MAC channels with explicit grants.
4. Consume typed fleet discovery and operations in Omni, preserving foreground
   App Attest authorization and active voice/session identity.
5. Verify cross-owner denial, revocation, stale incarnation, cursor changes,
   partial peer failures, duplicate requests and uncertain outcomes.
6. Qualify source and exact runtime artifacts; roll out without interrupting
   existing terminals or restarting shared Codex daemons.
7. Demonstrate actual phone reads and a disposable interaction on all three
   hosts. Operator probes and mock fixtures do not substitute for this check.

### Purpose-bound session credentials

WebMux session-client grants carry explicit scopes, exact runtime audiences
and a required expiry. Scopes are capability names from this contract;
an empty or legacy grant acquires no session access. Only the session router can
accept this credential purpose. It cannot borrow account, federation, native
bridge, coordination or credential-export routes.

Grant metadata can be inspected without returning the credential. Fresh checks
compare the owner, credential epoch, expiry, scope set and audience set. Revocation
or capability edits invalidate an in-flight selection. Purpose and client owner
cannot be changed in place. Native MAC authentication remains MAC's own
principal registry; a WebMux grant does not impersonate a MAC principal.

This is the credential foundation. Provider routing and end-to-end fleet
acceptance must be qualified separately; grant declarations alone enable no
provider access. See common-session-access.md for the implemented routes.


## Negotiated catalog coverage

A session-list client can opt in with
X-Cooperating-Catalog-Coverage: v1. An explicit coverage object distinguishes
complete classification from partial identity availability independently of
pagination:

- coverage.state complete: the bounded source observations were classified;
  a next_cursor can still indicate further pages.
- coverage.state partial with reason identity_unavailable: some native
  identities could not be safely classified. Their IDs, names, paths and counts
  are withheld. An empty final partial page never establishes an empty runtime.

A provider must return unavailable instead of partial rows unless the request
explicitly opted in. Every intermediary must preserve and validate the coverage
object, propagate only the fixed negotiated feature header, and refuse partial
rows for a non-negotiating client. Older intermediaries cannot silently remove
the warning because they do not forward the opt-in. This header grants no
additional authority. Missing coverage on legacy complete-only providers is
not evidence that the provider implements partial catalogs.

The native Codex adapter permits partial coverage only after complete bounded
native scans and trustworthy producer evidence. Per-record private-path
resolution failures remain unprojected; a private projection in either view
excludes that ID completely. Missing/invalid producers or private roots, failed
scans, overflow, timeout and authority loss still withhold the whole result.
Continuation binds private anchors for unverified identities as well as visible
membership. Private root resolution and directory identity are included in the
producer revision. Message/receipt authority and native selection checks are
unchanged.

MAC's current agent-channel catalog remains complete-only; the optional coverage
representation does not require MAC to adopt Codex filesystem semantics or
depend on another product. Capability negotiation remains per operation:
session.list/status plus separately authorized session.message are implemented
for the native Codex and MAC adapters. The broader capability vocabulary does
not imply item, steer, interrupt or event support where it is not advertised.
Those operations remain unsupported rather than being emulated through terminal
input or new permissions.
