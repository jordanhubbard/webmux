# Historical branch diagnostics

These are frozen diagnostic workflow definitions retained while reconciling the
repository's local and remote branches under #1654. They describe their original
candidate source, platform, fixture and assertions. They are historical evidence,
not current release gates or a claim that the current source passed those tests.

The original tips and cumulative histories remain in the integration ancestry.
[The branch inventory](../../validation/branch-reconciliation-2026-12-29.json)
records their refs, source commits and baseline comparisons. Recover the complete
original diagnostic using `git show <tip>:<path>` or an isolated checkout of that
tip. A frozen workflow may intentionally select an older candidate; do not copy
it over a current CI workflow to qualify a release.

Current admission remains defined by [the release gate inventory](../../release-gates.md).
The independent official OpenCode lifetime workflow remains opt-in. Source and
runtime tests added during reconciliation are exercised on the combined candidate;
original historical receipts keep their original source attribution.
