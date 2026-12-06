# Local MAC bridge

Each WebMux connects to the corresponding MAC service on the same host. MAC
services own coordination with their MAC peers; WebMux services own communication
with peer WebMux services. WebMux does not connect to a different host's MAC hub
as a substitute for a missing local MAC service.

```mermaid
graph LR
  WA[WebMux A] <--> MA[Local MAC A]
  WB[WebMux B] <--> MB[Local MAC B]
  WA <--> WB
  MA <--> MB
```

WebMux starts and serves terminals without MAC or Postgres. MAC-only controls
remain disabled until the local MAC interface is available and readable.

## Local discovery and identity

WebMux browses `_mac._tcp`. It does not advertise that service or register a
hostname; avahi on Linux and Bonjour on macOS remain the hostname authority.
The SRV target is a label, while the response address is the actual dial address.

A selected address must belong to a local network interface. A matching hostname
alone cannot authorize a remote address. A loopback advertisement must also name
this host, since another machine's loopback refers to that other machine.
Multiple IPv4/IPv6 addresses for the same service are coalesced. Distinct local
service instances, ports or TLS policies are treated as conflicting observations.
Personality text in discovery records is ignored; it supplies no authority.

The bridge distinguishes:

| State | Meaning |
| --- | --- |
| `local_service_missing` | No usable MAC service was discovered on this host, including when only peer advertisements were seen. |
| `local_service_ambiguous` | Conflicting services match this host; no candidate is selected. |
| MAC discovery unavailable | Multicast browsing failed. This does not imply that MAC itself stopped. |
| Discovered, reader authorization required | A local service replied with HTTP 401/403. A supported scoped local reader connection is required. |
| Discovered and enabled | The matching local MAC supplied a valid persona-instance report. |

Discovery identifies a candidate, not an authenticated project/task/worker
binding. Authentication and authorization remain the local MAC service's
responsibility. Credentials must not enter browser state. Do not disable MAC
authentication or copy worker/admin credentials to make discovery appear healthy.
The current discovered reader does not manufacture such credentials.

MAC discovers its local WebMux through the existing `_webmux-node._tcp`
advertisement. Neither side assigns personality names from hostnames.

## Hermes and peer WebMux windows

The bridge reads `GET /persona-instances` from the selected local MAC. Each
active instance's reported `name` is the displayed personality. A discovered
record alone is not a native session lifecycle binding or permission to launch a
replacement conversation. Native attachment acceptance remains separate.

Peer personality information is obtained from the peer **WebMux**, which reads
its own local MAC. An opened peer terminal attaches through `@<peer>/<session>`
over direct WebMux federation. Terminal bytes do not traverse a MAC service.
Ordinary peer terminal windows remain usable when a MAC service is stopped.

## Local service prerequisite on every fleet host

A MAC worker process that only calls a remote hub does not supply this interface.
Its corresponding host-local MAC service must expose and authenticate the local
bridge API, and own whatever MAC peer communication is needed. WebMux must not
open its own remote-hub connection to compensate, advertise a remote API as local,
or start a second competing hub/database on the worker.

The missing local service interface and native fleet qualification are tracked in
[#992](https://github.com/jordanhubbard/webmux/issues/992). This prerequisite is
not satisfied by a healthy remote hub, worker registration, an SSH tunnel or a
working CLI. Existing project/account/session enrollment and native approval
holds remain in force.

## Qualification

For each host, verify:

1. Its local MAC publishes `_mac._tcp` with valid PTR/SRV/TXT `v=1` records and a
   dial address belonging to that host, without taking hostname ownership.
2. Its local WebMux can read the local API through the supported scoped reader;
   denied or revoked authorization remains visibly unavailable.
3. The displayed personality comes from that local MAC's report. A peer-only
   advertisement never causes a MAC API read or enables local controls.
4. Missing and conflicting local services are reported separately. A local
   service with multiple address records remains one candidate.
5. A peer personality is queried through peer WebMux and terminal traffic uses
   direct authenticated WebMux federation.
6. Stopping local MAC disables only MAC controls; terminals, desktops and peer
   terminal windows survive. Restarting MAC does not replace native conversations.

Private fixtures can set `WEBMUX_MAC_DISCOVERY_DISABLED=1` to suppress the
independent MAC browse and any MAC API reads. The bridge reports `disabled`;
ordinary WebMux peer discovery remains enabled. This is an explicit disable
control, not a connection or authentication workaround. Production local MAC
discovery is enabled by default.

The former worker-to-remote-hub reader configuration is no longer consumed by
WebMux. Retained historical receipts describe their original topology only; they
do not establish acceptance of this local-service contract.
