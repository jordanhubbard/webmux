# WebMux session coordination

WebMux is the default and sole coordination provider. Its server owns a durable,
opt-in ledger in Agent coordinator mode; ordinary supported terminals discover their scoped
interface through WebMux. There is no external coordinator selector, adapter,
installation target or provider-owned project inventory.

See [native orchestration coverage](native-orchestration.md) for the essential
goals, concrete implementations and tests, removed-reference dispositions and
remaining execution/recovery gaps.

## Interfaces and authority

The Coordination tab lists the authenticated owner's WebMux terminals by saved
project label. Reopen changes an owned window's visibility; it does not start a
coding conversation or restart an external process. A label is presentation
metadata, not verified repository membership or execution authority.

Eligible ordinary sessions receive a private coordination locator and the
`webmux coordinate` CLI. Qualified native CLI aliases can expose the same scoped
operations through MCP. The ledger records session identity, verified execution
host/project context, advisory claims, acknowledged messages and fenced worker
reservations. Browser closure does not remove server-owned membership.

Local session observations and authenticated SSH/mosh execution-host observations
remain distinct. A controller-side directory cannot establish a remote project's
identity. Same-account/project checks, expiring capabilities and explicit incoming
peer grants constrain cross-node context. Discovery advertisements contain no
credentials and do not enroll or authorize a peer.

See [the session coordination contract](session-coordination.md) for operations,
limits, retry/uncertainty semantics, SSH setup and supported native boundaries.

## Lifecycle and persisted state

WebMux preserves ordinary terminal ownership and retained history. Unrecognized
saved session metadata remains private and prevents an ordinary automatic launch.
An eligible saved tmux attachment requires separate owner review of the current
native destination. Approval is bound to its route, process/session incarnation
and execution scope; a name or stale saved record is insufficient.

Broadcast recipients are explicit WebMux session IDs. Shared titles, labels,
working directories or historical metadata never group recipients automatically.
After selection, newly opened windows stay unselected until the user chooses them.

## Shared project execution

[MAC project coordination](mac-project-coordination.md) describes the intended
optional shared execution authority. Canonical project/account/session bindings,
worker/task admission, review/publication and three-host acceptance remain open.
A discovered service, successful registration transport or healthy endpoint does
not establish those joins or authorize a task. Preserve the current owner holds
and native approval policies.

## Acceptance and historical evidence

Current work is tracked in [#816](https://github.com/jordanhubbard/webmux/issues/816).
Full real-agent discovery, handoff, restart/reboot recovery and supported-platform
acceptance remain required. Unit tests and synthetic transports do not prove them.

Historical integration evidence is retained unchanged by Git tag
`archive/pre-coordinator-removal-20261130`. The [historical source index](validation/history-index.json)
identifies exact Git blobs. Those records are not current setup instructions or
acceptance of current source.
