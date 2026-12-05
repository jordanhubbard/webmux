# Native IPv6 bound endpoint discovery failure (#968)

The clean `85345465` two-real-host lifecycle run fails the original eight-second
initial discovery predicate. Native Linux AMD64 and ARM64 applications use
explicit same-subnet ULA IPv6 listener addresses on a dual-stack LAN. In all
18 observations, the exact receiver node has one IPv4 and one scoped IPv6
link-local candidate, neither matching the selected ULA listener. No lifecycle
check passes. Direct TLS and UI enrollment are not reached. This is not an
IPv6-only network test.

The [sanitized receipt](receipt.json) binds source, logs, observation counts and
complete cleanup. Raw addresses, candidates, generated credentials, homes and
binaries remain private. Source stays clean and unchanged. The original exact
endpoint predicate and deadline remain intact; no fallback or retry erases it.

Current custom transport publishes service PTR/SRV/TXT records without claiming
hostname A/AAAA ownership. Its assembler falls back to packet source addresses
when an authoritative hostname address has not been observed. This source
trace motivates controls; it does not establish native ULA reachability or
justify changing the fixture. An additional actual-original-binary transport control starts a fresh copied
private home, retaining the original failed-run home. Native ARM64 TLS reaches
the ULA listener; both originally advertised address shapes refuse connections
to that same port. Cleanup exits normally with no owned survivor. This isolates
an advertisement/listener mismatch rather than unavailable ULA transport.
`StartNodes` validates `ListenAddress` but discards its returned IP before
starting the custom service transport. No product repair is implemented yet.

[RFC 6762 section 11](https://www.rfc-editor.org/rfc/rfc6762.html#section-11)
distinguishes local-link multicast responses from unicast source-prefix checks;
[RFC 6763 section 5](https://www.rfc-editor.org/rfc/rfc6763.html#section-5)
describes service resolution. A repair must retain system hostname ownership
and interface scope while making the advertised endpoint match the served
listener. Existing native Windows/macOS and IPv6-only/scoped-link-local gates
must remain explicit; this Linux control cannot qualify them.

The source inventory appends #968 as requirement 137 without changing any of the
preceding 136 objects or non-issue metadata. All 16 ordered release gates remain
open. Original #631/#664/#816 acceptance, scoped-link-local, IPv6-only networks,
other native platforms and actual-main verification remain separate. Installed
services, real accounts, network policy, MAC authority and sessions are unchanged.

## Bound-source repair candidate

The custom node transport now retains the validated explicit listener IP. Its
advertisements use a separate source-bound UDP sender on that assigned address,
scoped to the selected interface and listener address family. This avoids
relying on source-address control messages that x/net ignores on Windows.
Wildcard advertisements and browsing retain their existing behavior. The sender
closes with the discovery transport; the disabled policy adds no sender.
Unavailable family/interface scope fails closed. Service records remain
PTR/SRV/TXT only, without hostname address claims or credentials.

A native local wire control verifies the selected source IP/port, refuses a
reply on another interface, checks service-only records and proves sender
closure. An out-of-scope listener acquires no sender. Discovery race tests pass;
complete original IPv6 lifecycle, native refusal controls, full current-head
checks, other-platform evidence and actual-main qualification remain pending.
The original failure and transport controls above remain unchanged.
