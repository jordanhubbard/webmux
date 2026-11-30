# Partial branch custody refresh for #816

Pinned main: `49a82205704c1cc963cbfecbb4ce57ade65eefec`. The
[inventory](inventory.json) captures 32 origin refs with commits outside that
main. Twelve entire combined net patches are already reflected in main, as
checked with `git apply --reverse --check --binary` (or an empty net diff).
This is content evidence, not merged ancestry, accepted native behavior or
permission to delete a branch.

For the remaining refs, per-file blob comparisons and selected semantic reviews
separate open PRs, newer controls, removed provider qualifiers and unresolved
work. In particular, the current repository witness tests retain the original
identity, two-second deadline and cancellation checks while requiring the newer
three batched phases; the native federation test already uses underline/v2 and
refuses old/absent/unknown profiles. Those historical implementations are not
restored over the current contracts.

The audit found two historical APT qualification documents missing from main.
They are restored byte-for-byte from `origin/fix/ci-ubuntu-sources-487`, with
source/hash entries in the inventory:
[original checkpoint](../ci-apt-2026-11-18/README.md) and
[original results](../ci-apt-2026-11-18/results.json).
Their pending-hosted and original-platform statements retain their original
source/date. This restoration does not qualify current APT code or rerun those
native controls.

The active [managed-host guide](../../managed-hosts.md) now removes obsolete Rig
activation/setup commands. It retains enrollment, host facts and the historical
remote qualification link. Provider removal through #809 does not implement the
retained native ownership, recovery or remote-host requirements under #816.
The native-bridge research guide also contains historical provider/API language;
its active #803 owner has newer documentation in its separate worktree. That
source is preserved for owner integration instead of being overwritten here.

The installed worktree-location prerequisite was repaired separately with the
supported Literate AI installer from clean source
`307b0f0b73f18eab3d972672e7dc155e6fabf768`. Installed 1.4.0 reports publication
unverified, passes `pip check`, and resolves the canonical WebMux `.worktrees/`
root without PYTHONPATH. The previous 1.0.1 runtime/launcher/manifest and the
installation/location receipt remain private under
`~/.local/state/webmux-release/816-litai-runtime-20261129/`.

This origin-ref snapshot does not complete local/migrated/fleet branch,
worktree, stash or ignored-file custody. The existing native-bridge branch
`integration/803-native-bridge` is retained in its owner's worktree and has no
configured upstream; it is outside this origin-only report. No original ref,
worktree, receipt or owner session was deleted, rewritten or restarted.
