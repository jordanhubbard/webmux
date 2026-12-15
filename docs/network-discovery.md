# Network node discovery

Implementation checkpoint for [#631](https://github.com/jordanhubbard/webmux/issues/631).
Full native discovery and agent-workflow acceptance remain open. Authenticated
HTTPS identity enrollment and address reconciliation are implemented.

The [native forged-announcement follow-up](validation/discovery-spoofed-announcement-631-2026-12-05/README.md)
qualifies an already enrolled peer against an actually discovered forged claim
with a different TLS key, including a valid isolated certificate trust control,
zero HTTP/credential delivery, unchanged saved identity and subsequent genuine
port migration/restart on native Linux AMD64/ARM64 IPv4 and dual-stack IPv6.
Other spoofing classes, platform/network and complete workflow requirements
remain open.

WebMux browses `_webmux-node._tcp.local` in the server process, independently of
open browser tabs or optional agent providers. Eligible network listeners also
advertise this service. Explicit `--listen` overrides and loopback-only listeners
remain private. Manage servers shows nearby candidates and can prefill the normal
connection form. A candidate does not become a connected server until the operator
configures the existing authenticated outgoing entry and receiving owner grant.

## Identity and authorization

The private WebMux home gets `config/node-discovery.yaml` on first eligible
startup. Its random 128-bit public ID persists across restarts. Use a separate
home for each server; copying a home also copies its identity. The DNS-SD instance
is `WebMux-<id>`. TXT contains exactly `v=1`, `id=<id>` and `tls=0|1`.
The SRV record identifies the selected HTTP or HTTPS listener's actual port.
Advertisements contain no account, project, session, credential or agent state.

An advertised ID is an **unverified claim**, not proof of identity. Raw candidates
do not authorize session access or change a saved peer. Administrators can use
**Manage servers → Verify identity** on an already configured HTTPS peer. The
receiving server proves possession of that peer's existing owner-grant credential
on a fresh, TLS-bound challenge. The controller pins the persistent node ID,
receiving account and TLS public-key SHA-256 in `servers.yaml`. It refuses a second
entry for the same verified node/account; separate accounts remain distinct.

Choosing **Configure connection** for a discovered HTTPS node preserves its
selected ID as an unverified `expected_node_id` in the saved connection. Explicit
verification must prove that ID through direct hostname resolution or a discovery
address hint. Saving the expectation grants no authority and does not create a
verified pin. Selected connections require explicit verification before HTTP or
WebSocket session access can send their credentials. Renaming a connection
preserves the expectation; editing its URL
clears it. Existing verified pins still apply. Manually entered URLs acquire no
expectation from unsolicited announcements and retain normal TLS/grant enrollment.

The proof request contains a domain-separated HMAC selector and challenge proof,
never the bearer credential. The response HMAC binds a fresh nonce, node/account
identity and TLS exporter material. Every subsequent pinned HTTP or WebSocket
connection repeats the proof on the **same TLS connection** before sending a
bearer credential. A separate preflight connection would leave a verification/use
gap. Relayed responses from another TLS connection, replayed challenges, changed
nodes, accounts or TLS keys fail closed. Requests also name the original node and
account at admission, so reassignment between proof and use cannot expose a
foreign account. The proof grants no additional configuration/coordinator access.

When ordinary DNS cannot resolve a configured discovered hostname, initial
identity verification may use fresh address hints from active, healthy browsing.
The hint must match the configured HTTPS hostname and port. WebMux preserves
that hostname for certificate verification and requires the existing TLS-bound
grant proof and a matching proven node ID before retaining the address. It tries
the existing endpoint first, then at most four distinct address/node hints within
an eight-second operation bound. An announcement never supplies a trusted pin or
changes the configured hostname.

With network browsing enabled, the server reconciles enrolled HTTPS peers in the
background. It prefers a reachable existing endpoint. When that endpoint is lost,
it can try matching candidates and persist a new origin/address only after proof
of the original node, TLS key and receiving account. No bearer credential is sent
while evaluating candidates. Interface policy scopes DNS-SD browsing and
advertising; a routed candidate still has to prove the original enrolled
identity. The original peer/session namespace remains intact;
multiple interfaces do not create extra peers or providers. Concurrent edits,
removals and credential changes refuse the stale update. The loop runs without
an open browser, checks at most four peers per ten-second round, limits a round
to eight seconds, limits each dial/proof to three seconds and tries at most four
candidates per peer. Both peer and candidate windows rotate to avoid a fixed
unavailable/spoofed prefix starving the directory.

HTTPS still validates certificates against the OS trust store and the advertised
hostname, including when dialing a discovered address directly. There is no TLS
verification bypass. Enrollment/reconciliation requires direct end-to-end HTTPS;
a TLS-terminating proxy's different exporter context is refused. TLS passthrough
can retain the end-to-end channel. Certificate renewals using the same key retain
the pin; key replacement or deliberate account/node reassignment requires removal
and explicit enrollment again. Ordinary connection edits preserve the pin.
Manual HTTP peers remain supported as before, but cannot enroll a verified node
identity or migrate automatically. These boundaries are intentional; discovery
must not turn an unauthenticated advertisement into credential forwarding.

## Server policy

Edit `config/node-discovery.yaml`, preserving the generated ID, then restart
WebMux through its normal service manager:

```yaml
version: 1
id: <preserve the generated 32-character lowercase hexadecimal ID>
browse: true
advertise: true
interfaces: []
```

`browse` and `advertise` are independent server-wide controls. `advertise: false`
also disables legacy listener-port advertisements from this service. An empty
interface list uses suitable multicast interfaces; a list such as `[en0]`
restricts both browsing and advertising. A missing, down or non-multicast explicit
interface refuses discovery rather than falling back to all interfaces. Invalid
configuration is preserved and reported; it never generates a replacement ID.

Multicast/socket failures do not prevent HTTP startup or manually configured
peer connections. Discovery requires multicast UDP 5353 on the selected network.
Manual peers remain the fallback on isolated networks. Discovery does not bypass
HTTPS certificate verification, and choosing an HTTP candidate does not check the
connection form's explicit HTTP permission on the operator's behalf.

On macOS, a wildcard listener registers node and legacy listener services with
the system Bonjour API. Bonjour owns the current hostname and its address
records. Registration passes a null host, so this process does not claim the
hostname or create an alias for it. Explicit interface policy becomes native
interface indexes. Stable instance names are not automatically renamed on
collision. Startup waits up to three seconds for registration acknowledgments
after submitting the requests; rejection or a later daemon/socket failure
reports discovery unavailable. Cancellation releases only this server's
registrations. The standalone build remains `CGO_ENABLED=0` using pinned
PureGo bindings; no `dns-sd` helper process is launched. Node browsing uses the
service-record transport described below; host-only listener lookup retains its
existing platform resolver. A concrete listener also uses the service-record
transport to publish replies from its bound address and interface.

On Linux and Windows, WebMux publishes DNS-SD PTR, SRV, and TXT records only.
It does not register the host name and does not answer or announce A or AAAA
records. Avahi, or the platform mDNS responder, remains the hostname authority.
SRV targets still name that host. Generic listener lookup uses an address record
when the system responder supplies one, and otherwise the service response source.
The node browser on every platform keeps the service response source instead:
a hostname A/AAAA record may describe another interface where an explicitly bound
node listener is unavailable. Hostname-only traffic neither moves that node's
endpoint nor refreshes a departed node. Publishing an address record for the hostname is what made Avahi
treat the name as contested and rename the host, for example from
`sparky.local` to `sparky-2.local`.

## macOS Local Network permission

The installed WebMux LaunchAgent needs Local Network access to receive multicast
queries and discover peers. A peer can reach the WebMux HTTPS listener while
macOS blocks discovery traffic.

When macOS asks, allow Local Network access for WebMux if you want it to
discover or advertise on your LAN. To review the grant, open **System Settings →
Privacy & Security → Local Network** and look for the installed WebMux app.
Then check **Manage servers** from a peer on the same LAN. Connecting to a
discovered server still requires normal HTTPS certificate and identity verification.
See [Apple's Local Network privacy guidance][macos-local-network].

[macos-local-network]: https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy?changes=__3

## macOS Application Firewall

If WebMux responds on loopback but a peer on the LAN times out, check the
Application Firewall on the Mac running the server. An inbound connection can
wait for an app-specific firewall decision even after the server has logged its
listening address. This was observed with `com.webmux.server` in the
[macOS LAN comparison][macos-lan].

For a Mac intended to accept connections on a trusted network, review the
entry for the installed `WebMux.app` under **System Settings → Network →
Firewall → Options**. If your administrator permits inbound access, allow that
app and retry the configured HTTPS URL from the peer. Follow the
[Apple firewall settings guide][macos-firewall] on managed or older systems.
Keep the existing certificate validation and peer enrollment steps. Confirm
that the listener is reachable before troubleshooting DNS-SD browsing.

[macos-lan]: https://github.com/jordanhubbard/webmux/issues/1165#issuecomment-7563388897
[macos-firewall]: https://support.apple.com/guide/mac-help/mh34041/mac

## Windows Firewall

On Windows, the system DNS Client and WebMux receive mDNS traffic through
different sockets. Resolving a peer's `.local` hostname can work even when
Windows Firewall blocks inbound discovery for the WebMux executable. A WebMux
browser may also receive replies to queries it sent while inbound queries from
another node are blocked.

On a trusted discovery network, use an inbound application rule for the WebMux
executable and UDP local port 5353. Scope the rule to the selected interface,
network profile, and the peer addresses or subnet that should participate.
Keep the separate HTTPS connection and enrollment controls in place. If local
policy disallows inbound multicast, use a manually configured peer.

In a Windows 11 AMD64 and macOS ARM64 IPv4 test, Windows Firewall blocked the
incoming queries for the Windows discovery fixture. A temporary rule limited to
that executable, interface, and test peer let macOS discover the exact Windows
node with its advertised HTTPS port. See the [LAN test evidence][windows-lan]
and Microsoft's [Windows Firewall filter documentation][windows-firewall].

For reciprocal enrollment, also allow inbound TCP to the WebMux HTTPS listener
from authorized peers. In the Windows 11 AMD64 and macOS ARM64 IPv4 follow-up,
both nodes discovered each other, and Windows could enroll the Mac. The Mac's
connection to the Windows HTTPS listener timed out while a local health probe
succeeded. A temporary rule scoped to the Windows fixture executable, Ethernet
interface, exact HTTPS port and Mac address let both hosts enroll, pin the peer
identity and read session inventory. The rule was removed after the test.
See the [mutual enrollment evidence][windows-enrollment].

[windows-enrollment]: https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7567650365
[windows-lan]: https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7558165133
[windows-firewall]: https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/windows-firewall/filter-origin-documentation#query-user-default

## Host-only listener selection

A bare `.local` host observes listener advertisements for up to three seconds.
If multiple instances advertise different ports for the preferred protocol,
lookup refuses the ambiguity and requests an explicit URL with a port. Equal-port
duplicates remain usable; updates replace the same instance. HTTP still requires
explicit permission. A bounded inventory overflow also refuses selection.
Explicit URL/port inputs bypass this lookup. These untrusted observations never
authorize a node. The [native ambiguity controls](validation/discovery-ambiguity-2026-11-22/README.md)
verify both HTTPS and HTTP refusal separately from exact per-instance discovery.

## Expiry and bounds

Node browsing on all platforms assembles PTR/SRV/TXT records using the service
packet source. It does not wait for hostname A/AAAA records or let unrelated
hostname traffic replace the listener endpoint. macOS retains its one-second
query cadence and native Bonjour publication; Linux/Windows issue idle queries
every 30 seconds. After a configured,
pinned peer fails its existing endpoint proof, reconciliation requests a fresh
query and consumes new observations inside the existing eight-second round.
Refresh requests coalesce to at most one extra query per second per browser;
four peers per round and four candidate probes remain the limits. A discovered
endpoint still needs the original TLS key, node and receiving-account proof
before compare-and-swap persistence. Candidate records expire 90 seconds after their last complete
observation; expiry is applied when receiving an observation or reading a
snapshot. Departure therefore has a bounded delay rather than immediate goodbye
handling. Manage servers rereads candidates every 15 seconds. The registry holds
at most 256 address/instance records, rejects invalid protocol metadata, and
preserves scoped IPv6 link-local addresses. It does not assert complete network
inventory or protection against advertisement flooding/spoofing.

For an explicit IPv6 link-local listener, include the interface zone in
`app.listen_host`, for example `"fe80::1234%enp3s0"`. If discovery has an
interface allowlist, it must include that interface. DNS-SD replies use the
listener address on its bound interface. The controller uses its own receiving
interface for the discovered address and still verifies the configured
hostname, TLS key, node ID and receiving account before admitting peer access.

## Explicit remote-controller platform

The opt-in `webmux/scripts/qualify-discovered-application.mts` keeps Linux ARM64
as its remote-controller default. Select `--peer-platform darwin-arm64` to run
the actual controller on an authorized Mac ARM64 host, with the receiver and
browser on the primary host. Both native OS and architecture are checked before
building or launching a fixture. Run primary-side builds on Madmax under the
fleet policy; no Go or frontend build runs on the remote controller.

```sh
node webmux/scripts/qualify-discovered-application.mts \
  --output /absolute/fresh/private-output --peer AUTHORIZED_MAC_HOST \
  --peer-platform darwin-arm64 \
  --local-bind RECEIVER_LAN_IP --remote-bind CONTROLLER_LAN_IP \
  --local-interface RECEIVER_INTERFACE --remote-interface CONTROLLER_INTERFACE \
  --lifecycle
```

Use the pinned Go1.27.5 toolchain: its process-local `SSL_CERT_FILE` support also
applies on macOS for this module's Go1.27 defaults. The fixture supplies only its
owned CA file and keeps normal TLS/node/account verification. It changes no OS
trust store or Keychain. The Mac controller gets an owned onboarding-skip config
and an ephemeral HTTPS port so it does not claim an installed service's port.

Before signalling or auditing a controller, Linux uses `/proc` executable
identity; Darwin uses the kernel `proc_pidpath` API rather than argv. Darwin's
per-process UDP audit uses bounded `lsof` output and refuses incomplete results.
Both original zero-UDP assertions remain, as do the discovery, migration, refresh
and expiry deadlines. A platform option is not a passing qualification receipt;
retain each actual result, original failure, source identity and cleanup record.

## Validation and remaining acceptance

Recent native results:

| Scenario | Result and scope |
| --- | --- |
| Installed Windows AMD64 receiver and Linux controller | A sandboxed Chromium viewer enrolled the discovered Windows WinSW service over IPv4 and IPv6. The open viewer reconnected to the same ordinary terminal after the HTTPS port moved. A new controller retained the pinned peer. An IPv4 control also read the existing peer with browsing and advertising disabled. [IPv4 receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7573055639) · [IPv6 receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7571859285) |
| Published Windows AMD64 MSI on a separate LAN host | The v1.9.16 LocalSystem service and an independent Linux AMD64 controller discovered each other. Scoped IPv6 link-local enrollment refused unauthenticated requests and a wrong grant. The valid grant pinned the Windows node, account and TLS key. Restarting the installed service on a new HTTPS port preserved that pin and the authenticated session inventory. [Installed-service receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7666220463) |
| Published Windows ARM64 MSI on a separate LAN host | The v1.9.16 WinSW service on Windows 11 ARM64 and an independent Linux AMD64 receiver discovered each other. The receiver verified HTTPS over scoped IPv6 link-local, refused missing credentials and an incorrect grant, and pinned the node, owner and TLS key after explicit enrollment. A service restart on a new HTTPS port preserved the pin and returned the authenticated session inventory. [Installed-service receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7681064951) |
| Installed Developer ID-signed macOS receiver | A private launchd job on macOS ARM64 used the installed v1.9.15 WebMux.app executable with its existing Local Network grant. The Linux AMD64 controller authenticated it over IPv6 and retained the node, account and TLS key after the port moved. A sandboxed Chrome viewer reconnected to the original tmux pane and shell PID. [Signed application receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7666253740) |
| IPv6-only Linux transport | v1.9.7 discovered and authenticated a peer, refused a wrong grant without pinning it, and migrated the verified peer to a new HTTPS port. The two native Linux AMD64 endpoints ran in private namespaces on one physical host, including a control with no IPv4 loopback. A separate Linux ARM64 qualifier enrolled the correct peer on two isolated IPv6 links that reused the same link-local address. [IPv6-only receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7575295964) · [Scoped link-local receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7547560621) |
| Forged advertisement | Native Linux AMD64 and ARM64 peers observed an advertisement claiming the enrolled node's identity and attempted TLS with its wrong-key endpoint. The endpoint received zero HTTP requests and zero credentials. The original pin remained usable through migration and controller restart. [Native receipts](validation/discovery-spoofed-announcement-631-2026-12-05/) |
| Filtered multicast | Isolated IPv4 and IPv6 networks on a native Linux ARM64 host dropped multicast DNS while leaving HTTPS available. The published v1.9.19 server enrolled the explicitly configured endpoint and read authenticated inventory in both tests. Discovery returned after the filter was lifted, with the original identity pin intact. [Qualification receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7701842294) |
| Discovered ordinary agents on physical hosts | macOS ARM64 and Linux AMD64 discovered and explicitly enrolled each other over TLS. Stock Claude Code 2.1.327 in each ordinary shell used scoped MCP with a private loopback model endpoint. The verifier observed an overlapping claim and a busy worker, acknowledged and completed the handoff, and ran a guarded job under the next fence. [Native workflow audit](https://github.com/jordanhubbard/webmux/pull/1176#issuecomment-7567323942) |
| Stock Claude Code 2.1.341 and controller restart | Qualified the same ordinary two-host workflow with real scoped MCP calls, scripted loopback inference and an authenticated restart readback. The completed handoff and historical reservation receipts retained their identities. An additional active reservation kept the same record, fence and expiry across the controlled restart. The version support merged through #1416. [Native workflow and restart receipts](https://github.com/jordanhubbard/webmux/pull/1416#issuecomment-7666528823) |
| Abrupt receiver restart with a live reviewer | A replacement Linux receiver kept its enrolled TLS identity and reopened the same store. Authenticated readback preserved the completed handoff and reservation history. The same live macOS reviewer renewed the original lease after a verified receiver project session reconnected. Renewal was refused before that session was available, and a request naming the exited verifier was refused after membership refreshed. [Restart and refusal controls](https://github.com/jordanhubbard/webmux/issues/664#issuecomment-7666869534) |
| Managed Codex handoff through listener loss and controller replacement | Separate Linux AMD64 and ARM64 hosts discovered each other. Discovery alone left the saved-peer directory empty and session requests returned HTTP 401. Explicit enrollment pinned the node and account. After the recipient acknowledged a handoff, its listener went offline and the sender refused a new handoff. The replacement controller refreshed the original managed worker's grant without a browser. The worker completed the original handoff, and the sender released the original reservation. The manually configured pair passed the same outage controls. [Native two-host result](https://github.com/jordanhubbard/webmux/pull/1532) |

The managed worker remained alive during the listener outage. Recovery after
managed-worker loss, automatic participation across all supported session types,
and the three-host MAC workflow remain covered by the
[automatic coordination requirements](https://github.com/jordanhubbard/webmux/issues/664).
Public macOS signing and notarization remain tracked in
[#1267](https://github.com/jordanhubbard/webmux/issues/1267).

### Earlier component and application qualification

The Windows multicast probes can be run on a native Windows host from
`webmux/server`. Set `WEBMUX_TEST_MDNS_CONTROL` to the connected adapter's
Windows name.

```powershell
$env:WEBMUX_TEST_MDNS_CONTROL = 'Ethernet'
go test -v -count=1 -timeout=30s -run '^TestWindows(ServiceWireDiagnostic|MulticastInterfaceIsolation)$' ./internal/discovery
```

The wire probe checks IPv4 and IPv6 Winsock interface metadata against the
production packet writer. The IPv4 scope probe first confirms delivery on two
interfaces, then verifies in both directions that the allowed query dispatches
and the excluded query is dropped. The scope probe reports a skip when a
second working multicast interface is unavailable. The Windows 11 x64 run used
one Ethernet adapter and the Windows loopback interface. [Native diagnostic receipt](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7702188308)

The [native Bonjour adapter qualification](validation/discovery-bonjour-2026-11-22/README.md)
adds production-component discovery in both directions and simultaneously between
macOS ARM64 and Linux ARM64. The browsers also find each fresh peer's exact legacy
HTTP/HTTPS instance records. Actual local registration conflict and cancellation
controls pass. This does not complete authenticated discovery/enrollment or the
remaining platform and lifecycle gates below. The integrated
[listener-ambiguity controls](validation/discovery-ambiguity-2026-11-22/integration-2026-11-23.json)
now verify typed refusal for competing host-only listeners under both protocol
policies; #660 is closed. Original failed receipts retain their outcomes. Exact
node candidates keep their own instance, ID and port.

The [discovery-driven enrollment qualification](validation/discovered-enrollment-2026-11-23/README.md)
connects actual native mDNS/API observations to authenticated enrollment and the
production background migration timer on macOS ARM64/Linux ARM64. A race-enabled
controller retains the enrolled peer/account/key identity after listener movement
and controller reconstruction; the independent receiver witnesses same-connection
proof before every bearer use. A fresh silent-advertiser control fails at the
discovery gate. These are isolated API components with explicit fixture trust,
not installed-service, OS trust-store, browser or real-agent
acceptance. Full #631 remains open.
The [reverse-role follow-up](validation/discovered-enrollment-2026-11-23/README.md#reverse-roles-and-polling-budget-control)
also qualifies the Linux ARM64 controller/macOS ARM64 receiver direction, with
an independent proof/bearer witness and an explicit silent-advertiser refusal.
Other platform and complete application/workflow acceptance remain open.

The [actual application follow-up](validation/discovered-application-2026-11-23/README.md)
qualifies standalone Linux ARM64-controller/macOS ARM64-receiver startup,
browser-driven discovered HTTPS enrollment, background port migration with the
browser closed, and identity retention through a real controller restart. The
paired changed-node proof is refused without enrollment. It uses isolated
protected homes and process-local Linux fixture certificate trust. Installed
services, OS trust, other native platforms, and real-agent/MAC acceptance remain
separate requirements; #631/#664 remain open.

The [native Linux x86_64/ARM64 application follow-up](validation/discovery-linux-x64-arm64-2026-11-27/README.md)
passes the same protected browser enrollment, background port migration,
controller restart, departure/rejoin and disabled-discovery fallback on two real
Linux hosts. A separate changed-node proof refuses verification without a pin.
The receipt records actual platforms, role-specific image hashes and unchanged
sources. It extends native coverage within those IPv4 fixture boundaries;
remaining platform/network variants and the complete agent workflow stay open.

The [explicit IPv6 endpoint qualification](validation/discovery-ipv6-linux-2026-11-28/README.md)
adds concrete Linux listener-address propagation and the same protected lifecycle
and changed-node refusal on native IPv6 endpoints, with default IPv4 regression
coverage. This is a dual-stack LAN result, not IPv6-only multicast qualification.
The [manual-peer fallback qualification](validation/manual-discovery-fallback-2026-11-28/README.md)
passes explicit browser-driven HTTPS configuration and identity retention through
controller and receiver restarts while requested discovery cannot initialize.
Native IPv4 and IPv6 cases independently verify the absent controller interface,
reported error, empty candidate set and zero owned UDP sockets. This is a real
initialization failure on a working LAN, not multicast filtering or isolated-network
acceptance. Both follow-ups retain the full #631/#664 scope and platform limits.

The [duplicate-host native qualification](validation/duplicate-host-discovery-2026-11-28/README.md)
adds two actual receiver instances with one shared hostname and distinct node IDs,
observed by an independent Linux ARM64 controller. IPv4/IPv6 cases preserve
untrusted candidate separation, empty credential prefill, explicit primary
identity enrollment and independent duplicate expiry while the primary remains
available. Conflicting same-name hosts, forged DNS packets and complete workflow
acceptance remain separate.

Deterministic tests cover malformed/foreign/self announcements, duplicate TXT
keys, unrelated service/domain, credential metadata refusal, invalid endpoints,
unscoped IPv6, address multiplicity, expiry/refresh, concurrent bounded snapshots,
stable policy/identity, interface refusal and administrator-only API access.
Dialog tests verify that discovery prefill neither enrolls nor supplies a
credential, that HTTP permission remains explicit, and that manual management
survives discovery failure.

On 2026-11-21 this Mac's native multicast attempt failed both the unchanged
`TestMulticastAdvertisementRoundTrip` and the new `TestNodeMulticastRoundTrip`.
The former returned its default 8443 rather than advertised 19443; the latter
received no candidate within eight seconds. A diagnostic rerun also failed;
private output is retained in `_build/discovery631/native-debug.log`. No test
assertion, deadline or multicast requirement was relaxed. This is failed local
network evidence, not a native success or an established cause. The same-host
fixture would not establish two-host acceptance even if it passed.

The [2026-11-22 transport diagnosis](validation/discovery-transport-2026-11-22/README.md)
reproduces both failures and adds a bounded, opt-in control using the production
socket setup. This Mac receives IPv4 loopback traffic but times out receiving
its own multicast questions on both physical interfaces and both address
families, despite successful joins/sends. The same Linux binary's physical
interface controls pass on IPv4 and IPv6; IPv6 loopback has a separate send
failure. The complete commands' failed outcomes remain retained. This narrows
investigation below candidate parsing without establishing a cause or changing
network policy. No product binding patch was justified.

A cross-compiled source-bound Linux ARM64 test binary passed on the existing
Sparky worker, including the original listener advertisement and the new node
multicast round trip (no multicast skips). This is a single Linux host with two
isolated endpoints, not cross-host enrollment or Mac acceptance. Its output is
retained privately in `_build/discovery631/linux-native-final.log`; the transferred
binary occupies about 6.3 MiB under the worker's private qualification directory.
No installed WebMux service or active agent was restarted.

The complete frontend suite passes (44 files, 476 tests), as do strict TypeScript
checks, frontend lint/build, discovery/API race controls and targeted Go vet.
Historical full-suite observations retain their original toolchain, source and
fixture boundaries in Git tag `archive/pre-coordinator-removal-20261130`.
They do not qualify the current combined source or close its remaining gates.

The native identity component additionally passes between a macOS ARM64 client
and a Linux ARM64 receiver over a routed connection, using isolated real WebMux
API instances, an ephemeral
fixture trust root and a random temporary grant. It proves enrollment, HTTP use
on the same TLS connection, original endpoint loss, authenticated address/port
migration and controller reconstruction with unchanged peer/account identity.
The receiver records seven proofs and five bearer requests, all on proven TLS
connections. The fixture grant is removed afterward. This does not establish OS
trust-store installation, native WebSocket networking on both platforms, mDNS on
the Mac, installed-package/host reboot, or real coding-agent coordination.
The opt-in harness is `node_identity_network_test.go`; private raw logs and exact
binary digests are retained under `_build/node-identity631/`.

[#631](https://github.com/jordanhubbard/webmux/issues/631) tracks the remaining
platform and network coverage for discovery, enrollment and reconnect. Follow
[#664](https://github.com/jordanhubbard/webmux/issues/664) for automatic session
participation, managed agents and the complete restart and failure controls.
#664 retains the historical requirements from closed #630.

### Discovered native agent pair

For two managed Codex workers on native Linux, run
`TestOfficialManagedCodexAcrossEnrolledNodes` with
`WEBMUX_MANAGED_PEER_INTERFACE` set to the LAN interface on each host. Use
separate private fixture homes, a stock Codex CLI, and the same temporary
`credential` file and manifest exchange as the ordinary-agent fixture below.
Set `WEBMUX_MANAGED_PEER_ROLE` to `sender` and `recipient`,
`WEBMUX_MANAGED_PEER_DIR` to the private control directory, and
`WEBMUX_MANAGED_PEER_BIND` to the concrete address on that interface.
`WEBMUX_MANAGED_NATIVE_PROBE=owner-fixture`, `WEBMUX_CODEX_BINARY`,
`WEBMUX_MANAGED_BINARY_SHA256` and `WEBMUX_NATIVE_FIXTURE_ROOT` select the
isolated managed fixture and its provider binary.

The managed fixture verifies that discovery alone leaves the peer directory
empty and that unauthenticated session inventory returns HTTP 401. It enrolls
the observed endpoint and verifies the pinned node and account, then exercises
project visibility, overlapping ownership, an acknowledged handoff, shared
reservation fencing and unavailable-peer refusal. Both workers use the
coordination grant provisioned at launch, without a browser session.

After the recipient acknowledges the handoff, the fixture closes its TCP
listener and active connections. Copy its empty `listener-closed` file to the
sender's private control directory. Once the retained snapshot expires, the
sender must report the recipient as unavailable with no current snapshot and
refuse a new handoff. Copy the sender's empty `outage-observed` file back to
the recipient to release the rejoin step.

The recipient then replaces its WebMux controller and rebinds the same address
and certificate. The original native worker must receive a current coordination
grant and retain the peer pin, acknowledged handoff and occupied reservation
fence. It completes the same handoff after rejoin, and the sender releases the
original lease. The managed worker stays running throughout this fixture.

Run the opt-in `TestCoordinationNativePairHost` fixture on separate authorized
hosts with isolated WebMux homes. Build the native HTTP API test binary and
production WebMux helper for each host. Put the same temporary grant in a file
named `credential` in each private evidence directory. Use a concrete listener
address, its multicast-capable interface, and `tmux` on each host's `PATH`.
For the coding exercise, use an installed native Claude CLI with the credentials
and permissions of a disposable fixture profile. If it needs a custom
`CLAUDE_CONFIG_DIR`, pass that profile explicitly. The launched shell derives
recovery paths from its private home and cache.

```sh
WEBMUX_NATIVE_PAIR_ROLE=reviewer \
WEBMUX_NATIVE_PAIR_DIR=/absolute/private/evidence \
WEBMUX_NATIVE_PAIR_BIND=LAN_ADDRESS \
WEBMUX_NATIVE_PAIR_DISCOVERY_INTERFACE=LAN_INTERFACE \
WEBMUX_NATIVE_PAIR_HELPER=/absolute/path/to/webmux-helper \
  ./httpapi.test -test.run='^TestCoordinationNativePairHost$' -test.v -test.timeout=12m
```

Use `verifier` on the other host. Exchange each generated `manifest.json` as
the other host's `peer.json`. The manifest supplies the fixture certificate
and expected identity. The endpoint used for enrollment comes from the local
discovery API. The fixture checks that the peer directory stays empty until
explicit enrollment. Each host saves the discovered peer, proves the expected
node and account over TLS, and writes `enrolled.json` before launching its
coding session. Audit both sets of native events with
`scripts/audit-coordination-native-pair.py`.

Set `WEBMUX_NATIVE_PAIR_ENROLLMENT_ONLY=1` on both hosts to run just the
enrollment control. It verifies authenticated session inventory access. Set
`WEBMUX_NATIVE_PAIR_BOOTSTRAP_ONLY=1` instead to continue through the ordinary
local shell launcher without launching Claude. Each shell confirms authenticated
recovery state and reads its own scoped project through the coordination CLI.
Collect `shell-ready.json` from both hosts. After collecting the receipts, send
`POST /_qualification/stop` to each TLS listener using its manifest certificate
and temporary bearer grant. The native event audit covers the subsequent
coordination and handoff.

Set `WEBMUX_NATIVE_PAIR_RESTART_READBACK=1` on the verifier for a full coding
run. After both agents finish and the verifier receives the authenticated stop
request, it reads the completed handoff through the peer API. A new process
opens the same WebMux home and repeats the authenticated read. Collect
`handoff-before-restart.json` and `handoff-after-restart.json` from the verifier.
Both receipts must identify the same envelope, history epoch, and delivery,
acknowledgment, and completion times. This checks persistence of a completed
handoff across a clean WebMux process restart. Also collect
`reservation-before-restart.json` and `reservation-after-restart.json`. The
verifier checks that the original remote reservation and release retain the same
record, fence and history epoch over HTTPS, and that the released reservation
remains historical after restart. Record comparison excludes the authority
clock reading attached to each status reply.

For the active-lease control, also set `WEBMUX_NATIVE_PAIR_ACTIVE_RESTART=1`
on the verifier. After the guarded job, the reviewer must use the scoped
coordination interface to acquire one more lease on the verifier's heavy
worker with request ID `pair-reviewer-active-restart-reserve`. Keep the
verifier available through that grant and leave the lease held in the isolated
fixture. Before and after the verifier process restarts,
its HTTPS status must report the same current grant, record, fence and expiry.
The earlier released grant must still be historical. Both coding processes
finish before restart, so this check covers the lease and its authority state.
