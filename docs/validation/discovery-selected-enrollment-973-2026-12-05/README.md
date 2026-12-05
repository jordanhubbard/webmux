# Selected discovery identity on direct hostname enrollment (#973)

The clean unchanged native Mac-controller negative at
`bc6fe58b83cb757e1d619d8a184b9f4e917d97c0` passes initial discovery and direct
TLS, then fails the original verification502 assertion with actual204. The
fixture has changed only its owned receiver's configured node ID; the running
advertiser retains its startup identity. All original assertions and deadlines
remain. Cleanup completes for all three resources. Original log SHA256:
`097936cf97e04c26d7b50e00c66fcd9b378e34d0d4f99ae54b6e6fda18c1f8f8`.

A read-only inspection of the retained controller configuration confirms a
saved identity matching the changed receiver ID, differing from the originally
selected advertisement. It does not merely infer a pin from HTTP204. Raw node
IDs, addresses, credential/config files and private logs remain private; the
[sanitized receipt](receipt.json) retains the comparisons and hashes. TLS and
grant proof still occur; this result does not establish unauthenticated access.

Source trace shows `ServersDialog` discovery Configure pre-fills the hostname
URL without retaining the selected claimed ID. A successful direct TLS/grant
proof in `proveEnrollmentPeer` returns immediately. Only its discovery-address
fallback compares the claimed ID to the node proof. Native direct hostname
resolution therefore exercises a different path from the retained successful
Linux refusal. This is a product gap; the original negative is not reclassified
as an intended success or replaced by a unit/API-only check.

The next repair must preserve the operator's selected expected node through
explicit enrollment on both direct and fallback paths. A selected claim is
still untrusted and grants no authority. Unsolicited/stale/spoofed discovery
claims must not impose an expected identity on a manually entered peer. Keep
existing TLS/node/account/credential/pin/CAS/duplicate and edit semantics, then
qualify the original complete native refusal/no-pin, positive lifecycle and
unavailable-discovery/manual fallback plus relevant quality/current-head/main
gates. No repair is implemented in this receipt.

This appends source139 with all previous138 objects/non-issue metadata unchanged
and all16 ordered release gates still unchecked. The Mac-browser service-record
repair's positive eight-check lifecycle and five-check manual fallback remain
separate. #972/#631/#664/#816 remain open. No installed service/session/account,
OS trust/network policy, MAC authority, signing or disk cleanup changes occur.

## Candidate implementation

The selected HTTPS ID now travels from Configure through the editor, save API,
private configuration and read API as an unverified expected node. Both direct
and address-hint challenges request that identity, and the client also checks
the authenticated response so a peer cannot ignore the expectation. Candidate
fallback refuses other claimed IDs when an operator expectation exists. Manual
URL enrollment does not derive an expectation from network observations.

Name-only edits preserve the saved expectation; URL edits clear it. Existing
verified pins survive clearing the expectation. Invalid IDs, HTTP expectations
and conflicts with an existing pin are refused. The expectation participates
in the existing exact-configuration compare-and-swap boundary. It never replaces
a verified node/account/TLS pin or supplies a credential.

Focused server regression cases cover direct selected/mismatched/manual proof,
address-hint proof and conflicting candidates, saving/readback/name/URL edits,
existing pins and a concurrent selection-only edit. A server returning another
node with a valid TLS channel HMAC is refused by the client. Frontend cases cover
selection save, URL clearing and name preservation; the complete server dialog
suite passes29 tests. Strict compiler checks cover all five maintained projects.
Complete original native refusal/lifecycle/manual fallback, full Make, current-head
CI/review/integration and actual-main acceptance remain required. Original
failures and all139 requirement objects/all16 ordered gates remain retained.

Review also covers pending selected peers before explicit verification. They
now refuse HTTP and WebSocket session access locally, before contacting the
receiver or sending a credential. Manual peers without an expectation retain
the original behavior. The pre-guard regression makes both transport attempts
and returns the existing TLS-refusal502; that result is retained as a missing
local gate, not evidence that TLS was bypassed or a bearer reached the fixture.
The corrected test requires the explicit503 verification gate, zero receiver
requests, no implicit pin, and normal session access after explicit enrollment.

The initial selected-expectation candidate3eff1115 passes all five original
application scenarios: Mac/Linux expected changed-node refusal502/no pin, both
eight-check lifecycles and Mac five-check unavailable-discovery/manual fallback.
Those clean-source results remain scoped to3eff. The session-access guard adds
a further candidate change and requires fresh native/current-source checks.
The separate virtual response-check mutation is detected by the regression:
removing only the client comparison admits another valid channel-proof node.
No repository source is modified by that diagnostic.

The final guard is centralized in ordinary peer lookup, so saved-connection,
native-session, common-peer and browser session consumers share the same
verification requirement. The explicit enrollment handler alone reads the
pending configured grant to construct its TLS challenge. Outgoing node-scope
headers also withhold the bearer for any pending selection. A retained
pre-centralization regression detects ordinary/native lookup, saved metadata
and header paths; the final regression also confirms explicit verification
restores normal access. Manual peers and already verified pins retain their
existing paths. The previous4e native five-case suite and complete HTTPAPI
race/plain/vet/frontend lint pass remain scoped to4e, not this final change.

## Final runtime qualification

Clean unchanged `fbcc50e72a981261b613f9ef3ddffad80bfe6211` passes complete
`make test lint` with clean before/after state and unchanged HEAD/source (log
SHA256 `37e729eb09d90f9c61038d98789e37c32484bf2d56f0ad345af1d6cfa94fce33`).
All seven native scenarios have their expected results: Mac/Linux eight-check
IPv4 lifecycle, Mac five-check unavailable-discovery/manual fallback, both
original Mac/Linux changed-node refusal502/no pin, plus the native Linux
eight-check IPv6 lifecycle and IPv6 refusal502/no pin on a dual-stack LAN.
Each retains its original command predicates/deadlines, source inventories and
three completed cleanup operations. Negative commands deliberately exit1 only
after the expected refusal/no-pin assertions. No original failure is erased.

Windows AMD64/ARM64 HTTPAPI test binaries cross-compile; these builds are not
native Windows runtime or two-host acceptance. Actual Mac execution uses
Madmax-crossbuilt application binaries, with no Puck compilation or OS trust
change. Native Mac builds, IPv6-only/scoped networks, Windows two-host, actual
agents and complete parent acceptance remain separate. Current final hosted
checks, review, integration and actual-main proof are still required. All139
source objects/non-issue metadata and all16 ordered unchecked gates remain.
