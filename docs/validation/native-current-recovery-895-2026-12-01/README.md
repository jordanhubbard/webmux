# Current combined-source native recovery controls

Production source `27f4471f` includes checked main `8423dea8`, task recovery and
the bounded #922 failure diagnostic. Its original full Make target passes:
1,416 browser cases, 416 frontend cases and 118 helpers (116 pass, two existing
skips), retaining 13 existing optional native integration skips. The complete
log digest is recorded in `full-make-admission.json`.

## Actual continuation and completed-work idle

Four actual installed Codex 0.172 cases cover ordinary turns and persistent
goals, each through planned and crash host-cache loss. The native executable,
version and conversation remain the same; persistent goals retain their goal
identity, while ordinary continuation advances its turn within the same
conversation. The first durable effect is preserved, and native work completes
after recovery. Each case also covers a later task surviving controller failure
with no new native execution or turn, followed by continuation after an unclean
restart. Two completed-cache-loss startups per case stay idle with zero native
execution: eight idle starts in total. Controller settlement, cleanup and
independent checks of recorded survivor process fingerprints pass.

## Actual malformed-cache refusal

Four additional cases cover the same mode/shutdown combinations with an
unfinished task. Only the stopped owned fixture's host cache is truncated;
original bytes are retained privately, with native journal and controller
snapshot unchanged before the fault. Both subsequent planned/crash startups
refuse without native execution: eight refusals in total. The damaged cache,
native journal and first effect remain unchanged, the second effect is absent,
and history plus the truncation diagnostic remain available. Each baseline
positively detects native execution. Cleanup succeeds; two unfinished fixture
goals are paused through the supported native RPC only during cleanup. Root
goal #816 remains active.

## Additional native-context observations

Own-canary journals contain native turn contexts both before and after the
original checkpoint boundary. Model, effort, approval mode and coarse sandbox
policy are identical across those contexts. Detailed permission policy
serialization differs: the initial context contains an exact duplicate
read-only `.codex` entry that later native contexts omit. Removing only exact
duplicate entries while preserving first-occurrence order makes the observed
representations equal; no other entry value or ordering differs. This records
serialization observations, without replacing the original policy requirements
or claiming complete enforcement/parity acceptance.

Thread metadata declares a consistent creator identity, provider metadata and
account-scoped threads across the owned cases. It appears once per thread,
so it does not independently establish the live account/provider identity after
every resume. Raw identities, paths, policy contents and account state are
excluded. Full #761/#787 parity and current native-fork activation remain open.

All eight actual cases use the admitted executable and existing account in
place, on Linux in direct/no-daemon mode, with original harness assertions and
deadlines unchanged. Read-only fleet prerequisite checks found all three WebMux
services healthy and the configured MAC hub reachable; worker holds were
preserved. These do not establish deployed source or fleet workflow acceptance.

Shared-daemon selection, other providers/platforms, actual reboot and
service/package/executable upgrade, broader corruption,
uncertainty/concurrency/manual UI, account/model/catalog parity and full
#895/#909/#911/#912/#816 acceptance remain required. Original #844/#922 causes
are not attributed or repaired by these later passing samples. All 124 indexed
sources and 16 ordered gates remain open. Raw provider journals, task identities,
signatures, caches, snapshots, DBs and traces remain private.

[Subsequent conversation-only recall controls](../native-recovery-recall-895-2026-12-01/README.md)
cover four additional actual cases on the same production binary, preserving
the first failed goal-qualifier boundary assay and its causal correction.
