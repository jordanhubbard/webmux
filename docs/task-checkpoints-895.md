# Provider task checkpoints for recovery (#895)

WebMux uses verified native task checkpoints to continue unfinished work after
the server starts. The remaining recovery requirements are tracked in
[#895](https://github.com/jordanhubbard/webmux/issues/895) and
[#898](https://github.com/jordanhubbard/webmux/issues/898).

## Manage checkpoints in a terminal

Open **Checkpoints** in the terminal toolbar. For a federated terminal, use
the terminal on its owning server. When WebMux has verified a supported native
conversation, enter a name and choose **Create checkpoint**. A named checkpoint
links to that conversation and working directory. It reopens the provider's
retained conversation state. Use **Rename** and **Save name** to change its
label, or **Delete** to remove the checkpoint from the list.

When WebMux is waiting to recover the matching conversation, choose **Restore**
beside its checkpoint. WebMux will reopen the saved conversation once the
recovery worker accepts the request. The provider's own trust and sign-in
requirements still apply.

An **Automatic checkpoint** represents an unfinished native task. Delete that
entry to suppress automatic continuation of that task on subsequent starts.
Deleting the entry leaves the provider's conversation and named checkpoints
available. A later task can have its own automatic checkpoint.

## Verified startup recovery in v1.9.19

In disposable guests, stock Codex 0.177.3 resumed the original interrupted
conversation once as WebMux came up before sign-in. Each test preserved a named
checkpoint, left a completed conversation idle, and kept a deleted automatic
checkpoint suppressed. The boot mechanisms were the published Windows ARM64
WinSW service, the published Linux ARM64 systemd user service with lingering,
and a privately Developer ID-signed macOS ARM64 app running as a system
LaunchDaemon after the boot volume was unlocked.
[Windows receipt](https://github.com/jordanhubbard/webmux/issues/895#issuecomment-7697270839) ·
[Linux receipt](https://github.com/jordanhubbard/webmux/issues/895#issuecomment-7699020239) ·
[macOS receipt](https://github.com/jordanhubbard/webmux/issues/895#issuecomment-7699613433)

Chrome also exercised create, rename, delete and one-click restore against the
published Linux x64 binary in an isolated WebMux instance. Those controls
reopened the original Codex conversation and verified that the named checkpoint
stayed deleted after a controller restart.
[Browser receipt](https://github.com/jordanhubbard/webmux/issues/1444#issuecomment-7698307441)

## Evidence and production callers

The existing authenticated execution-host recovery RPC negotiates task evidence
with `task_evidence`. The controller's background policy request opts in; legacy
readers retain their existing event schema and signatures. Negotiation conveys
observations, not execution, presentation or task-ownership authority. Missing
task evidence is explicitly unknown to a new controller and cannot borrow CLI
liveness or an unclean-exit marker to authorize automatic recovery. Manual
recovery remains available through its existing owner and lifecycle checks.

For Codex, the observer reads the exact selected native journal under the
original captured account/profile. It verifies the session metadata and working
directory on the opened file and uses a rooted directory handle. Foreign paths
are rejected lexically before access. It does not search by newest timestamp or
use terminal text to choose a conversation. Captured absence of CODEX_HOME does
not inherit a new controller override; the original HOME/USERPROFILE is used.

Structured `event_msg` records establish provider turn boundaries:
`task_started`/`turn_started`, `task_complete`/`turn_complete`, and `turn_aborted`.
Codex `thread_goal_updated` records also retain persistent goal lifecycle: an
active goal survives individual turn completion; paused, blocked, usage-limited
and budget-limited goals do not automatically resume. Repeated accounting
updates with the same goal and lifecycle status cannot revive an aborted turn.
Goal identity binds the native thread and creation marker, without copying its
objective. Other-provider goal schemas remain unqualified.

Completion with a provider error is blocked, explicit interruption is paused,
and rollback invalidates task confidence. These are native provider task/turn
boundaries, not declarations that a GitHub issue or MAC task is complete. The
existing MAC authority and lifecycle owners are unchanged.

Byte positions, physical record order and SHA256 bind observations to their
source. Tool output, repaint, response text and heartbeat records cannot revive
a completion. Partial trailing, malformed, oversized or changing records produce
unknown outcomes. Individual records use bounded memory; cancellation leaves
previous durable evidence intact. Current other-provider adapters report unknown
until qualified structured task evidence is implemented.

## Task-bound consumption and planned restarts

The broker alone selects a signed task for an automatic request; HTTP recovery
input cannot supply that internal authority. Automatic actions use the distinct
`native-task-v1` kind. Older workers reject that kind instead of silently
ignoring task metadata and opening a plain selector. Manual native recovery
continues using its existing action kind and confirmation rules.

The waiting worker authenticates the task proof and original native association,
then reads the journal before native preflight and again immediately before
consumption. Completed, paused, changed, partial, corrupt or missing evidence
refuses execution. A later task, including a reused task ID at a different source
boundary, requires a fresh request. Tool noise may advance the same unfinished
checkpoint. The original revision CAS, recording pause, worker identity and
persisted intent/uncertainty rules remain in force. Consumption records the
fresh checkpoint before returning execution; it does not promise exactly-once
external effects across provider failure.

Codex turn recovery supplies a provider-native continuation prompt in the exact
conversation, asking it to verify committed work and stop on uncertain side
effects. No terminal input or arbitrary shell command is replayed. Persistent
goals use their native goal runtime without an extra prompt; actual installed
runtime/configuration and continued-work evidence remains required, and an idle
selector alone does not qualify. Unsupported provider evidence stays manual.

The first settled authenticated observation of a restored ordinary persistent
session can continue unfinished work after a deliberate clean restart without a
browser visit. This startup admission is consumed once, so it cannot authorize
unrelated later work. Completed/paused/blocked/unknown tasks remain manual;
surviving providers and other lifecycle owners keep their existing boundaries.
The previous unconditional clean-exit refusal test now explicitly covers a
completed task, while a separate clean unfinished case asserts the new requested
behavior. These lifecycle fixtures are synthetic, not native acceptance.

A short-lived exact-ID resume may exit before its new descriptor is sampled.
A previously authenticated journal binding permits read-only reconciliation of
that same native ID, account, project and exact source file. This records a
completion without promoting `launch-selector` into automatic execution
confidence; even later unfinished records stay manual until identity qualifies.
Foreign sources and unauthenticated prior checkpoints cannot use this path.

## Durable state and privacy

Task state travels in the existing session-signed event envelope and is persisted
by the controller. Host-cache checkpoints also carry their own session-key HMAC
so corrupt cached semantics cannot receive a metadata-only cache hit. The latest
durable task checkpoint is retained separately from observation errors. A
verified history prefix is required before later logs supersede that checkpoint.
Missing and subsequently restored older journals cannot revive a completed task;
rewritten histories stay unknown. A separate authenticated history fence also
retains fully committed unknown outcomes, so deleting a rollback, interruption
with missing task identity, or malformed record cannot revive an older task.
Partial and changing observations never advance that fence. Pausing recording reads no provider journal.

Only bounded task identity, state, source position, digests and fixed diagnostic
reasons are retained. Prompts, answers, tool output and provider errors are not
copied into task metadata. Existing transcript capture/redaction controls retain
their separate policy. The observer performs no provider launch, terminal input,
credential transfer or source-file modification.

The owner recovery API reports completed, unfinished, paused, blocked and
unknown task states, including when the journal is behind a durable completion.
The toolbar's **Recover** button also supports manual native recovery.

## Validation and remaining implementation

An unchanged original automatic predicate, replayed with the new signed task
fixture, resumes a completed task and fails the new refusal assertion. The new
guard refuses completed, paused, blocked, unknown and missing task evidence.
Existing lifecycle unit fixtures now supply a synthetic signed unfinished task
as well as their original process identity; their assertions and deadlines are
retained. This fixture is not native-provider acceptance.

Tests cover task order and wire aliases; noise after completion; later tasks;
abort/error/rollback; partial records; foreign identity/project/account; original
profile and absent override; pause/authentication; corrupt cache; missing/older
and rewritten journals; and negotiated legacy wire compatibility. An owned
compiled Go child commits a checkpoint, is forcibly killed, and a subsequent
RPC reconciles newer journal evidence. Those journals are synthetic: this proves
real process/cache persistence, not actual coding-agent continuation.

Still required for #895: native goal runtime and normal shared-daemon identity
qualification; complete original-intent/uncertainty and concurrent-recovery
acceptance; other provider adapters; legacy migration and intentional provider
replacement; complete durable-write/reboot/package-upgrade and supported-platform
evidence; independent review, exact-main CI, release and managed fleet verification.
The isolated Linux native cases below establish their stated boundaries only.
No original requirement is removed or closed by this candidate.


## Isolated application restart qualification

`scripts/qualify-task-restart.py` runs a real private WebMux controller, tmux
server, waiting worker and durable cache with an explicitly synthetic Codex
provider. Build WebMux first, then pass `--repo`, `--binary` and a fresh private
`--output` directory under `~/.local/share/webmux/recovery-qualification/`.
The Linux-only harness uses its own HOME, config, source journal, credential-free
provider fixture and short tmux socket root; it never controls installed services
or operator sessions. It supports a development-root binary, so it does not
qualify installed package assets or service lifecycle.

The checks cover automatic continuation after a clean controller restart without
a browser request; a later task after completion; surviving native PID/start time
and pane PID with no additional CLI calls after SIGKILL; continuation after loss
of that owned provider; and completed idle sessions across repeated planned/crash
restarts with zero additional CLI invocations. All earlier failed setup and
observation attempts are retained separately. A short-lived completion regression
was reproduced before the journal-continuity fix and reconciled afterward without
promoting launch-selector confidence.

This exercises application persistence and execution paths using synthetic
provider records. It does not satisfy actual authenticated coding-agent, native
shared-daemon, host reboot, other-provider, supported-platform, release or fleet
acceptance. Those original #895 requirements remain open.


## Original executable binding (#907)

A fresh authenticated Linux canary on dfa8d9c2 actually continued its interrupted
tool work after a planned controller restart and owned-provider loss. It also
exposed PATH drift: the original installed Codex 0.172.0 resumed with the replacement
login shell's 0.163.0. Both actual turns used the same native conversation,
gpt-6.1-sol at medium effort, workspace-write sandbox and never-ask policy. This
result proves only scoped continuation; it does not prove runtime parity.

New CLI observations now use native configuration version 2 to retain a resolved
absolute entrypoint path and SHA256, alongside the original roots and invocation
restrictions. Both preflight and execution re-read that original file rather than
selecting another CLI from a replacement PATH or changed symlink alias. Digest
reads are bounded and cancellable; unavailable, non-regular, changed or oversized
entrypoints refuse. Capture failure records a manual reason. The binding is
covered by existing signed event/cache metadata and cloned with the configuration.
This identifies the entrypoint, not every interpreter, dependency or mutable
provider configuration; filesystem replacement is rechecked, not atomically
prevented across portable process creation.

Legacy configuration versions 0/1 retain their previous PATH semantics and cannot
prove original executable parity. Older workers reject version 2 instead of
silently ignoring it. A provider replacement at a recorded entrypoint requires
a separately qualified migration or manual recovery; automatic substitution does
not establish intentional-upgrade acceptance. WebMux package/controller upgrades
with an unchanged provider entrypoint are separate from provider replacement.
Normal shared-daemon/native-goal, legacy migration, provider upgrades and other
platform/release requirements remain open. No installed tool, owner config or
production service is changed by this source candidate.


## Authenticated native restart qualification

`scripts/qualify-native-task-restart.py` requires Linux, tmux, strace, a built
WebMux binary, an explicitly admitted installed Codex `--runtime`, a trusted
repository and a fresh private `--output` directory. It uses the current account
and configuration in place. It creates a finite canary project below the
repository's ignored `.build/`, a private WebMux controller/cache/tmux server, and
a fresh native conversation. It does not copy credentials, change project trust,
upgrade tools or control the operator's services or conversations. Coordination
is disabled within this fixture; native shared-daemon qualification is separate.
Raw traces, provider journals and recovery snapshots are private evidence.

The original native PATH-drift result is retained as a runtime-parity failure.
With executable binding, backend f6169953 and public harness 5b29a55b passed six
stages in one actual Codex 0.172.0 conversation:

1. A native model/tool turn durably committed its first canary effect and remained
   unfinished. A planned controller restart plus owned-provider loss automatically
   continued that same conversation and committed the second effect before any
   recovery-state HTTP query.
2. After completion, a second actual task in that conversation committed its
   first effect. Controller SIGKILL preserved the exact live native PID/start-time
   set, with zero additional native executions or task-start records.
3. SIGKILL plus owned-provider loss automatically continued the second task and
   committed its second effect in the same conversation.
4. The completed conversation stayed idle across both crash and planned restarts.
   Process execution traces recorded zero native CLI executions in each case.

The six receipt stages include both unfinished/planned stages, survivor, unclean
continuation, and two idle cases. Four actual model turns and four idempotent
canary-tool invocations preserved the account/config roots and executable, model
`gpt-6.1-sol`, medium effort, workspace-write sandbox and never-ask policy. The
first markers were verified before the idempotent tools continued. This does not
establish exactly-once arbitrary external effects or broader account portability.

Full original `make test` on f6169953 passed: 416 frontend tests, 115 helper passes
with 2 existing skips, 1,416 browser passes with 13 existing skips, complete server
race/plain/terminal suites, builds and type checks. Lint passed. Current WebMux,
test, Make and workflow bytes equal that qualified backend; the new standalone
harness has its own native execution and Python lint/compile evidence. Windows
AMD64/ARM64 and macOS ARM64 compilation passed, with native execution still open.

A first expanded-harness attempt timed out because the owned TUI retained its
second prompt in the composer: Enter arrived during paste handling. Its failed
receipt, terminal capture and journal with only two task starts remain retained.
The driver now separates paste from Enter by 0.5 seconds, preserving the original
120-second work bound and all task/identity assertions. The corrected six-stage
run passed; the original result remains failed. All owned test controllers and
recorded native tracees were verified terminal. Normal shared-daemon/native-goal,
other-provider, actual reboot/upgrade, review/exact-main and release/fleet gates
remain required under #895, #907, #898 and #816.


## Versioned native goal store candidate (#909)

The installed Codex 0.172.0 TUI keeps native goals in `goals_1.sqlite` under its
original `CODEX_HOME` (or captured original home), and can emit a native
`goal_objective` projection without journal lifecycle events. The first real
goal canary confirmed active state through `thread/goal/get` but never reached
the required goal checkpoint. Its failed receipt remains retained and its owned
goal was paused through the supported API. Synthetic event-schema tests did not
qualify this installed TUI behavior.

This candidate uses an embedded, CGO-free SQLite reader. A native goal projection
is only a verification hint, bound to its structured turn ID. The reader queries
exactly the selected thread's goal ID, status and millisecond creation/update
revision; it does not select or retain objectives. It requires an explicitly admitted captured runtime version (0.172.0 or the
0.174.0 candidate under #942), original executable binding and expected versioned
table schema.
A future runtime cannot borrow an obsolete `goals_1` store merely because its
columns still match. Unknown versions/schema, missing/foreign/corrupt rows and
unavailable evidence stay manual. No coding CLI, daemon, model or plugin starts
to read goal state, including completed-idle reconciliation.

The URI uses SQLite `mode=ro` plus connection `query_only` and bounded busy/context
waits, with an atomic read transaction that respects committed WAL state. It
rejects non-regular database/sidecar paths and a missing WAL shared-memory file.
SQLite may update shared-memory read marks while locking; it does not change
goal/configuration data. Immutable mode is not used because it could ignore WAL.
The pinned driver is [modernc.org/sqlite v1.63.0](https://pkg.go.dev/modernc.org/sqlite@v1.63.0);
complete dependency/license/security/provenance review remains required under #91.
No external SQLite installation or CGO runtime dependency is introduced.

Goal identity/revision travels in the existing signed checkpoint and history
fence. An older goal or active revision cannot revive a later stop; same-revision
reactivation is ambiguous. Consumption re-reads and compares the complete native
goal revision. Explicit turn interruption/errors remain stopped. A later distinct
structured user turn can supersede a completed/stopped goal; ambiguous attribution
stays unknown. Actual native-goal and supported-platform/review/release acceptance
is still required; this candidate does not close #909 or #895.


## Native goal evidence and portability follow-up

The versioned-store backend cbc64eff passed actual installed Codex 0.172.0 goal
continuation on Linux. Public harness cfe2d48b with `--goal` exercised two finite
goals in the same fresh conversation: planned restart plus provider loss, a later
new goal after completion, surviving PID/start-time identity with no new native
execution/turn, crash plus provider loss, and completed idle after both restart
types with zero native executions. Goal continuation used the native goal runtime
without an added prompt and completed actual durable effects and native goals.

`--goal --goal-stop-status paused` and `blocked` are separate finite native
controls. Each created an actual unfinished native goal, committed only its first
effect, then used the supported native API to set that exact owned goal's stopped
status with automatic provenance. Both crash and planned restarts remained idle
with zero native CLI executions and no second effect. Test-only goal API calls
control/clean up only the explicitly observed fixture goal; production observation
queries the read-only store without starting the provider. Raw journals, traces,
account state and recovery snapshots remain private.

The first journal-only goal failure remains failed. Removing the new store
reconciliation reproduces the active-goal-after-turn-completion assertion failure.
Tests also reject stale goal revisions before and after preflight, changed/missing
authority, same-revision reactivation, unsupported future runtime/schema, foreign
rows and ambiguous later turns. Dropping or changing signed goal metadata loses
execution authority. Full shared-daemon, actual reboot/package/provider upgrade,
other-provider/platform/intent/concurrency, dependency review and final source,
release/fleet acceptance remain required; these scoped passes close neither
#909 nor #895.

Original 78dfc554 hosted macOS and Windows AMD64/ARM64 tests failed because the
new executable fixtures compared canonical paths against raw temporary spellings
(#910). The macOS selected `/private/var/...` path was the correct original file,
while the fixture expected `/var/...`. A controlled linked Linux temp root
reproduces the unchanged original clone assertion failure. Corrected tests prove
file identity and compare the complete pre-mutation binding for clone isolation;
selection compares the canonical original path. PATH and shallow-clone negative
controls still fail unchanged regression assertions. Original bounds and native
coverage are retained; full corrected native target runs are still required.


## Explicit pre-consumption refresh candidate (#911)

A planned startup previously spent its one-shot admission and worker attempt
before the host could refuse stale evidence. A fresh checkpoint for the same
unfinished task then remained manual even after a proven non-consumption. The
original broker/protocol failure is retained.

A waiting worker now marks only typed revision/task changes known to precede
consumption with `retry: refresh-same-task`. Permanent preflight errors, unknown
authority, persistence errors, duplicates and transport uncertainty do not grant
that signal. Older workers supply no signal and retain manual behavior. Original
RPC deadlines are unchanged.

The broker retains an in-memory binding to the rejected intent, native task/goal
incarnation, original execution configuration and waiting-worker instance. A fresh
authenticated policy snapshot must show the same unfinished subject and strictly
newer host/source/goal evidence before a new intent is selected. Identical proof
cannot spin. Changed boundaries/providers/workers/profile/runtime, stopped tasks,
rewritten/older source or intervening manual/uncertain/consumed intents refuse.
Old replies cannot overwrite a newer intent. Controller restart still relies on
durable intent state and ordinary startup admission, without persisting new
transcript or objective data.

This preserves uncertain-outcome refusal and does not promise exactly-once
external effects. On Linux with installed Codex 0.172.0, an owned native goal
race reproduced the original broker failure: the supported native goal API
advanced the same active goal revision between preflight and final consumption,
the worker rejected the old request before consumption, and the original broker
left the goal unfinished until the original continuation deadline expired. The
candidate selected a different intent for that same goal and completed real
phase-two work. All finite canary processes settled; the failed control's owned
goal was paused through the supported API.

The race uses a qualification-only timing overlay, retaining original production
checks and deadlines. `scripts/recovery-refresh-overlay.py` emits that overlay
without editing source. Build with its `overlay.json` and invoke
`scripts/qualify-native-task-restart.py --goal --refresh-race` with the explicit
binary, repository, installed runtime and a fresh private output path. The
optional `--old-broker-ref efa7462e` overlay reproduces the retained negative
control. The committed public generator/harness passed the full six-stage native
goal lifecycle after the controlled refusal. An independently built unmodified
candidate also passed planned/crash goal continuation, surviving-process
identity and completed-idle zero-execution controls. Its ordinary lifecycle pass
does not claim to force the race. Raw native journals, goal databases and traces
remain private; [bounded admissions and digests](validation/task-refresh-2026-11-30/admission.json)
identify the exact binaries, harness and terminal outcomes.

Complete original 895/909/911 lifecycle, normal shared-daemon behavior, other
providers/platforms, actual reboot/upgrade and source/dependency/review/exact-main/
release/fleet acceptance remain required. These scoped passes close no issue.


## Publication durability finding (#912)

An unmodified 978122db recovery test under Linux syscall tracing completed six
state updates. Each synced its temporary state file before rooted rename, but
none synced the containing directory after publication. New cache directories
also lacked a durability barrier. Linux's [fsync contract](https://man7.org/linux/man-pages/man2/fsync.2.html)
requires a separate containing-directory sync to establish directory-entry
persistence. This is a missing barrier, not an observed power-loss reproduction.
The bounded trace contains syscalls/paths only and is retained with SHA256
`cbb7a75ab4d7086d58d29a74fbec4d63904f868e38943188da43705a1e694fe9`.

#912 requires rooted atomic publication and fresh-directory durability, safe
post-rename failure/uncertainty handling, native Linux/macOS/Windows API evidence
and disposable actual process-death/reboot qualification. Windows rooted rename
uses a different kernel operation; Unix directory-sync evidence cannot qualify
it. Existing task-intent fences and ownership boundaries remain required. This
finding leaves complete reboot acceptance open; no user host was rebooted.


## Publication barrier candidate and scoped evidence

Candidate c1fa8249 keeps the original rooted rename and file sync, then syncs the
pinned containing directory and its ancestry on Unix. Even unchanged reads
repeat the barriers: a visible state file or directory may come from a prior
failed initialization/publication. Errors propagate before a checkpoint,
consumed intent or replay command can be acknowledged. No persistence error
grants automatic refresh. Existing locking, authentication, private modes and
atomic replacement remain in force. Ancestor read/sync failures remain errors;
there is no permission bypass or ignored unsupported-filesystem error.

On macOS the final file also receives `F_FULLFSYNC` after directory barriers,
following [Apple's documented distinction](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man2/fsync.2.html)
between filesystem sync and the drive cache. On Windows the published file
receives `FlushFileBuffers` through a root-relative writable handle after the
existing rooted rename; [Microsoft documents file/metadata flushing](https://learn.microsoft.com/en-us/windows/win32/fileio/file-caching).
This Windows step does not establish parent/ancestor namespace durability and
therefore does not complete the Windows portion of #912. No unchecked path-based
rename, elevated directory/volume access or silent success fallback is added.

The original missing-barrier trace remains retained. The unchanged original
cache in a Go overlay fails the new publication assertion by authorizing
execution without an error. Linux causal syscall failures cover temporary write,
file sync, rooted rename, publication/ancestor sync and unchanged-read repair.
None authorizes execution or refresh; an already visible consumed intent cannot
be replayed after a successful repair. A separate killed-process test reads the
consumed state in a fresh process and refuses its duplicate before preflight.
Native macOS ARM64 passed that test and the complete recovery package. An
unmodified Linux candidate also passed the six-stage installed 0.172.0 native
goal restart lifecycle, including completed-idle zero-native-execution checks.

`scripts/qualify-recovery-vm-publication.py` creates a private test overlay,
network-free x86_64 Linux guests and a fresh ext4 disk from an explicitly selected
readable kernel and static BusyBox. After acknowledging signed task/history
fixture metadata and a consumed intent, the writer guest is killed without a
shutdown. A fresh kernel mounts the same disk, verifies all three authenticated
checkpoint/history copies and refuses duplicate execution. The public harness
passed both stages and settled both owned QEMU processes. It uses no account,
provider or user VM image. The host page cache remains powered: this is guest
and process crash evidence, not physical host/storage power-loss proof.

[Bounded admissions](validation/checkpoint-publication-2026-11-30/admission.json)
retain exact source/binary/harness hashes and scopes. Full current-source native
Windows/macOS suites, supported filesystem/namespace and reboot/power-loss
boundaries, review, exact-main and all original lifecycle/provider/release/fleet
requirements remain open. No issue closes from these component passes.


## Native per-session recording pause control

The public native qualifier now accepts `--pause-recording --node /absolute/node`
for an ordinary turn, or together with `--goal` for a persistent goal. It creates
a fresh owned session, waits for its real first durable effect, and pauses that
session using the actual public WebSocket `transcript_toggle` protocol. The
control requires the initial enabled status and host-acknowledged disabled
status, then closes its viewer before either restart. It does not change an
operator session, native profile, trust rule, installed runtime or daemon.

Both installed Codex 0.172.0 Linux cases passed crash and planned controller
restarts after owned-provider loss. The canary work gate is released only after
its original runtime is gone: a held tool gate cannot explain the idle result.
Each startup records an unknown `recording-paused` task with no source-file
metadata, retains the persisted disabled transcript preference, advertises manual
CLI recovery and invokes the native CLI zero times. Manual eligibility is API
evidence; this control does not exercise a browser restore gesture or claim
actual manual continuation. Unfinished owned goals are paused through the
supported native API during cleanup; no completion is invented.

The goal case also watches goal-store opens. Its first assay failed its positive
control because it traced only `openat`/`openat2`, while the observed runtime uses
legacy `open`. A separate owned `SYS_open` fixture demonstrates the omission
(original filter zero, corrected filter one). The corrected native trace covers
`open`, `openat` and `openat2`, captures eight active-baseline goal-store opens and
zero during both paused startups. The original failed qualification remains
failed; its zero-open readings are not accepted as privacy evidence. All three
canary controllers settled without cleanup errors and the two owned unfinished
goals were paused. Raw traces, provider journals and account state stay private.

[Bounded admissions](validation/native-recording-pause-2026-12-01/admission.json)
retain both successes, the failed assay, exact executable/runtime/harness hashes
and syscall counterexample. These are pause/idle controls, not task-continuation
or complete #895/#816 acceptance. Shared-daemon, other providers/platforms,
actual reboot/upgrade, full concurrency/uncertainty/manual UI, review and
release/fleet requirements remain open.


## Later native work beyond a stale completed snapshot

The public native qualifier accepts `--stale-snapshot`, optionally with `--goal`.
After its first finite task completes, it freezes only its owned controller,
retains the exact controller snapshot bytes and reads the actual completed host
checkpoint. It then submits a second finite task directly to the surviving
native TUI. Both installed Codex 0.172.0 Linux cases committed the second task's
first effect while the host checkpoint still contained the completed first task
and the controller snapshot remained byte-identical. The actual native journal
grew; the second effect was still absent. The fixture does not rewrite provider
journals, signed caches or controller snapshots to manufacture this condition.

After controller crash and owned-provider loss, startup without a browser
continued the second task to its real second effect and completion in the same
native conversation, preserving the original executable and version. Its task
identity differed from the frozen completed task and its observed source
position advanced. Subsequent crash and planned restarts each launched the
native executable zero times once the second task was complete. Both controllers
settled without cleanup errors; the owned native goal was actually complete.

Four earlier qualification attempts remain failed. The first pair expected
uppercase `T`, while an owned traced-process control demonstrated Linux reports
lowercase `t` for a tracing stop. The harness now recognizes that state and kills
its frozen controller during cleanup. The second pair selected an inherited
cache pin that server startup deliberately clears; the corrected harness follows
the fixture's actual `XDG_CACHE_HOME` namespace. The first pair recorded cleanup
timeouts before forced termination; all four controllers ultimately terminated.
These were qualification preconditions, before submitting the second task.

[Bounded admissions](validation/native-stale-completion-2026-12-01/admission.json)
retain both successes, all four failures and exact source/harness/runtime hashes.
The successful runs began with the XDG correction uncommitted; their recorded
harness hash exactly matches commit `7f7493b9`. Production Go/Make/workflow code
is unchanged from `19887c4c`. This qualifies one direct Linux continuation case;
full #895/#816 acceptance still requires the original shared-daemon, supported
providers/platforms, reboot/upgrade, partial/corrupt/concurrent/uncertain state,
manual UI, review, exact-main, release and managed-fleet requirements.


## Corrupt host-checkpoint signature controls

The public native qualifier accepts `--invalidate-checkpoint`, optionally with
`--goal`. After a fresh native task commits its first actual effect and WebMux
observes its bound unfinished task, the fixture stops its controller and native
provider. It invalidates only the signatures of `task`, `task_checkpoint` and
`task_history` in that fixture's host cache, retaining the original private bytes.
It does not change native journals/stores, account configuration or controller
snapshots. The work gate is released after the original native runtime is gone.

Both installed Codex 0.172.0 Linux direct cases passed crash and planned startup
controls. Each startup reports an unknown task with reason
`task-checkpoint-integrity-unavailable` and no source-file metadata. It remains
waiting, advertises manual CLI recovery, preserves the native conversation, and
invokes the native executable zero times; the released second effect stays
absent. Native journal hashes stay unchanged. Each initial healthy trace captures
nine native executable invocations as a positive detector control. Both owned
controllers settle without cleanup errors, and the unfinished owned persistent
goal is paused through its supported native API during cleanup.

[Bounded admissions](validation/native-invalid-checkpoint-2026-12-01/admission.json)
retain source/binary/runtime/harness hashes and the precise API/trace boundaries.
This is corrupt-signature refusal evidence. It does not qualify truncated or
missing caches, native journal corruption, actual manual continuation, concurrent
recovery, full shared-daemon/provider/platform, reboot/upgrade or release/fleet
acceptance. Production code is unchanged from `19887c4c`; every original
#895/#816 requirement remains required.


## Observed native goal continuations (#942)

Some native resumes start another structured `goal` turn without repeating the
goal projection hint. The 0.174.0 qualification on `ff13644b` continued its canary
and completed the native durable goal, but WebMux reported the later turn as
ambiguous. That failed receipt remains retained; adding a runtime version alone
does not qualify goal completion.

The candidate now retains a turn ID and the byte boundary of its attributed
start in the signed goal checkpoint. This binding requires the same goal ID,
creation revision and store to have been observed active in the prior committed
journal prefix, followed by a new structured goal turn observed while that goal
is still active. It does not infer a binding from a stopped goal or wall-clock
time. Matching turn IDs at different byte boundaries cannot reuse the binding.
Once the exact witnessed goal stops, its completion or other stop remains
recognizable across checkpoint serialization and repeated observation. Explicit
turn abort/error states remain stopped.

A turn that completed before its active association could be witnessed remains
unknown/manual; a goal-attributed turn alone cannot borrow an older goal's stop.
A later explicitly attributed user turn retains its independent task boundary.
Missing or malformed binding metadata, changed history, replacement goals and
unqualified runtime/schema versions retain the original refusal controls.
Older checkpoints have no binding fields and retain their original conservative
behavior. No objective, tool output or additional transcript is retained, and no
native executable is launched merely to observe idle state. Native qualification,
all original #895/#909/#912 acceptance and release/fleet gates remain separate.
