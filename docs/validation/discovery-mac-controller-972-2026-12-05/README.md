# Native Mac controller service discovery (#972)

Clean `0c59534a2d10a23acec334d5eee2490c8ef13c00` fails the original eight-second
initial discovery predicate between an actual Linux AMD64 receiver and Darwin
ARM64 controller on their shared physical LAN. All18 matching-identity candidate
snapshots are empty; no lifecycle check passes. All three cleanup operations
complete and tracked source remains clean/unchanged. The original log SHA256 is
`6d55ea1dd2ca61e9a472d159ae9a96f5debb54760347e11f14291fad5e0b6dd6`.
The same source's Linux-controller default passes all eight original checks.

An owned native control reuses the exact original receiver binary in a fresh
copied private home; the failed-run home is retained. The native Darwin browser
and an independent multicast reader receive the real receiver's service
PTR/SRV/TXT response. Before an explicit hostname question, one owned service
packet is observed within the original eight seconds but Pion emits zero events.
At eight seconds the diagnostic asks the real system responder for its hostname
A/AAAA records: Pion emits two events at approximately8.0047s. No address record
is forged or published, and no hostname/network policy changes. Pion's pinned
`pendingInstance.isComplete` requires SRV, TXT and an address, while its browse
loop asks only PTR. The explicit hostname question is a causal diagnostic,
not a passing original application test or an extended acceptance deadline.

The first passive-reader control had no visible service packet within eight
seconds and one after8.414s; Pion emitted none and no hostname question was sent.
It is retained as limited evidence, separate from the paired explicit-PTR
control. The initial Python runner failed before starting any process because
the selected interpreter lacked PyYAML; the dependency-free runner is retained.

A fresh randomly named service native regression publishes only PTR/SRV/TXT
and calls the production `StartNodes` browser. On unchanged pre-repair Darwin
source it fails its three-second deadline with no transport error. The test
binary is cross-built on Madmax and executed on Puck; no Puck compilation runs.
No real hostname address can satisfy this fresh fixture. Original logs, binary
hashes, private source/home inventories and all control outputs remain private.

The candidate uses the existing service-record assembler for node browsing on
macOS, preserving that platform's one-second cadence, native Bonjour publication,
explicit interface policy and independent closure of browsing and publication.
Linux/Windows retain their30-second idle cadence and existing transport.
Hostname-only records cannot replace or refresh a node endpoint. Candidate
claims still grant no authority; TLS/node/account proof and enrollment remain.
No original qualifier predicate or timeout is changed.

The [sanitized receipt](receipt.json) retains the original and native controls.
Corrected full native lifecycle/refusal/manual fallback, Linux regression, full
quality gates, current-head hosted checks, review/integration and actual main
remain required. This adds source138 without changing any preceding137 object
or non-issue metadata; all16 ordered release gates remain unchecked. Native
macOS builds, Windows two-host, IPv6-only/scoped networks, actual agents and
complete #631/#664/#816 acceptance remain separate. Installed services, user
sessions/accounts, OS trust, MAC authority/signing holds and disk artifacts
are unchanged.

The same native regression on the candidate passes in0.01s with no skip and
confirms closure/refusal of further refresh requests. Discovery and coordination
race tests pass. This proves the focused service-record regression only; complete
application/current-head/main requirements above remain pending.

## Complete candidate application results

Clean unchanged `bc6fe58b83cb757e1d619d8a184b9f4e917d97c0` passes all eight
original native Mac-controller lifecycle checks, including expiry, rejoin and
policy-disable zero-owned-UDP assertions, plus all five unavailable-discovery /
manual-peer fallback checks. The original default Linux ARM64-controller
eight-check lifecycle also passes. All three scenarios retain exact predicates
and deadlines, source inventories and three completed cleanup operations each.

The original native Mac changed-node refusal instead fails: verification returns
204 where its unchanged assertion requires502, and the actual saved pin matches
the changed receiver ID. The [distinct #973 receipt](../discovery-selected-enrollment-973-2026-12-05/receipt.json)
retains that result. Successful discovery and lifecycle do not qualify this
negative; #972/#631/#664/#816 remain open. No unchanged retry or relaxed refusal
is admitted. The next repair must preserve explicit selected identity on direct
hostname enrollment while retaining manual URL semantics.

The platform audit's initial native Python-child unit correctly refuses a
framework launcher whose declared executable differs from the kernel image.
The revised test uses Node's actual executable and retains kernel-path checking;
its two native Mac tests pass with no skip. Neither executable ownership nor
the two original zero-UDP assertions is relaxed. Raw preparation failures and
positive logs remain retained privately.
