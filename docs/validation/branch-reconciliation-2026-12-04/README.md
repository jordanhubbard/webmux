# Selected branch reconciliation for #816

This source audit compares three retained historical refs with main
`6737d354cb5a61f1431b57ef9c77e8e12f960fbd`.
[source-map.json](source-map.json) records exact tips and relevant blob IDs.
A missing individual patch match or an unmerged ancestor does not establish
that a feature is absent. No ref, worktree, working change or receipt is deleted.

| Historical ref | Disposition and evidence |
| --- | --- |
| `origin/feat/cli-manage-and-arrival-events` | Delivered by merged PR #932, whose recorded head is the retained branch tip. All three production files and the original arrival-event tests are byte-identical on current main. The management test adds the Windows original-stop refusal case; subsequent documentation preserves the CLI contract and extends owner-message routing and idle-timeout behavior. |
| `origin/fix/native-federation-profile-484` | Main preserves the v2 negotiation/rejoin/status/owner assertions and absent/unknown/v1 refusals. Remaining differences are comments and an equivalent local profile alias. This comparison provides no new native Windows execution result. |
| `origin/fix/relay-system-ca-549` | The four changed legacy relay fixture/evidence paths are absent under the explicit owner removal decision #846, delivered through #849. Preserve the old source/evidence in Git history; restoring the fixture would contradict that decision. This supersession does not satisfy retained native recovery or transport requirements. |

The complete local/origin/migrated/fleet branch and worktree audit remains
open, including other individual patches, the native bridge semantic delta,
uncommitted/ignored data and live session custody. All16 ordered #816 gates
remain open. These are evidence-backed dispositions for the named refs, not
claims that their old commit ancestry was merged or that the release is ready.
