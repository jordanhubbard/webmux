# Recovery candidate integration with checked main

PR #914 merged at `8dddf0dd` after all 22 applicable checks passed. Its only
skipped check attaches release artifacts. Synchronized canonical main is clean,
with no upstream divergence, and its tree exactly equals tested input head
`1479282f`. This component merge closes no issue or #816 gate. Exact-main hosted
qualification remains separate from the head checks.

Recovery candidate `4874b319` incorporates that checked main without conflicts.
Both startup-input epoch/queue guards and task-recovery controls are retained.
Complete race suites and vet pass for recovery, session, terminal, coordination,
HTTP API and Git observation. Every maintained strict TypeScript project passes.
A fresh dependency installation and lock identity check pass, and the original
low-threshold audit reports zero vulnerabilities. The known old recovery-branch
dependency audit failure remains retained; integrating main brings the already
checked compatible dependency repair into this candidate.

These are local integration results. Native conversation/task/cache/persistence
receipts for runtime source `19887c4c` retain their original boundaries and are
not promoted to the changed combined candidate. Current full Make, native
provider and supported-platform/review/merged-main/release acceptance remain
required. The #922 failure-only snapshot diagnostic and its original native
failure remain retained. Its local pass is not attribution or repair.

PR #920 now targets main. A merge-tree check proves retargeting preserves its
tested `8c309ca6` result. That source passes the original full Make and all 120
native Windows AMD64 coordination repetitions, with 397 bounded stage records
and independent artifact/head/merge-tree verification. Remaining current-head
checks still gate merging. The #921 fixture repair and #844 stage diagnostics
are not yet included in this recovery candidate.

All 124 indexed sources, all 16 ordered gates and every original requirement
remain open. No operator service, native user conversation, owner worktree,
dispatch hold or credential policy is changed by this source integration.
