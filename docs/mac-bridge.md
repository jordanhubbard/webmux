# mac bridge

WebMux starts and serves terminals with no mac process and no Postgres. mac-only
controls stay disabled until this node discovers a mac and can read it. Worker
hosts can separately observe their remote hub connection as described below.

## Discovery

WebMux browses the `_mac._tcp` service record. The browse does not register a
hostname and does not publish its own service; avahi on Linux and Bonjour on
macOS remain the hostname authority. The SRV target is only a label. The dial
address is the address on the service response.

A record matches this node when its address is local or its host label is this
machine's hostname. Other macs on the LAN are not treated as the local bridge.
Personality text on the service record is ignored.

mac finds WebMux through the existing `_webmux-node._tcp` advertisement.

## Hermes windows

When the matching mac answers `GET /persona-instances`, the bridge is enabled.
Each active instance's `name` is the Hermes personality. WebMux does not map
hosts to names.

The UI shows one of:

- `mac not discovered`
- `mac discovered, not enabled`
- `mac discovered and enabled`

Opening a personality creates a front-end window labeled `mac session · <name>`.
A personality reported by a peer WebMux opens the same kind of window. The
terminal attaches with `@<peer>/<session>`, which is the existing direct
WebMux-to-WebMux federation path. mac is not in that path.

Peer terminal sessions use that same remote window. They do not require mac.

## Expected fleet result

When those hosts' mac processes report their personalities, the expected names
are:

| Host | Personality |
| --- | --- |
| puck | rocky |
| sparky | natasha |
| madmax | bullwinkle |

That table is the expected report. It is not compiled into the bridge. A host
that reports a different name is shown with the reported name.

## Still to verify on puck, sparky, and madmax

This tree was not able to reach those machines.

1. Each mac publishes `_mac._tcp` (PTR/SRV/TXT `v=1`) without claiming the hostname away from avahi or Bonjour. WebMux does not publish that record.
2. WebMux on the same host matches that record by local address or hostname and reads `GET /persona-instances` without a browser-held mac credential.
3. The UI then reads `mac discovered and enabled`, and opening the session shows `mac session` plus rocky on puck, natasha on sparky, and bullwinkle on madmax — or whatever name that host's mac actually returns.
4. An authenticated peer session from any of the three opens as a direct `@peer/session` window, including while mac is stopped.
5. With mac enabled, a Hermes session reported by a peer opens as that same window, labeled with the peer's reported personality, and the websocket goes to the peer WebMux.
6. Stopping mac disables only the Hermes controls. Terminals, desktops, and peer windows keep working.
7. `avahi` (or Bonjour) still owns the hostname after WebMux starts the mac browse.

## Worker hosts with a remote hub (#848)

A MAC **worker** does not run the hub's HTTP API. Local `_mac._tcp` browsing
cannot connect such a host to its remote hub. Configure a separate read-only
connection on Linux or macOS instead of advertising the remote API as local.

The service operator sets `WEBMUX_MAC_WORKER_CONFIG` to an absolute path to a
private JSON file owned by the WebMux service account (mode `0600`, regular file,
no symbolic or hard links). The file has exactly these five fields:

```json
{
  "schema": "webmux.mac.worker-connection.v1",
  "origin": "https://hub.example.test",
  "worker_id": "agent_example",
  "machine_id": "machine_example",
  "token": "DEDICATED_READ_ONLY_CLIENT_CREDENTIAL"
}
```

Provision a new independently revocable MAC client with **only `read` scope**
using the hub's supported client enrollment flow, and audit its scopes in the
hub's client registry. Do not copy a worker token, administrator credential or
MAC environment file into this configuration. The reader accepts only the
revocable client credential format (`mac_client_`); that format alone does not
prove the scopes, so the registry audit is required. The WebMux adapter does not
inspect those stores. The configured worker and machine IDs are explicit
operator selections; names and DNS advertisements are not enrollment proof.
This node-level observation is visible to authenticated users of this WebMux.

Use HTTPS with an OS-trusted certificate. HTTP is accepted only for a literal
loopback address or `localhost`, behind an operator-owned authenticated transport
(such as an SSH tunnel). A tunnel must verify its host key, bind only loopback,
and run under its own service lifecycle; this feature does not create it.
Remote cleartext HTTP, URL credentials, paths, queries and fragments are refused.
Credentials never follow a redirect or use an ambient HTTP proxy.

WebMux reads just the selected worker and machine, rechecks the association,
requires the trusted machine's hostname to match this host, and rejects deleted,
offline, future-dated or more-than-five-minute-old worker heartbeats. Each read
also verifies that missing and random invalid credentials are rejected, so an
open development API cannot appear authenticated. Connection state refreshes
every 15 seconds within a five-second total request budget. File replacement
rotates credentials on the next refresh; a failed read replaces the previous
connected status. A configured connection takes precedence over multicast,
including when authentication fails; it never falls back to another LAN hub.

The status distinguishes a connected worker, invalid configuration, rejected
credentials, missing registration, identity mismatch, stale worker and unreachable
hub. Only the small worker observation is returned to the browser: no token,
API origin, other worker's task or full agent resources. This is a metadata read,
not caller-principal attestation, project enrollment, dispatch or lease authority.
The UI keeps Hermes attachment disabled until an actual session/lifecycle binding
is implemented and qualified under #664/#675/#678. In particular, a reported
persona name is insufficient permission to create or attach a terminal session.

Worker credential custody is currently supported on Linux and macOS. Other
platforms refuse the configured file until native ACL custody is qualified;
ordinary local-hub discovery remains available. No Windows custody pass is claimed.
