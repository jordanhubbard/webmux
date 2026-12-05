# Combined discovery qualification (#970)

Normal merge `c8cb88b0` combines repair component `50856ccc` with main `e92060e6`.
Its tree matches the previously predicted `ee7ec371`. Production Go and tests
are byte-identical to the component; the qualifier exactly matches main,
including #967's optional refresh control. All137 criterion objects and metadata
match main. All84 original assertions and35 timing/passed lines remain, with
all16 ordered release gates open. No feature is dropped to retain an older pass.

Complete `make test lint` passes on clean unchanged exact `c8cb88b0` (log SHA256
`7d254038b925b4a967980acad4483fba8c3c1e4d144532983f11aa5ef05fa50d`).
Four native controls run sequentially from a separate clean worktree, preserving
source and successful cleanup:

- Explicit IPv4 endpoints: all eight original lifecycle checks pass.
- Explicit ULA IPv6 endpoints on a dual-stack LAN: all eight checks pass.
- Migration after a fresh IPv4 observation: all eight checks pass under the
  unchanged original migration predicate and deadline.
- Changed-node IPv6 proof: expected verification502/no identity pin; its command
  deliberately exits1 and cleanup completes.

The [sanitized receipt](receipt.json) retains source, times, checks, hashes and
refusal fields. Raw addresses, candidates, directory records, generated
credentials and owned fixture homes/binaries stay private. The source-bound
component508 Windows ARM64 native-server step passes its full server-package
command, but the overall workflow was still running at observation. That does
not establish combined-head native Windows or complete platform admission.

The separate [replacement timing control](../discovery-replacement-timing-965-2026-12-05/README.md)
reproduces a transport-only20-second failure with late delivery at the next
30-second query. Passing standard-namespace controls do not explain the original
4a failure or erase that new negative. #965 remains open; no timing repair is
included in #970. Original #968 and all earlier failures stay retained.

Current final-head hosted/review and actual-main validation remain required.
Broader #631/#664/#816, IPv6-only/scoped-link-local, native application/consumer,
MAC authority, recovery, security, signing and release gates remain separate.
No installed service, real account, user session, MAC dispatch, network policy
or disk cleanup changes occur.

The original508 component cohort subsequently completes all20 applicable checks
(only optional release attachment skipped). Its retained Windows ARM64 artifact
pins the exact508 source and native Arm64 OS, and reports explicit pass events
for all four source/interface/unicast/IPv6 packet controls. This supplements the
earlier step observation; it does not admit the combined or final current head.
Fresh hosted checks are required when the combined source advances draft970.
