# Preserve the newer unfinished native turn

Source review and controlled journal fixtures reproduced an ordering defect in
`461035cd`: after an older turn starts and a newer turn starts, a delayed
`task_complete`, `turn_complete` or `turn_aborted` for the older turn replaces
the newer unfinished checkpoint. The completion forms mark the wrong task
complete; the abort pauses it. That can hide newer work from automatic recovery.
This is a controlled reproducer, not an observed native-provider delay claim.

Production `050db1e8` binds turn-end events to the latest observed turn identity.
An older end still contributes to the authenticated source bytes/digest, while
the newer task's identity, status and start boundary remain unchanged. A matching
new completion still ends that task. Existing malformed/unknown, goal, recording,
pause, provider/executable identity and intent boundaries are retained.

The frozen old production parser fails all six added subcases: three observer
ordering controls and three authenticated persisted-RPC/action controls. The
corrected source passes them, including exact new-task intent consumption and
duplicate refusal. Complete seven-package race suites and vet pass. These are
synthetic causal controls; native journals were not altered to inject delays.

## Current-source regression qualification

The original full Make passes on clean source `050db1e8`: 1,416 browser cases,
416 frontend cases and 118 helpers (116 pass, two existing skips), retaining 13
existing optional native integration skips. Fresh lock/audit controls pass with
zero reported vulnerabilities. Admissions retain the complete log digests.

Four actual installed Codex 0.172 Linux direct/no-daemon cases cover ordinary
turns and persistent goals through planned/crash host-cache loss on the changed
binary. Each preserves the first durable effect and same native conversation,
executable and version; persistent goals retain their identity. Later work
survives controller failure with no new native execution or turn, then continues
after provider loss and an unclean restart. Conversation-only random-value
recall is exact and uses no tools; the value is absent from project files and
prior tool records. Eight completed-cache-loss startups stay idle with zero
native execution. Cleanup succeeds, and independently checked recorded survivor
process fingerprints are gone. These actual cases check normal native recovery
and recall; the delayed older-event mechanism is established by the separate
frozen-parser/RPC controls above. Raw provider state and identities stay private.

Earlier corruption, pause, stale snapshot, invalid-signature, enclosing-turn
qualifier failure and refresh controls retain their recorded source boundaries.
Current-source hosted/native platform, normal shared-daemon/native selection,
other providers/OSes, real reboot/service/package/executable upgrades, broader
persistence/corruption/concurrency/uncertainty/manual UI, account/provider/policy
parity, authority/fleet/cluster and release acceptance remain required. All 124
indexed sources and all 16 ordered gates remain open; this closes no issue.
