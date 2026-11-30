# Managed hosts with webmux-client

`webmux-client` is an optional, user-managed program for a machine you access
through WebMux. It connects **outward** to the WebMux server. The server never
starts it, contacts its machine directly, or opens an inbound port there. An SSH
terminal works normally without a client. Client enrollment requires WebMux's
local user authentication mode; the Host control appears on SSH tiles when that
mode is enabled.

## Connect a host

1. On a macOS or Linux source checkout, run `make install`. It builds only
   `webmux-client` and installs it to `~/.local/bin` (override with
   `CLIENT_BINDIR=/your/bin`). Add that directory to PATH if needed. Or copy
   `bin/webmux-client` (or `bin/webmux-client.exe`) from a client-only native
   bundle to a directory on PATH. The combined bundle also includes the client.
   None of these installation methods starts or enrolls it.
2. In WebMux's Managed host dialog, copy the displayed client command. It uses
   the browser's current origin by default; edit **WebMux URL reachable from
   this host** when the client reaches the server through another address. On
   that machine, run the copied command. On first use, it prompts for a WebMux
   username and password in the terminal. It stores a private, revocable client
   credential and prints a one-time pairing code. Do not put a password,
   browser token or client credential on the command line. For HTTPS, the URL's
   hostname must be covered by the server certificate. If the server is on an
   explicitly trusted cleartext network, `--allow-insecure-http` permits
   `http://`; HTTP exposes login and client credentials to that network.
   A bare `WEBMUX_HOST` discovers the server's advertised port. On the local
   network, WebMux advertises its active HTTP and HTTPS listeners with multicast
   DNS. The client prefers HTTPS unless `--allow-insecure-http` is passed. For
   routed hosts, publish a DNS SRV record
   at `_webmuxs._tcp.WEBMUX_HOST` for HTTPS or `_webmux._tcp.WEBMUX_HOST` for
   HTTP. The SRV target must be `WEBMUX_HOST`; HTTPS still validates that
   hostname against a certificate trusted by the client. Without an
   advertisement, the client tries the older
   default HTTPS port 8443, or HTTP port 8080 when `--allow-insecure-http` is
   explicitly passed. An explicit URL or `WEBMUX_HOST:PORT` bypasses discovery.
   Linux clients resolve `.local` server names with multicast DNS even in the
   static native build. The client and server must be on a network where mDNS
   multicast is reachable; use a routable DNS name when crossing network
   boundaries. TLS verification continues to use the original server name.
3. In WebMux, open an SSH tile for that machine and click **Host**. If the
   connection is not yet saved, click **Save this host**. Enter the pairing code
   under **Link client**. The binding belongs to the authenticated WebMux user.
   If the browser uses `localhost`, replace the displayed WebMux URL with the
   server address reachable from the remote machine before copying the command.
   Other SSH tiles opened with that saved host ID show the same managed-host
   status. Source IP addresses and editable terminal titles are never used to
   decide identity.
4. The Host dialog shows the client's reported OS, architecture, CPU count,
   optional one-minute load and last check-in. **Refresh host facts** asks the
   connected client over its outbound channel. **Unlink host** preserves the
   client registration; **Revoke client** closes its connection and invalidates
   its stored credential.

The first pairing code expires after 15 minutes. On the remote host, run
`webmux-client --server https://WEBMUX_HOST:8443 --pair-code` to print a fresh
one from the saved credential. Use the same `--allow-insecure-http` option if
the initial connection used HTTP. The credential lives in the user's config
directory in a private `webmux-client/<server-hash>.json` file. Protect that
account and file; if it is copied elsewhere, revoke the client in WebMux.

The client reconnects after transport loss. `--background` detaches it from the
launching terminal and writes errors beside its identity file. For sustained
operation after reboot, the user may instead run it under their chosen launchd,
systemd or Windows service manager. Shell startup files can spawn duplicate
instances; use a user service if automatic startup is wanted.

## Protocol and lifecycle boundaries

The protocol is versioned. The server accepts one current connection for each
client ID, stores only a hash of its long-lived credential, and uses the
client-initiated WebSocket for bounded host-fact requests. Facts are observations
from that machine, not proof that a coding provider is ready or has recovered.

<a id="relationship-to-rig"></a>
<a id="observe-existing-rig-seats"></a>
<a id="remote-rig-qualification"></a>

## Retired Rig observation

Agent Deck and OpenRig integrations were removed in PR #809. The client no
longer accepts `--observe-rig`; the old Rig inventory, seat-opening workflow and
`make install-agent-deck` target are unavailable. Use the ordinary SSH terminal
and host-fact workflow above. See [provider removal and saved-session migration](openrig.md).

The [historical remote Rig receipt](validation/remote-rig-2026-11-17/receipt.json)
retains its original macOS ARM64/controller and Linux ARM64/guest boundaries.
It describes the removed read/attach integration, rather than current support or
authenticated coding recovery. The old guide is retained at
[source 49a82205](https://github.com/jordanhubbard/webmux/blob/49a82205704c1cc963cbfecbb4ce57ade65eefec/docs/managed-hosts.md).
Native conversation, ownership and remote/reboot acceptance remain under
[#816](https://github.com/jordanhubbard/webmux/issues/816) and its active recovery
follow-ups; removal does not complete those requirements.
