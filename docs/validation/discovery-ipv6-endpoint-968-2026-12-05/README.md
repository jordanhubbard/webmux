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

## Candidate controls and per-packet source repair

The first candidate `62e6f34d` passes the original eight-check native IPv6
lifecycle, the eight-check IPv4 lifecycle and the expected IPv6 changed-node
refusal, with clean unchanged source and complete cleanup. All original
qualifier bytes remain unchanged. A first attempt stops before native execution
on frontend preparation while Make reinstalls dependencies in the same worktree;
that failure is retained separately. Subsequent native execution uses its own
registered worktree. Windows AMD64/ARM64 and macOS ARM64 discovery tests compile;
those builds do not establish native runtime acceptance.

Review adds a direct unicast service question control. It fails on `62e6f34d`:
the additional address-bound UDP socket receives the question but has no reader.
That socket could also divert hostname questions from the system responder.
The actual negative source/log remains retained. Passing lifecycle checks do
not establish this missing behavior.

The revised candidate sends with per-packet source/interface selection on the
existing wildcard discovery sockets, preserving unicast reception and system
hostname authority. It retains the validated explicit listener IP, assigned
interface and advertisement family; wildcard browsing and record contents are
unchanged. Unicast replies retain hop limit/TTL255. Unix uses x/net ancillary
data; Windows uses Winsock packet-info with Go's `WriteMsgUDP` /
[`WSASendMsg`](https://learn.microsoft.com/en-us/windows/win32/api/winsock2/nf-winsock2-wsasendmsg).
No extra socket is allocated. Policy disablement retains normal socket closure.

The retained direct unicast regression now passes in discovery race tests.
A real local packet control also verifies source IP/port, refuses another
interface, checks service-only records and proves socket closure; out-of-scope
listeners are refused. The original candidate negative, original ULA failure,
all native positive/refusal controls, source hashes and cleanup remain in the
[sanitized receipt](receipt.json). The source-bound revised observations below add two-host/native/Make evidence;
current-head hosted, broader platform, review and actual-main checks remain required.
All 137 requirements and 16 ordered release gates remain open.

## Revised native evidence and unit isolation

Clean unchanged `050ac948` passes the complete original IPv4 and IPv6 eight-check
lifecycles between native Linux AMD64 and ARM64 hosts. The IPv6 changed-node
control returns the expected verification502, saves no pin, deliberately exits1
and completes cleanup. Complete `make test lint` passes on that exact source
with unchanged HEAD and clean before/after state (log SHA256
`be7286970cb579c6ad6f0b23d9bfd3e22916fe3e8d1411d5ab8ab95665325cf4`).
All original qualifier bytes, assertions and deadlines remain unchanged.
Windows AMD64/ARM64 and macOS ARM64 discovery test binaries compile only.

Native Puck packet-source controls pass for both IP families. The initial raw
shared-port unicast unit instead receives a system Bonjour response containing
hostname addresses. A paired control retains the two-second deadline and proves
that response does not describe the owned instance; no owned reply arrives.
Both failures remain retained. Native macOS node publication delegates to
Bonjour; this raw shared-port unit cannot establish its behavior.

The unit now owns a loopback socket/port and exercises the production read loop
and per-packet source writer. It still requires the exact owned PTR instance,
source IP/port, service-only records and reader/socket cleanup under the original
two-second deadline. A first fixture-close ordering failure is retained; cleanup
now cancels before closing the reader. All discovery race tests pass with that
fixture. Four actual native macOS ARM64 packet/unicast/scope/cleanup controls
pass using the same test source and production Go. The binary is cross-built
on Madmax; no build runs on Puck. Installed service PID70593 remains running and
unchanged before/after each native observation. This unit does not establish
native Bonjour registration, full macOS application, signing or fleet admission.

The final tracked test file matches the qualified owned-socket test bytes;
production Go remains byte-identical to `050ac948`. Original actual-port5353
lifecycle and failure controls remain separate from these isolated unit tests.
Current-head hosted checks, normal review/merge and actual-main validation remain
required. Full #631/#664/#816, IPv6-only networks, scoped-link-local and all137
source requirements with16 ordered release gates remain in scope.
