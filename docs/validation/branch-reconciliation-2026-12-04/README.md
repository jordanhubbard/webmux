# Selected branch reconciliation for #816

This source audit compares seven retained source/ref families with frozen main
`6737d354cb5a61f1431b57ef9c77e8e12f960fbd`.
[source-map.json](source-map.json) records exact tips and relevant blob IDs.
A missing individual patch match or an unmerged ancestor does not establish
that a feature is absent. No ref, worktree, working change or receipt is deleted.

| Retained source/ref family | Disposition and evidence |
| --- | --- |
| `origin/feat/cli-manage-and-arrival-events` | Delivered by merged PR #932, whose recorded head is the retained tip. All three production files and the original arrival-event tests are byte-identical on reviewed main. Management tests add the Windows original-stop refusal; later documentation retains the CLI contract and extends routing/idle-timeout behavior. |
| `origin/fix/native-federation-profile-484` | Main preserves v2 negotiation/rejoin/status/owner assertions and absent/unknown/v1 refusals. Only comments and equivalent local names differ. No new native Windows result is inferred. |
| `origin/fix/relay-system-ca-549` | The four legacy relay fixture/evidence paths are absent under explicit owner decision #846, delivered through #849. Old source/evidence remains in Git history. This supersession does not satisfy retained native recovery/transport requirements. |
| `origin/integrate/roadmap-qualification-452` | The original worker-admission documentation blob is byte-identical on main. This is source delivery, not fresh worker authority or native acceptance. |
| `origin/diagnostics/windows-source-sampling` | Main preserves original one-invocation sampling, package concurrency, AMD64 race, deadlines and no retry. It adds exact-source/architecture and repository/phase/reuse evidence. ARM64 remains explicitly non-race; diagnostics do not attribute the original failures. |
| `origin/fix/ci-ubuntu-sources-487` | Current helper/workflow preserves enabled signed-source selection and original configuration, with subsequent refusal/CI-context guards. Historical receipt bodies remain exact archived blobs. The lost regression controls are retained under #950; PR #951's proposed12 controls pass unchanged native Ubuntu22.04/24.04 signed-update/failure/refusal workflows. That change is not yet on this reviewed main; integration remains required. |
| Original native bridge patch at `14dcd1fd` | All99 original patch paths exist on main:74 identical blobs and25 individually reviewed deltas. Useful bridge source is delivered through #868, with stronger captured-launch/snapshot/revocation checks, presentation additions, bounded native transport and accepted obsolete-interface removal. This covers the bridge patch only; other history and dirty/ignored data on the same refs remain open. |

The bridge source map binds every original/current blob and the25 review notes.
It distinguishes stronger guards and native additions from the narrowly accepted
#846 removal. Physical phone/native consumer acceptance under #803 remains
required; neither source preservation nor green component tests establish it.

The complete local/origin/migrated/fleet branch and worktree audit remains open,
including other individual patches and all uncommitted/ignored data and live
session custody. All16 ordered #816 gates remain open. These are source-bound
dispositions, not claims that old ancestry was merged or the release is ready.
