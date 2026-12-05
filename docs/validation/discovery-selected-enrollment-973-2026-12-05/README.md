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
