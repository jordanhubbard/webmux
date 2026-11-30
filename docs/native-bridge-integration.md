# Native bridge integration boundaries

WebMux provides built-in terminal coordination. A native client must use the
current server contract and the authenticated owner's supported capabilities.
The broader versioned native bridge and actual mobile-consumer acceptance remain
open under [#803](https://github.com/jordanhubbard/webmux/issues/803).

## Existing interfaces

| Interface | Current meaning | Boundary |
| --- | --- | --- |
| `GET /api/sessions` | Lists the authenticated owner's saved terminals. | A terminal is not a coding conversation, goal, task or readiness receipt. |
| `GET /api/coordination` | Lists built-in WebMux terminals grouped by saved display label. | Administrator access is required in authenticated mode. Labels do not establish repository or worker identity. |
| `POST /api/coordination/attach` | Reopens an owned built-in terminal window. | Reopen is separate from process creation, recovery and reviewed native tmux attachment. |
| Scoped `webmux coordinate` CLI/MCP | Session-bound peer context, claims, messages and reservations. | Preserve capabilities, original lease/fence, account/project scope and uncertain-delivery semantics. |
| `GET /api/federation/sessions` and allowlisted federation terminal operations | A configured incoming grant selects an existing local account. | A terminal grant does not authorize settings, credential administration or arbitrary-path proxying. |

The current route authorities are [server.go](../webmux/server/internal/httpapi/server.go),
[coordination_inventory.go](../webmux/server/internal/httpapi/coordination_inventory.go)
and [federation.go](../webmux/server/internal/httpapi/federation.go).
See [session coordination](session-coordination.md) and [federation setup](server-federation.md).

## Remaining native contract

A native bridge must bind versioned operations to server, owner, target,
capability and freshness. Saved SSH selections must remain server-side; export
neither login state nor saved secrets. Handle partial-peer failure, reconnect,
revocation, changed bindings and uncertain writes without duplicate dispatch.
Actual supported native/mobile consumer acceptance is required. A synthetic
client, private test credential or healthy endpoint is not that acceptance.

Keep existing conversations and lifecycle owners intact. Credential sharing is
separate from coordination and does not require MAC. The credential-hub work in
[#802](https://github.com/jordanhubbard/webmux/issues/802) still requires actual
supported consumers and three-host rotation/replay/revocation/offline controls.

Historical source-bound bridge investigations are retained unchanged in Git tag
`archive/pre-coordinator-removal-20261130`; [the history index](validation/history-index.json)
provides exact evidence blobs. Current release acceptance remains in
[#816](https://github.com/jordanhubbard/webmux/issues/816).

A third-party URL, module, executable or manifest cannot register an arbitrary
provider through the current API. A future Codex iOS bridge plugin can consume
existing WebMux APIs without adding a dynamic code loader or making the bridge
another lifecycle owner for an existing provider.

## Identity and action semantics

Keep the owning server, account, provider and returned session/seat ID together.
Treat provider IDs as opaque. An editable title, project label, terminal output,
registered workspace or current directory is not authoritative conversation
identity. Native project `runningCount` counts connected terminal transports; it
does not prove that coding agents are executing, ready, idle or completed.
Provider activity and attention fields remain observations, not goal authority.

Native/federated terminal messaging writes bracketed-paste input followed by Enter.
It can become a shell command or an answer to a different prompt if the target is
wrong. The native response is `202`, `queued: true`, `processed: false`: admission
to terminal input, not task execution or completion. Messages are not idempotent;
there is no durable native inbox or processing receipt. After ambiguous delivery,
retain uncertainty and require a fresh explicit decision rather than automatic
retry. Structured provider send IDs/status must retain that provider's meaning.

The bridge must not infer structured Codex transcript, approvals, goal controls,
turn identity or completion events from a terminal or from a provider's presence.
Those remain capabilities of the actual runtime/provider, not WebMux terminal
transport. Shared-agent identity/event bridging is separately tracked by
[#246](https://github.com/jordanhubbard/webmux/issues/246).

## Authorization choices still to design

The ordinary coordination APIs use an existing account JWT and, in authenticated
mode, administrator authorization. Trusted `auth.mode: none` permits anonymous
host control and is not a proposed authentication strategy for a phone bridge.
Federation uses a private, configured incoming grant and existing account owner.
It is narrower in API reach but still broad terminal-control authority for that
owner. Neither surface currently supplies adapter-specific consent, read-only
coordination access, capability-scoped grants or per-action approval authority.

Before storing or using a WebMux credential, choose and review a bounded model:

1. Select an explicit WebMux origin, expected server/owner and contract. Use
   verified HTTPS, or a separately reviewed private loopback/tunnel boundary;
   preserve WebMux TLS verification and the phone bridge's existing pairing and
   App Attest protections. Never copy phone credentials into WebMux or expose
   WebMux service credentials to the phone/browser/transcript.
2. Decide whether the first adapter is read-only. Document exactly which existing
   credential would authorize it and whether its broader authority is acceptable.
   If least-privilege consent needs new WebMux grant scopes, implement and test
   those scopes upstream before declaring the adapter available.
3. Make observation, terminal attachment, terminal input, provider launch/restart
   and structured runtime operations independently visible capabilities. Default
   to observation; require fresh target identity and explicit action consent.
4. Define server/contract compatibility and capability negotiation. Coordination
   reports a contract string; the health endpoint alone is not a version or
   capability handshake. Do not assume every installed release has this surface.
5. Define credential revocation, adapter disablement, stale snapshot rejection,
   cancellation, bounded responses and unavailable/partial observation. Disabling
   the adapter must not stop an unrelated terminal or coding agent.

The research found no need to change current runtime behavior merely to document
this boundary. Any scoped-grant or handshake change is a separate implementation
with its own public issue, source review and qualification. Do not bypass the
current guards to make a prototype appear connected.

## Qualification before connector availability

Historical controlled-integration measurements remain in the archived source
referenced above. Current connector admission retains the native, account,
federation, revocation and device requirements below.

For the future connector, retain exact WebMux and bridge source/runtime identities
and prove:

1. Allowed observation versus denied write/foreign-owner/provider actions using
   the chosen consent model, including real credential revocation.
2. Fresh immutable target selection, reconnect without duplicate providers, stale
   or changed identity rejection, bounded response parsing and partial failures.
3. Non-idempotent/uncertain terminal sends with no automatic replay, plus distinct
   queued, processed and completed states where the actual provider supplies them.
4. iPhone/bridge/WebMux integration with the existing pairing, device-owner lock,
   foreground/background, transport loss and reconnect controls intact. Use owned
   disposable sessions; never test mutations in a person's active conversation.
5. Any upstream scope/handshake changes against negative and mutation controls,
   independently reviewed before activation.

Do not reuse the old Host sessions client activation as current support. That
client was removed in WebMux PR #163; the newer coordination/federation surface
above is a different contract. Connector implementation and physical-device
acceptance remain pending in the Codex iOS roadmap.


## Native bridge implementation in progress (#803)

The source candidate adds a deliberately separate saved-connection catalog.
`GET /api/saved-connections` projects saved host and key selection metadata for
an authenticated local account. Controller administrators can request a peer
catalog through `GET /api/servers/SERVER_ID/saved-connections`; the fixed receiver
route is `GET /api/federation/saved-connections`. Neither route exports private
key paths, key bytes, passwords, passphrases or arbitrary catalog extensions.

Both outgoing peers and incoming grants have an explicit `saved_connections`
permission, defaulting off. Existing terminal grants acquire no metadata scope.
Ordinary edits preserve a previously selected permission; changing an outgoing
credential/endpoint without an explicit selection clears it, as does changing an
incoming receiving owner. Catalog revisions are opaque, server-generation- and
owner-bound HMACs over current stored selection metadata, not bearer capabilities.
Pinned peer responses must retain the enrolled receiving account.

This is an implementation increment for #803, not an available phone connector.
The subsequent source candidate below adds saved-SSH creation, purpose-scoped
native grants and fresh terminal bindings. Installed-fleet and physical-phone
qualification remain unfinished. The existing terminal/account and credential-export boundaries remain
in effect. No deployed service or actual credential configuration is changed by
these source changes.


### November 28 scoped native bridge candidate (issue803)

The unpublished candidate adds an expiring `kind: native-bridge` grant linked to
one existing administrator account. The Manage servers dialog creates, disables,
and revokes these grants without returning stored credentials. The purpose and
receiving account of an existing native grant are immutable. Ordinary incoming
server grants cannot use native routes; native grants cannot borrow account,
configuration, coordination, or legacy federation routes.

The fixed `/api/native-bridge` namespace exposes the descriptor, configured server
directory, per-server sessions and saved-connection metadata, saved SSH creation,
and terminal attachment. Named targets require the opaque directory
`X-WebMux-Target-Revision`; configuration, credential and controller-boot changes
invalidate it. Successful HTTP and WebSocket responses identify the receiving
controller account in `X-WebMux-Native-Account` (base64url UTF-8). This prevents
a retained credential from silently selecting another account.

Terminal handshakes use the scoped bearer header, with no account-ticket
conversion or query bearer. Each input/output forwarding step rechecks authority.
Native viewers accept only bounded input, resize and focus frames; they cannot
toggle transcript logging or invoke arbitrary account APIs. Viewer count, frame
size and writes are bounded. A terminal write is not an execution receipt, and
uncertain input must never be replayed automatically.

Saved SSH scope remains explicit and defaults off in outgoing peer entries,
incoming peer grants and the native bridge grant. Enabling it permits selection
and use, never key/password export. Creation accepts a saved catalog revision,
host ID, optional stored key ID and terminal dimensions. It rejects address,
password, command and other overrides. The owning server captures host fields
and the selected key path from the validated snapshot for the first launch;
the broker does not reread a changed host/key ID while dispatching that launch.
Immediately before the first launch, the server revalidates both the incoming
grant and the captured connection/key selection. Catalog revisions bind the
coherent configuration snapshot and observed write history, so an in-process
edit followed by restoration also requires a fresh selection. This does not
claim to detect external edits wholly restored between observations.
Pending or rejected scoped first launches cannot be replayed by controller
restoration. An authorized ordinary SSH process gains normal persistence only
when it is published; common original operations remain non-replaying.
Creation may return `connecting` or `error`; it does not prove authentication.

Native terminal inventory uses the `webmux-native-sessions/v1` envelope with
100 rows per page and an explicit `next_cursor`. Cursors bind membership, grant,
account and server boot; changed membership requires refresh. Each row and SSH
creation receipt contains an opaque `session_revision`. Attach requires this
value in `X-WebMux-Session-Revision` in addition to the controller target revision.
The receiving broker checks the selected live run generation atomically for
join, input, resize and focus. A restarted job cannot inherit an old viewer's
input. These proofs are freshness checks, never independent bearer authority.

At this component boundary, 561 race-enabled tests pass in the affected Go
packages with the supported Node24 subprocess environment, and 26 server dialog
tests pass. The production frontend build passes. A disposable two-server test
using the production executable and real OpenSSH verifies saved-key
authentication, terminal input and executed output, with no catalog credential
export. It also verifies stale catalog refusal without creation, stale execution
proof refusal, and receiving-grant revocation closing the viewer and rejecting
further input. These checks do not establish native renderer compatibility, the
configured fleet, actual phone access, or deployment. No existing grant was
automatically upgraded and no running operator service was changed.

## Local build79 integration with the deployed credential hub

The native phone adapter is integrated with canonical main37493b3c, including the
credential-hub implementation and the native-provider working-directory fix.
Native terminal grants cannot enable credential-hub sharing; their purpose,
account, expiry and terminal/saved-SSH permissions remain separate. Existing
credential epochs, vault initialization, receiving grants and frontend hub controls
are preserved. Ordinary terminal viewers retain main's peer-comparison semantics;
native viewers additionally fence every selected peer configuration revision.

The original integration branch records 655 backend race checks (nine existing gated skips),
503 frontend tests, all five TypeScript projects, full repository lint and the
production frontend build. These source checks do not establish production
activation or physical-phone interaction. The original branch's recorded local deployment waiver retains its original
scope. Current-main admission and actual device acceptance remain required.

## Current-main reconciliation

The integration candidate combines original bridge source
`14dcd1fd389a5231d7d89d872e5d1a1b36444d7a` with main
`61f739221b08486bbd2571a23bfea53fec423a00`. It preserves current opaque saved
metadata and external tmux bindings, and adds original-admission provenance and
scoped common/native bridge state. The current sole built-in coordination
provider remains WebMux.

Original branch measurements above retain their original source boundaries.
The reconciled candidate still requires current-source tests, security and
platform checks, and the original native/mobile consumer acceptance in #803.
No installed runtime or active conversation is changed by preparing this source.
