# Legacy snapshots and automatic executable identity

Review of PR906 source88a4bdfc found an additional #907 boundary: an ordinary
unfinished task could pass automatic eligibility with missing/v0/v1 native
configuration. Its native preflight then resolved the replacement shell's PATH,
probed that CLI and accepted its version/help output. The captured conversation
alone did not establish the original executable. A controlled local replacement
reproduces that behavior on frozen old production; it is not an authenticated
native-provider qualification or an activation of another installed runtime.

Automatic task eligibility now requires a valid v2 configuration, including its
original executable path/digest. Broker startup, same-task refresh, worker
preflight and intent consumption already share this predicate. Unbound snapshots
remain readable; their unfinished boundaries and explicit manual controls are
preserved. No automatic preflight/probe/consumption is allowed. The dialog explains
that the old session does not identify its runtime and requires a manual choice.
Explicit manual legacy recovery retains its existing PATH compatibility, without
claiming original runtime parity. Bound configurations retain existing preflight
and execution digest rechecks, conversation, model/profile/policy and intent rules.

The permanent regression controls cover four eligibility refusals (missing,
v0, v1 and malformed v2), three worker preflight/consumption refusals, a controlled
replacement CLI that automatic preflight must never probe, and three broker
startup refusals that retain manual availability. The bound eligibility and actual
explicit manual preflight remain positive controls. All four test functions fail
against frozen old production and pass on the correction; no real model/account
is represented by the controlled version/help fixture.

The [source contract](source-contract.json) verifies that automatic eligibility
is the only changed backend production function and all other task.go bytes are
identical. Manual resume/execution implementations are unchanged. Synthetic
positive fixtures now record their own tiny file's identity and retain it across
lifecycle reopening; those files are metadata only and are never native providers.
[Original control preservation](original-assertions.json) compares per-function
Go AST multisets of if conditions and fatal/error/skip calls: all409 original
occurrences remain. Existing task/revision/goal/account/privacy/deadline and
uncertain/consumed-intent controls are preserved. No original timeout, assertion,
package concurrency or native inventory is removed or weakened.

Initial local attempts exposed positive fixtures without the newly required
identity. A new legacy fixture also changed metadata without changing its host
revision, so the broker correctly retained previously authenticated bound state;
it now starts with legacy metadata before its first observation. Those authoring
failures are retained. They are distinct from the frozen-old production defect.
[Validation](local-validation.json) records passing complete recovery/session race
checks, vet, complete plain server/VT/cell suites, frontend/helper checks, final
strict types and the focused profile/UI controls. Final integrated Make, actual
native continuation on the corrected source, all current native checks,
review/integration, exact-main and full #907/#895/#816 acceptance remain required.

The [original complete Make pass](baseline-full-make.json) and two additional
[actual native manual profiles](baseline-native-manual.json) belong to88a4bdfc,
before this correction. They cover ordinary-task/crash and native-goal/planned
cache loss on installed Codex0.172 Linux direct/no-daemon, completed-idle startup,
manual browser restore and exact tool-free recall. Both owned controllers exit,
cleanup has no errors, and an independent readable same-user process scan finds
no owned conversation/project/controller footprint. Those are useful bounded
results, not repair of the legacy case or acceptance of other manual states,
providers, shared daemon, OSes, reboot, upgrades, uncertainty, release or fleet.

#907 remains open. All125 release sources and16 ordered gates remain required;
#921 retains its separately verified status. Original native failures, owner
sessions/WIP, account state and fleet holds remain preserved. Raw journals,
objectives, recall values, account/cache state and process traces stay private.

Corrected41bf6a21 now passes an [actual bound native/manual profile](corrected-native-manual.json):
ordinary planned cache loss, actual continued effects, completed idle with zero
launches, explicit real browser restore and two exact tool-free recalls. The
owned controller exits and an independent process scan finds no owned survivor.
Its producer reports the exact clean source; that is compatibility metadata,
not artifact attestation. Complete41 Make reaches420 frontend and all unit/helper
stages, then stops at #925's occupied E2E endpoint before any browser case. These
results do not establish actual legacy-binary upgrades, all platforms/providers
or complete #907/#895 acceptance. The later #925 addition retains all earlier
125 sources as part of the current126-source inventory.
