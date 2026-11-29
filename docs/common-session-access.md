# Common session access in WebMux

The versioned /session-access/v1 API implements cooperating-sessions/v1.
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

The Go reservation decoder and exclusion matcher are implemented. Codex and
general HTTP providers, cross-host aggregation and iPhone integration remain
separate work. This source increment is not a deployed fleet acceptance claim.
