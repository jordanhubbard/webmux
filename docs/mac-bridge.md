# mac bridge

WebMux starts and serves terminals with no mac process and no Postgres. mac-only
controls stay disabled until this node discovers a mac and can read it.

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
