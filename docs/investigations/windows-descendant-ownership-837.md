# Windows descendant ownership refusal (#837)

The original Windows ARM64 failure is retained in issue #837. A second native
observation occurs on Windows x64 at PR #852 head
`6d1e4084924e494807cb9eb019abc0beb6d02f14`,
[CI job 141650604378](https://github.com/jordanhubbard/webmux/actions/runs/46359305097/job/141650604378).
The recovery production/test files are unchanged from main
`df3c9d8174ade78f71f0998707251ea90300f825`:

```text
TestWindowsCodexDescendantAndHandleBound/descendant
candidatePresent=false rootAlive=true rootCreationMatches=true
worker=refused win32=5 ntstatus=0x0
```

This proves an observed worker refusal, not its cause. It does not identify
which API denied access or establish a missing-readiness race. The fixture
already waits for the child file holder's ready notification.

## Diagnostic change

Keep the failed scan failed and preserve native error identity while attaching
one bounded operation label. Distinguish root/descendant process opens, owner
queries, handle enumeration and file-metadata duplication/type/name queries.
The test worker receipt contains only the label, stage and numeric Win32/NTSTATUS
codes; it does not include process IDs, users, paths, handles, contents or raw
error text. Receipt parsing accepts only the fixed operation labels.

An unsuccessful native handle-table query now retains its actual NTSTATUS
instead of reducing every failure to a generic error. No failed call is retried,
ignored or reclassified as successful. The existing pinning, creation/parent
checks, same-user boundary, process/file/handle limits, metadata-only duplicate
rights, all assertions and the original two-second worker deadline remain.

Microsoft documents that [OpenProcess](https://learn.microsoft.com/windows/win32/api/processthreadsapi/nf-processthreadsapi-openprocess)
checks requested rights against the process security descriptor, and
[DuplicateHandle](https://learn.microsoft.com/windows/win32/api/handleapi/nf-handleapi-duplicatehandle)
requires process duplication rights. A returned access-denied code alone cannot
distinguish those operations. No additional process rights or debug privilege
are requested by this diagnostic change.

## Qualification boundary

Linux full unit suite and lint pass. Recovery tests compile for Windows AMD64
and ARM64. Native Windows CI on this changed source is required to attribute the
original failure; compilation, unrelated passing platforms or an unchanged
rerun cannot close #837. This investigation remains open until a causal repair
passes the original native recovery inventory and its refusal controls.

The first changed-source full native server phases passed on both Windows AMD64
(race detector) and ARM64, in CI run `46360953011` and ARM run `46360953032`.
This is diagnostic qualification, not attribution or a repair of the original
refusal. The full jobs were still running renderer checks at that observation.
A dedicated native diagnostic workflow now runs all seven original Windows
owned-journal root tests plus the error-identity control ten times on each native
architecture. It fails at the first refusal, preserves complete logs/source
hashes and verifies the exact pass inventory without new skips. The production
two-second worker deadline and every original test assertion remain unchanged;
passing repetitions alone cannot close this investigation.

## Permission-order candidate and controlled counterexample

The current scan requests `PROCESS_DUP_HANDLE` before checking a descendant's
account. That can reject an otherwise readable foreign descendant before the
existing foreign-account exclusion runs. The candidate checks creation time,
liveness, current PID/parent and owner using query-only rights first. Only a
verified foreign descendant is excluded. Unreadable ownership still refuses the
entire observation. Owned processes must subsequently pass the original full
handle checks and match the creation time pinned by the query handle.

A separately tagged native fixture creates a disposable local test account only
on GitHub-hosted Windows runners. Its foreign child remains suspended under the
fixture's inherited kill-on-close job. The fixture proves that querying its
identity is permitted and duplicating its handles is denied. An independent
unreadable-owner case must still refuse. No debug privilege is enabled.

The workflow overlays the exact production file from frozen commit
`d7bb0d0074635c29b81cea9642e9372c79cba1f2`, verifies its Git blob, and requires
the readable-owner case to fail with `open-descendant-process` / Win32 5 while
the original root remains alive and creation-matched. It then runs the candidate
against all original ownership controls plus the new cases ten times on native
AMD64/race and ARM64. Fixture setup failures cannot count as counterexamples.
Ephemeral account removal and source-bound receipts are retained.

Local Linux full unit/lint and both Windows tagged cross-compilations pass.
Native counterexample/candidate execution is pending. This candidate demonstrates
a specific path to test; it does not yet attribute the historical intermittent
refusal or complete #837, #848 or release acceptance.

The first permission workflow at `790701f1` refused fixture setup on both native
architectures: duplication was still allowed despite the test ACL. No negative
control or candidate pass is claimed from that run. The tagged harness now
removes `SeDebugPrivilege` from its own process token and verifies its absence
before starting fixture/observer children. This isolates the ordinary DACL
boundary even on administrative hosted runners; it changes no production code,
runner account policy or service token. The kernel permission assertions remain.

## Preserve the original driver context (#863)

Fresh aggregate source `8500fa7d` failed the repeated AMD64/race inventory in
`TestWindowsCodexOwnedJournal`: its direct scan refused `open-descendant-query`
with Win32 access denied. The original failed log is retained. This does not
identify that descendant or retroactively attribute every historical refusal.

The tagged fixture's TestMain callback used the workflow-wide test-account marker
to remove debug privilege in every process, including the test driver and all
original controls. That global side effect changed their original conditions.
The isolation candidate removes privilege only in explicitly selected disposable
foreign-fixture/observer child modes. The driver and ordinary fixtures retain
their initial token, without enabling any privilege. The foreign-account ACL
proof and unreadable-owner refusal still execute under reduced privilege.

A separate tagged control samples driver privilege before TestMain and checks it
during qualification and around each foreign-account subcase. The native workflow
first overlays the exact old harness from8500fa7d and requires that control to
report its driver mutation. The original frozen production permission-order
counterexample remains independent. All ten current root controls must then pass
ten times on each native architecture, with original deadlines and no fail/skip.
Passing samples cannot close historical #837 or substitute for full platform CI.

## Earlier-birth refusal: stale Toolhelp parent links

The hosted ARM64 recurrence in
[job 150738947218](https://github.com/jordanhubbard/webmux/actions/runs/49007657157/job/150738947218)
identified the refusing guard:

```text
TestWindowsCodexDescendantAndHandleBound/descendant
candidatePresent=false rootAlive=true rootCreationMatches=true
worker=refused operation=descendant-query-earlier-birth win32=0 ntstatus=0x0
```

The root was pinned, alive and creation-matched. One Toolhelp "child" of the
root was born before the root. No Win32 or NTSTATUS failure occurred. The
original `7b777f01` scanner had the same `created < parentCreated` refusal after
its full-rights open, so it would refuse there too, or with Win32 5 if that
process denied `PROCESS_DUP_HANDLE`.

[Toolhelp](https://learn.microsoft.com/windows/win32/api/tlhelp32/ns-tlhelp32-processentry32)
records the parent PID at creation and never revalidates it. If a former parent
exits and the root reuses its PID, the old parent's surviving children appear
as the root's children. `InheritedFromUniqueProcessId` reports the same stale
PID, so only creation order separates them. A process born before its pinned,
still-live alleged parent cannot be that parent's descendant. The scan aborted
on such a process instead of excluding it. That is consistent with a fast
(0.18 s) refusal on busy hosted runners that reuse PIDs.

### Repair

For descendants only, an earlier-birth result now closes the query handle and
excludes that process and its subtree. No further rights are opened and none of
its handles are read. Everything else is unchanged. The root keeps its exact
creation check. Later-born processes with a mismatched parent still refuse at
`descendant-query-parent`. Query, owner, exited and handle-table failures all
still refuse. Pinning, limits and deadlines are not changed. Exclusion can only
remove candidates; it cannot admit a conversation.

`TestWindowsCodexStaleToolhelpParentDoesNotPoisonOwnedJournal` injects the
earlier-born test driver, which holds a decoy journal, as a Toolhelp child of a
pinned tree. It first proves the guard returns the historical
`descendant-query-earlier-birth` signature with no Win32 or NTSTATUS failure.
Then it requires the scan to return only the tree's journal and record exactly
one exclusion. A later-born unrelated injected child must still refuse. The
descendant inventory now logs a bounded receipt for any natural exclusion. It
fails if that receipt names the fixture's own child, which would mean a real
descendant had an earlier birth. The new test is part of the native repeated
inventory.

### Unreadable stale links (first candidate run)

The first native run of this candidate,
[49975806739](https://github.com/jordanhubbard/webmux/actions/runs/49975806739),
passed both frozen negative controls and AMD64/race 10x. On ARM64 the new
stale-link test passed eight iterations. Then iteration 9's current-source
`readable-owner` foreign control refused at `open-descendant-query` with Win32 5
(the #863 signature). That fixture proves before readiness that its own foreign
child is query-readable under the same reduced worker token. The denying
descendant was most likely another Toolhelp "child" of the fixture root that
denies even `PROCESS_QUERY_LIMITED_INFORMATION`. Without a handle, the
earlier-birth check could not run.

`NtQuerySystemInformation(SystemProcessInformation)` reports each live
process's `CreateTime` without opening it. When a descendant's query-rights
open fails, the scan now reads that PID's creation time from one bounded
snapshot (1-32 MiB, at most four attempts). It excludes the process only if
that time precedes the pinned, still-live parent. A process born before the
parent held its PID throughout the earlier Toolhelp snapshot, so it cannot be a
descendant. A missing or later birth keeps the original
`open-descendant-query` refusal.

`TestWindowsCodexUnreadableStaleToolhelpParentDoesNotPoisonOwnedJournal`
(native foreign-account tag) starts the unreadable foreign fixture first, holding
a decoy journal. It then starts a later owned tree and injects the foreign
process into the reduced-privilege worker's Toolhelp map as a child of that
tree. With handle-free birth disabled, the worker must reproduce
`open-descendant-query` Win32 5. With it enabled, the worker must return only
the owned journal and record the exclusion of that exact PID.

### Native qualification and natural attribution

[Run 49978209531](https://github.com/jordanhubbard/webmux/actions/runs/49978209531)
at `922be2e0` passed on both native architectures (AMD64 with race, ARM64). Both
frozen negative controls reproduced their expected failures. All twelve
inventory tests passed ten times each, with no failures or skips. Both stale-link
counterexamples passed ten times; the unreadable one reproduced
`open-descendant-query` Win32 5 with snapshot birth disabled.

On AMD64, the unchanged original
`TestWindowsCodexDescendantAndHandleBound/descendant` naturally excluded one
stale Toolhelp link:

```text
stale Toolhelp parent link excluded: WorkerChildKnown:true
WorkerMatchedFixturePID:false WorkerMatchedChildBirth:false
WorkerMatchedParentBirth:true FixtureEarlier:false EarlierBy100NS:5208783087
```

The worker excluded a process that Toolhelp listed as a child of the pinned
root. It was not the fixture's child, and it was born 520.9 s before the root.
The previous scanner would have refused this run at
`descendant-query-earlier-birth`, which is the labelled ARM64 recurrence. This
is a native observation of the refusal mechanism in the original test. The
original `7b777f01` log carries no operation label, so its individual cause
remains inferred from the identical guard and timing, not observed.
