# Native forged-announcement refusal

At source `50a9a853cce3c81e5d6d2405c5a0bffc99e827b3`, the protected
Linux AMD64 receiver and independent Linux ARM64 controller pass both IPv4 and
IPv6 cases of `--spoofed-announcement`. IPv6 uses explicit ULA endpoints on a
dual-stack LAN. [The receipt](receipt.json) binds the source, native images,
private evidence hashes, six checks per case and completed cleanup.
[#631](https://github.com/jordanhubbard/webmux/issues/631) and
[#816](https://github.com/jordanhubbard/webmux/issues/816) remain open.

## What the native cases prove

The original browser first discovers and explicitly enrolls the real fixture
receiver. After the browser closes and that receiver stops, an independent
adversary advertises its public node ID with its own listener and TLS key. It
receives no grant or copy of the enrolled private key. Its actual multicast
PTR/SRV/TXT packets contain no hostname address records or credentials.

The controller must discover that exact forged claim within eight seconds.
A remote TLS-only positive control establishes that the adversary's certificate
is valid for the fixture hostname under the controller process's isolated trust
bundle. No operator/OS trust store changes. A later TLS attempt from the positive
control's routed source must be observed within 20 seconds; simply publishing an
unreachable service cannot pass. Per-run salted source fingerprints correlate
the attempts without publishing addresses or assuming that a listener address
is also its outbound source address.

Every sample requires the original saved directory, URL and verified identity,
session access refused with 502, and zero HTTP requests, Authorization headers,
proxy credentials or cookies at the adversary. Another ten seconds of samples
must retain those invariants. Thrown observations remain failures even if a
later polling sample succeeds. Both cases then stop the adversary and pass the
original real-receiver port migration and controller restart assertions. All
four cleanup actions complete and tracked source inventories remain unchanged.

The adversary is an opt-in compiled Go test fixture with a 60-second owner
lifetime. Its private observations contain counters and salted source
fingerprints, never request bodies/header values or raw addresses. Ordinary
package tests do not start it. Five incompatible scenario combinations and a
synthetic supplied-grant control refuse before output creation. Windows ARM64
and Darwin ARM64 fixture images compile with the expected architectures; those
are compile controls, not native platform execution.

## Retained first outcomes

The first IPv4 attempt at `5c85c144` failed the unchanged eight-second candidate
predicate. Its response-only publisher had not supplied the assumed unsolicited
announcement stimulus. The corrected fixture explicitly emits its forged
service records; production discovery behavior and all existing bounds stay
unchanged. No retrospective packet capture or original delivery cause is
claimed.

The first IPv6 attempt at `49a7b023` discovered the forged claim and passed its
actual TLS trust control, but its counter restricted to the configured controller
listener address remained zero. It did not qualify a post-control attempt. The
corrected source correlates routed sources instead: the final native IPv6 case
observes later attempts from the control source while the original exact-bind
counter remains zero. Both failed receipts, logs, source inventories and complete
cleanup remain retained; neither failure is reported as a refusal pass.

## Reproduction and remaining acceptance

Use project-qualified Node/Go tools on PATH, prepared dependencies, installed
Chrome, authorized native Linux ARM64 SSH access and fresh private output:

```sh
PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH=/PATH/TO/INSTALLED/CHROME \
  GOMAXPROCS=2 GOFLAGS=-p=2 node webmux/scripts/qualify-discovered-application.mts \
  --output /YOUR/PRIVATE/NEW/OUTPUT --peer AUTHORIZED_LINUX_ARM64_HOST \
  --local-bind RECEIVER_LAN_IP --remote-bind CONTROLLER_LAN_IP \
  --local-interface RECEIVER_INTERFACE --remote-interface CONTROLLER_INTERFACE \
  --spoofed-announcement
```

For the IPv6 case use explicit native ULA/global endpoints and `--ip-family ipv6`.
This scenario is separate from lifecycle, duplicate-host, manual fallback,
changed-node proof and migration-after-refresh modes. Run the original lifecycle
regression separately. Repository quality checks and normal review/integration
remain required; follow the qualifier's existing local-only `[skip ci]` policy.

This proves one forged-claim/wrong-key refusal class. Same-key/account/relay
attacks, arbitrary malformed/stale packet classes, isolated multicast, multiple
physical interfaces, IPv6-only/scoped networks, other native platforms,
installed services and automatic real-agent/MAC coordination retain their own
acceptance requirements. All139 source objects and all16 ordered release gates
remain retained; no full discovery, coordination or release completion is
claimed. Raw homes, certificates, grants, addresses, screenshots and logs stay
private. No installed service, network policy or real account changed.
