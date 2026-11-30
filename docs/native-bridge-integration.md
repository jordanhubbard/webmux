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
