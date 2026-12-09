# Manual browser recovery of a completed native conversation

Two actual installed Codex 0.172 Linux direct/no-daemon cases qualify the
browser's Recover dialog on unchanged production `050db1e8`: ordinary turn with
planned cache loss, and persistent goal with crash cache loss. Each retains the
existing actual continuation, later surviving-provider, unclean continuation,
conversation-only recall and two completed-idle startup controls. Four idle
starts in total launch no native executable.

After the provider settles waiting with a completed task, an isolated browser
opens the actual tile's Recover dialog. It displays the completed task and
manual recovery option. A gate holds the browser before its Resume click:
there are zero recovery POSTs, native executions and new native turns at this
point. No API routes are mocked, and the browser helper calls no recovery API
directly. It then clicks **Resume codex conversation** exactly once. The actual
UI sends one native recovery action bound to the preview's revision, host
revision and provider instance, without sharing terminal context. The intent
is consumed, and the dialog closes.

The native conversation, executable and version remain the same. Manual restore
opens the conversation without starting a model turn. A subsequent explicit
user prompt recalls the conversation value exactly without tools; the value
is absent from project files and prior tool records. Each case includes both
pre-manual and post-manual recall, for four verified recall turns. The value
was originally supplied in the first prompt and also appears in the earlier
recall answer; this checks retained conversation memory after manual restore.
No new goal is requested by manual restore or recall. Browser close, helper
exit, controller cleanup and independent native survivor-fingerprint checks
succeed. Raw journals, IDs, paths, cache/DB/snapshot/account state, browser logs
and native traces stay private.

## Retained initial readiness failure

The first ordinary-turn assay on harness `22fae81c` opened the dialog after it
saw the cached completed task but before the provider reported waiting/resume
readiness. Its browser assertion failed before the Resume click. The retained
failure view has complete task status with waiting, shell-ready and native
resume availability all false. Its manual-phase trace contains no native CLI
execution; cleanup succeeds. This is not evidence of an automatic native launch.

The qualifier now waits for completed task **and** waiting/native-resume
readiness within the original 30-second startup budget before opening the
browser. The original failed view satisfies the old precondition and fails the
corrected one. Both corrected cases on `be9d534e` pass the unchanged browser,
intent, identity, no-launch, recall and idle assertions. Production code and
all earlier recovery assertions/deadlines remain unchanged. The early preview
experience and other manual recovery states retain their separate acceptance
scope; these cases qualify a settled completed-task provider.

The original full Make/race/vet qualification of `050db1e8` is retained in
[ordering evidence](../native-task-ordering-895-2026-12-01/README.md). This batch
changes qualification scripts only. All 124 indexed sources and 16 ordered
gates remain open, including other providers/OSes, shared-daemon/native
selection, reboot/upgrades, full persistence/concurrency/uncertainty/manual
state coverage, native-fork/account/policy parity, authority/fleet/cluster and
release acceptance. No issue or gate is closed by these two cases.
