# Interrupted-work recovery (#318)

This is the implementation and qualification record for
[#318](https://github.com/jordanhubbard/webmux/issues/318), the first active
reliability priority. The feature is in progress. Reopening a window, displaying
history, or launching a new coding CLI does not prove recovered agent state.

On 2026-11-10 the owner requested integration of the current checkpoint through
[#322](https://github.com/jordanhubbard/webmux/pull/322) and fix-forward work in a
Claude session. This supersedes the earlier decision to hold the PR as a draft
until full qualification. The tracker now records #318 as closed; its remaining
acceptance is retained through the active follow-ups in the current
[roadmap](roadmap.md) and [release acceptance](release-816-acceptance.md); historical receipts
below retain their original scope and must not be read as completing the remaining
native managed-reboot or remote acceptance work.





## Saved attachments and native recovery

Unrecognized saved session metadata stays private and is retained for its owner.
It cannot authorize ordinary launch, native conversation recovery, local Stop,
project membership or worker admission. Eligible saved tmux viewers require
separate owner review of the current native destination, route and execution
scope. A changed destination invalidates that approval and leaves existing work
and retained history untouched. Unsupported attachments remain disconnected.

After upgrading, review saved attachments again before reconnecting. Earlier
approvals do not authorize the current attachment contract. The original
external processes and retained history remain available.

Historical integration recipes and receipts are retained unchanged in Git tag
`archive/pre-coordinator-removal-20261130`. Exact raw sources are identified by
[the historical validation index](validation/history-index.json). They are not
current workflow instructions or qualification of the current implementation.

The remaining native requirements under [#816](https://github.com/jordanhubbard/webmux/issues/816)
include original conversation/provider/process/daemon/worktree/policy identity,
transcripts, fresh no-tool recall, duplicate/uncertain-intent handling and actual
authenticated recovery through restart, crash, executable/service/package upgrade
and host reboot on supported local, SSH, mosh and native paths. Removing an
integration completes none of those retained requirements.

## Windows Codex tool execution in the classic sandbox

In a native Windows 11 AMD64 WebMux terminal, the Codex 0.174.0 tool
probe used `read-only`, `never` approval and
`windows.sandbox = "unelevated"`. Results came from the native Codex
journals.

| Tool shell | Observed behavior |
| --- | --- |
| Default | Process startup failed with `0xc0000142` before running the probe. |
| `powershell.exe` with `login=false` | Process startup failed with the same error. |
| `cmd.exe` with `login=false` | The tool read the canary and refused both project and sibling-directory writes. It connected to the test's IPv4 loopback listener. |

The classic sandbox configuration therefore provides no verified loopback
denial in this setup. The probe used a local model fixture. Elevated sandbox
policy, external-network restrictions and authenticated provider recovery are
tracked separately. [Native test evidence](https://github.com/jordanhubbard/webmux/issues/538#issuecomment-7579867777)

## SSH helper discovery (#703)

SSH windows need WebMux and tmux installed on the execution host to preserve
running work across controller restarts. Interactive shell startup files do not
establish the PATH used by noninteractive SSH capability and recovery requests.
Recovery requests append `~/.local/bin`, `/opt/homebrew/bin` and `/usr/local/bin`
to that PATH, and also check the user and system `Applications/WebMux.app`
locations. Capability checks, RPC and provider attachment use the same resolver.
Existing PATH entries retain precedence; login profiles are never sourced into
the authenticated RPC stream.

When durable recovery cannot be initialized, the terminal prints an explicit
warning before opening an ordinary SSH login. Such a login can lose its running
applications on disconnect or controller restart. Installing the missing helper
does not protect an already running ordinary SSH login: reconnect that window
before starting work. A fresh shell prompt does not establish recovered work.

## Restarting an unresponsive local application (#693)

The toolbar's **Recover** button reconnects a running terminal or opens saved
work after provider loss. An application can still be unresponsive inside a
connected terminal.

For an ordinary local Unix terminal with one verified tmux pane, the recovery API
offers a preview-bound, explicitly confirmed restart. This ends work in that
terminal, discards pending input, and starts a fresh PTY in the existing window.
Retained transcripts and saved native conversations remain available. Automatic
resume is disabled for this restart. Once the replacement is ready, use
**Recover** to reopen a saved conversation or return to a shell.

Restart binds the owner, broker and host revisions, and the selected tmux server,
session, window, pane and root process. A final tmux-side comparison refuses a
changed provider. Repeated requests cannot restart the replacement. Input queued
in WebMux is invalidated before dispatch; replacing the PTY also discards unread
input in the old terminal driver. Authentication keys travel over stdin, not
process arguments. SSH, Mosh, managed seats, Windows native providers and
multi-pane providers retain their existing lifecycle controls; this action does
not stop those providers.

## Restoring a missing local session tile

A session deletion can remove the tile while its waiting tmux worker survives.
Start by checking `recent_deletions` in the controller's private
`data/sessions/sessions.yaml`. It records the last 128 removals, with the
session ID, source, and UTC time. An inventory write saves the removal and
its record together, so the record is available even if the separate event
log was unavailable. A missing record can mean the removal predates this
field or has aged out of it. These records contain no recovery keys.

On Linux and macOS, the controller's OS account can prepare a candidate from
a private backup of the original session inventory. Run the command with
the controller's OS cache and tmux settings. The command ignores the pinned
execution cache inherited from a WebMux terminal. Use the account and session
ID from the backup.

```sh
webmux prepare-local-recovery --home ~/.config/webmux \
  --archive /path/to/sessions.before.yaml --session ORIGINAL_UUID \
  --owner ORIGINAL_ACCOUNT --output /path/to/new-candidate.yaml
```

The command verifies the archived recovery key against the waiting worker and
checks that the worker belongs to the original single tmux pane. It refuses an
ID already present in the inventory. It creates a new private file and prints
the SHA-256 hashes of the current inventory and the candidate.

If the original inventory backup is unavailable, the operator can use
`--retired` with the stopped controller's retained coordination ledger. The
command verifies the original local account and deleted session against the
signed access record. It reads the original waiting worker's recovery key from
standard input. Keep that key on the execution host and out of command-line
arguments and logs. The prepared tile uses the original pane identity and a new
coordination identity. The old capability stays revoked.

```sh
webmux prepare-local-recovery --home ~/.config/webmux \
  --retired --session ORIGINAL_UUID --owner ORIGINAL_ACCOUNT \
  --output /path/to/new-candidate.yaml < /path/to/private-key-file
```

For installation, stop the WebMux controller and keep the tmux server running.
Prepare a fresh candidate, compare the printed hashes to both files, back up the
stopped inventory, and atomically replace `data/sessions/sessions.yaml` on the
same filesystem. Start the controller with the WebMux build used to prepare the
candidate so it honors the manual recovery hold. Verify the restored tile and
existing panes before discarding the backup.

Use **Recover** in the restored tile to reopen the saved native conversation or
shell. Automatic continuation is held until the owner enables it explicitly.

## Recovery evidence

Each terminal owns a persisted recovery descriptor alongside its saved launch
identity. It records the last observed command and execution directory, the
coding CLI version and native conversation ID when known, and references to
retained WebMux transcripts. The existing atomic, synced session writer saves
observations while the process is running; shutdown is not the checkpoint.

Shell and CLI helpers send bounded metadata frames separately from display
output. A persisted per-terminal key signs these frames. They are removed before
logging, terminal replay and browser delivery. Logging pause also suppresses
command metadata capture, while readiness tracking remains active so an old
recovery command cannot be submitted into an unobserved running application.
Known credential arguments are omitted from recovery command metadata.

`GET /api/session-recovery/{id}` uses the session's owner boundary and returns
available activity and a bounded plain-text history preview. Missing or rotated
logs preserve the native-session descriptor. History readers reject traversal,
symlinks and substituted files, and remove terminal control sequences rather
than replaying clipboard/browser requests from disk.

The terminal toolbar's **Recover** button acts on one click. It reopens a saved
conversation, opens the supported native picker, or starts a shell according to
the execution host's recovery state. It reattaches disconnected terminals and
keeps running providers in place. The click authorizes session recovery and
starts it immediately. The toolbar shows a short status message while the
terminal opens. The toolbar reads `?view=summary`, which omits transcript excerpts.

Claude Code 2.1.358 supports this explicit recovery path on Linux ARM64. Recover
opens the exact saved conversation for review, with interrupted-turn continuation
disabled. It does not send a new prompt or replay the earlier command. The
original native executable and project-bound conversation must still exist.

A rejected native recovery displays its reason in a dialog. If the execution
host confirms that the terminal is still waiting, the dialog offers **Open a
shell instead** as a separate choice. This reads a fresh preview and submits a
new, explicitly confirmed shell action. An uncertain or in-flight native action
does not offer the shell choice. Missing native conversations are never replaced
with a guessed or newly created conversation.

Late prompt events from the original provider cannot replace the recovery
worker's waiting state or make its terminal appear ready for input. This applies
both to the host's saved state and to terminal-stream observations.

The opt-in native check uses the official Claude CLI with an isolated HOME,
configuration, tmux server, WebMux controller and loopback model. It checks a
committed tool result followed by provider loss, idle exact-conversation review,
duplicate requests, controller restart, a fresh native assistant reply, missing
conversation refusal and explicit shell recovery. With `--browser`, it drives
the actual browser buttons. `--baseline-binary` also checks migration of an older
waiting helper. It does not qualify automatic Claude task continuation or
unlisted platform/version combinations; those retain their existing guards.

```sh
python3 scripts/qualify-claude-recovery.py \
  --binary /absolute/path/to/webmux \
  --claude /absolute/path/to/official/claude \
  --output /absolute/path/to/new-private-evidence-directory \
  --node /absolute/path/to/node24 \
  --browser /absolute/path/to/chromium
```

`POST` on the same path submits a preview-bound native resume, approved command
replay or new-shell choice. It binds the owner, broker revision, execution-host
revision, waiting-worker instance and action UUID. The controller saves intent
before dispatch; the host consumes the UUID before launch. Repeating a consumed
request returns its receipt. A lost response leaves the action uncertain. The
controller can settle that outcome when the execution host proves that the
same worker consumed the exact action. An unresolved action prevents a new
recovery or restart request. Receipt readback leaves the original provider
launch in the execution host's hands.
When Codex's selected conversation could not be observed, `can_choose_native`
offers its native conversation picker. This explicit `native-picker` action
opens `codex resume` in the original account and directory, without a prompt or
an inferred conversation ID. Opening the picker is recorded as `native-selection`,
not verified task recovery. Command replay can start a fresh conversation.

An owner who already knows the exact conversation can instead submit `kind:
"native"`, `confirm: true` and `native_session_id`. The execution host verifies
that ID in the original account's native store and checks the original project
before launching. Explicit selection cannot include transcript context or
automatic task authority, and does not change a blocked or paused native goal.
Both actions use versioned worker requests. An older waiting helper rejects
unsupported selections. Use the API's preview-bound, explicitly confirmed
`restart` action to replace that helper. A server restart preserves existing
tmux workers.

`PATCH` persists the terminal's explicit automatic-native-resume preference.
Automatic continuation requires active logging, a qualified exact native
identity and a fresh authenticated unfinished provider-task checkpoint. CLI
liveness alone is insufficient. It never shares a transcript or replays a
shell command; see [task checkpoints](task-checkpoints-895.md).

A named checkpoint keeps the native conversation and launch metadata observed
when it is saved. Restore it from **Checkpoints** while the terminal is waiting
for recovery, even if the terminal later recorded a different command or
conversation. The execution host verifies the saved conversation and reopens
its current native history for review. A named checkpoint does not rewind
the provider journal or submit a continuation turn. Older named checkpoints
that stored only a conversation fingerprint still require that conversation
to be the terminal's current recovery target.

A kill, panic, crash, or reboot is not that preference and is not a clean
shutdown. The same session document records a lifecycle marker: phase
`running` with the process id, process start time, and boot id while WebMux is
up, rewritten on each session change and about every 30 seconds. Interrupt,
terminate, and an intentional restart record phase `clean` before exit. The
next start treats a leftover `running` marker as an unclean exit when that
process is gone, its start time was reused, or the boot id changed. A process
that is still alive is not treated as killed.

### Linux service shutdown deadlines

When WebMux runs as a systemd user service, inspect the WebMux unit and its
enclosing user manager from the account that runs WebMux. These commands only
read the current settings. Use the actual user-unit name for a Homebrew or
custom installation.

```bash
systemctl --user show webmux.service -p TimeoutStopUSec -p NRestarts
systemctl show "user@$(id -u).service" -p TimeoutStopUSec
```

The source installer gives `webmux.service` 30 seconds to stop. WebMux can use
up to ten seconds to drain HTTP before recording the clean exit and finishing
cleanup. During a host shutdown, the system manager also applies the enclosing
user-manager deadline. A shorter enclosing deadline can cause SIGKILL while
WebMux is still draining even if the WebMux unit has time left. If it is too
short, the administrator can configure `TimeoutStopSec` in a per-user
`user@UID.service` drop-in during planned maintenance. Size the enclosing
deadline for the manager's complete stop, including WebMux and its other user
services. [systemd user manager](https://www.freedesktop.org/software/systemd/man/latest/user%40.service.html) · [systemd service timeouts](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html#TimeoutStopSec=)

In two disposable Ubuntu ARM64 guest reboots using the v1.9.9 preview, the
WebMux unit stayed at 30 seconds while the enclosing manager's deadline
changed. With an incomplete HTTP request in both cases, the five-second
deadline caused SIGKILL and an unclean-exit warning after reboot. With a
30-second enclosing deadline, the manager let WebMux record a clean exit
before reboot. The next controller returned the original session ID in
both cases. Automatic provider continuation still requires a fresh,
authenticated task checkpoint.
[Shutdown test results](https://github.com/jordanhubbard/webmux/issues/1257#issuecomment-7599783969)

### When windows reconnect but work does not resume

Open the **Settings** gear directly in the top toolbar and check **Log terminal
sessions to disk**. Recording is required for automatic task recovery and is off
by default. The setting applies to new and reconnected terminals; each window's
recording pause is separate and remains respected. Enabling recording now cannot
reconstruct an interrupted task that was never checkpointed. Logs can contain
commands, output and secrets, so enable recording deliberately.

The recovery API reports when recording is off. Reattachment restores the
terminal view. Automatic continuation requires the exact verified native
conversation and runtime, plus a valid unfinished task checkpoint.
Missing or unverified identities remain available for manual recovery rather
than guessing a conversation from its working directory.

On startup after a crash, reboot, update or deliberate clean restart, a restored
ordinary persistent session can submit a task-bound continuation without a
browser visit. Its first settled authenticated observation consumes this startup
admission. The worker requires a waiting shell, qualified native identity,
active logging and no in-flight or uncertain intent, and rechecks the exact
unfinished task before preparation and durable consumption. Completed, paused,
blocked, missing and unverified task evidence stays manual. A surviving tmux
session or native provider is reattached and left alone. The explicit per-terminal
preference also permits recovery outside startup. Actual native/provider and
supported-platform acceptance remains tracked in #895; an idle CLI selector is
not proof of continued work.

The checkpoint is the recovery record the manual path already uses, plus the
provider identity derived from the session id (`webmux-<id>` on Unix, the
native provider session on Windows): last command, working directory, shell
instance, coding-CLI name, and native session id. It cannot restore a
conversation with no resume handle. That includes a launch selector or hook
observation without process-state evidence, a CLI WebMux cannot address with
an exact session id, inline OpenCode settings, completed or unverified task
evidence, a shell command that would have to be replayed, paused logging, and a managed seat
whose own manager did not reattach. Retained terminal history stays available
for a manual choice.

The per-terminal logging choice survives restart. Pausing an integrated terminal
requires host acknowledgement before capture is reported paused. Minimal control
readiness stays available while paused, without recording new command/directory
content. An empty host cache can be seeded from the controller's saved evidence;
bootstrap never replaces newer host observations or an existing recording policy.

### Codex app server fails to start after a Linux reboot

If **Recover** reports that the application exited, check the terminal for
`Error: app server did not become ready`. In the verified power-loss case,
this error came from a damaged executable in Codex's selected daemon package.
Other startup failures can report the same error. A consumed Recover action
confirms that WebMux admitted the request. Check that the original conversation
is open and usable before treating it as recovered.

For stock Codex 0.177.3 and 0.177.4 on Linux, WebMux can repair the selected
executable during **Recover** when the checkpoint carries a signed binding to
that daemon image. It verifies the original execution account, package
selection, conversation journal, and matching CLI executable. If the package
installer is busy, wait for it to finish and retry **Recover**. A blocked tool
checkpoint stays blocked when the original conversation opens.

Older checkpoints can lack the daemon binding. In that case the owner of the
original Codex profile can repair a verified damaged image under the same
Linux account:

1. Identify the original `CODEX_HOME` and resolve its
   `packages/app-server-daemon/current` selection. The repair in the verified
   cases targeted `bin/codex` in that selected release. Compare its SHA-256
   with a trusted record of the executable that ran before the interruption.
   Stop if the record is missing, the release has changed, or the selected
   executable already matches.
2. Obtain the official Codex executable for that version and architecture.
   Verify the release archive against its published checksum, then verify
   that the extracted executable matches the pre-interruption SHA-256 from
   step 1.
3. During maintenance for that Codex profile, confirm its daemons and
   updaters are stopped. Acquire the native daemon operation lock before
   the package install locks. Codex can use a file or directory install
   lock depending on its environment, so hold both forms while repairing
   a shared package root. Preserve a private copy of the damaged executable.
   Stage the verified replacement on the same filesystem, preserve its owner
   and permissions, and flush the staged file. Recheck the selected path and
   original file identity, then publish the replacement by atomic rename and
   flush the affected directories. Leave Codex's current selection, updater
   marker, and settings in place.
4. Verify the selected executable now matches the trusted SHA-256. Use
   **Recover** on the original WebMux tile and verify the original Codex
   conversation opens. The original workspace, policy, and journal identify
   that conversation.

The older-checkpoint procedure was exercised on Linux AMD64 with both stable
and pinned Codex 0.177.3 profiles. Both reopened the original conversation
with zero model requests during recovery and one copy of the previously
committed tool effect. [Older-checkpoint repair tests](https://github.com/jordanhubbard/webmux/issues/1411#issuecomment-7672090102) ·
[Native lock tests](https://github.com/jordanhubbard/webmux/issues/1411#issuecomment-7672227059) ·
[WebMux repair implementation and verification](https://github.com/jordanhubbard/webmux/pull/1435).

## Native adapters

- Codex: identify the rollout file opened by the owning process or its children,
  validate its `session_meta` project and ID, and select `codex resume <id>`.
  Concurrent candidates remain ambiguous; timestamps do not select a winner.
- Claude Code: preserve an explicitly selected ID, or allocate an exact native
  session ID using the installed CLI's supported `--session-id` option. Qualified
  native SessionStart hooks additionally observe in-process clear and resume
  changes, as described below.
- Cursor Agent: preserve an explicit ID, or use `agent create-chat` and select
  that native ID when starting the interactive client.
  Recovery prefers the `cursor-agent` alias and verifies native help before
  using either alias: other products can also install an executable named
  `agent`. Unrelated clients pass through without Cursor session injection.
- OpenCode: allocate an exact native session through a temporary authenticated
  loopback server, stop that server, then select the ID in the normal TUI.
  No model turn is submitted during allocation.

Resume selectors use exact IDs, not `--last` or `--continue`. Supported explicit
restrictions (including read-only sandbox, Cursor ask/plan mode, Claude safe mode
and disabled tools) are preserved, along with Codex profiles. Claude additionally
retains supported model, agent, effort, settings-source, system-prompt-snapshot,
variadic tool rules and extra-directory options. Unsupported or incomplete
settings require manual restoration rather than silently dropping
their policy. Explicit sandbox/approval bypass flags are not carried into a
recovery command. CLI stdout stays
attached to the original TTY, and the wrapper must preserve interrupt behavior.
Native state availability, supported versions, original execution host and
project still require validation at the recovery action.

The descriptor also snapshots supported CLI state/configuration path variables
and their absence. It does not serialize the complete environment or credential
values. Literal relative paths are retained and interpreted in the original
working directory; changing their spelling can also change native account or
keychain identity. A separate preflight process uses the recorded roots, and a
scoped CLI child receives them after consumption. Neither operation changes the
broker or waiting shell's environment. WebMux pins its own evidence-cache root
before launching the shell, so a CLI-specific `HOME` or XDG override cannot
redirect or lose its recovery observations. Unsupported inline OpenCode settings
require manual restoration and are excluded from automatic native recovery.
A new server discards an inherited parent-terminal cache pin before creating its
own providers. OpenCode metadata probes use `--pure` so they do not execute a
second copy of user plugins. Canceled preflight closes its private native server.
A running Cursor Agent holds only its selected chat's store open, so WebMux
observes in-process Cursor chat switches from that open store
([details](#cursor-chat-switches-2026-11-12)). Claude has a separately qualified, scoped observer
for same-project conversation changes. Cross-project changes require manual
validation of invocation roots and policy.

Native identity provenance is saved in signed host observations and durable
controller activity. A `launch-selector` identifies the conversation requested
at startup; it does not establish the current conversation after an interactive
switch. `process-state` identifies an ID observed in the running process's
native state. The recovery preview explains this distinction. Automatic native
resume requires process-state evidence; launch selectors, native hook
observations and older records without provenance remain available only for an
explicit exact-session choice. Native hooks can stop reporting when settings
change, so their observations do not acquire automatic execution confidence.

### Daemon-backed Codex selection channel (qualification pending)

A shared Codex execution daemon owns rollout files independently of its terminal
viewers. A viewer's launch selector is therefore insufficient after an in-process
conversation switch. The experimental native patch for
[#706](https://github.com/jordanhubbard/webmux/issues/706) adds
`--selection-observer-fd` to the TUI. WebMux probes support before supplying an
anonymous pipe unique to that launched viewer. Released clients without the
option retain their existing behavior; caller-supplied channels are preserved.
Only direct native executables qualify. Script launchers remain manual because
they can advertise a child's help while closing inherited descriptors before
launching it.

The versioned channel reports only the launched PID, a monotonic sequence and the
settled selected UUID (or null). It carries no prompts, paths, credentials or
control requests. The native side closes inheritance before daemon bootstrap,
uses atomic nonblocking writes, and reports no selection for disconnected,
transitional, read-only or nonlocal views. The prototype admits embedded execution and the local-daemon target over a
private same-account Unix socket. Explicit remote targets, WebSocket and cloud
backends remain manual. A Unix socket can itself be forwarded: managed-process
verification of the local-daemon classification, including its default-path
alias, remains an execution-host qualification gate.

The receiving wrapper rejects wrong-process, replayed, oversized or unsupported
records. It independently checks the selected UUID against the invocation
account's native store and original project before signing `native-selection`
evidence for that terminal. Channel loss or an unverified selection removes
confidence while retaining the previous UUID as a manual choice. While this
channel is reserved, process-file fallback cannot promote an unrelated file
before the first report or overwrite a later selected conversation.

The matching native source is retained on the
[Codex prototype branch](https://github.com/jordanhubbard/codex/tree/fix/tui-selected-thread-observer).
Native build [`2edf03e`](https://github.com/jordanhubbard/codex/actions/runs/45319456514)
compiled the full TUI and CLI and passed five observer controls on macOS arm64.
It passed actual CLI/PTY A → B → A switches and daemon-loss demotion using
synthetic saved conversations, first over an explicit fixture socket, then on a
separate managed instance of the installed daemon binary. A further managed run
passed through the actual WebMux Go launcher, which created the native pipe,
verified native records and emitted signed recovery events. The qualification
verified each signature and launch instance and required all owned process
groups, including startup Git helpers, to settle. No model turn ran.

The subsequent native draft rejects explicit remote targets and direct private
sockets outside Codex's guarded execution directory. Its full native build and
positive/negative execution-host qualification are pending. The earlier artifact
results establish plumbing; they do not qualify this newer host policy.

Reproduce a managed-profile publisher run from the application directory using
Python 3, `lsof`, the exact native artifact/build receipt, and an independently
hashed installed daemon executable:

```sh
python3 scripts/qualify-codex-selection.py \
  --profile managed \
  --binary /absolute/path/to/codex-selection-prototype \
  --expected-sha256 BUILD_RECEIPT_SHA256 \
  --daemon-binary /absolute/path/to/installed/codex \
  --daemon-sha256 INSTALLED_DAEMON_SHA256 \
  --output /absolute/path/to/new-receipt.json
```

Add `--webmux-binary /absolute/path/to/built/webmux --webmux-sha256 HASH` to
exercise the actual WebMux launcher and signed consumer channel instead of
reading the native pipe directly. The helper must be built from this branch.
Add `--companion` in managed mode to require a second native viewer on that same
daemon: it must remain on C while the primary switches A → B → A, then switch to
B without changing the primary's selected A. Both must demote on daemon loss.
This concurrent-viewer mechanism control passed on the earlier artifact; the
current native host policy still requires its own rerun. `--reconnect` additionally
requires the same viewers to recover their selections after replacing only the
isolated daemon; it records daemon replacement separately from continuity.
The first reconnect qualification stopped before replacement on interleaved PTY
metadata ([#717](https://github.com/jordanhubbard/webmux/issues/717)). After aligning
the qualifier with the product decoder's malformed-frame discard behavior, the
same-viewer selection reconnect control passed on the earlier artifact. One
malformed frame was discarded; fresh authenticated loss and selection events
still met the original deadlines. `framing_integrity_qualified` remains false for
that receipt and #717 remains open. No malformed frame counts as evidence. This
harness checks the signed stream unless `--host-cache` is also supplied. That
option provisions only private recovery state and an unused coordination
socket directory through the real host RPC, enables fixture capture, rejects a
wrong key, and requires independently signed host snapshots at A, B, A, loss
and reconnect. It starts no durable provider or coordination listener. This
host-state control also passed on the earlier artifact with strictly increasing
saved revisions. It does not qualify controller or SSH recovery.
`--profile remote-negative` requires selection to stay unavailable over an
explicit remote fixture socket. `--profile legacy-remote` retains the original
positive publication test for the earlier artifact only.

The script creates a private `CODEX_HOME`, synthetic history, configuration and
execution socket. Managed mode seeds a private package selection pointing to the
read-only supplied daemon executable, disables its updater before launch, and
uses the actual lifecycle CLI to start and stop that separate instance. It
attaches the TUI through the verified managed default-path alias. It checks all
binary hashes before launch and requires complete owned-process cleanup before
marking a receipt passed. A detached daemon's absence is recorded separately
from waitable child exit codes. Startup helpers are signaled only after their
account and fixture working directory are verified. Existing user sessions are
not targets. Failure receipts and logs are retained, including cleanup failures.

Reconnect, host-boundary controls and current-head native/consumer qualification
remain release gates. Automatic native resume
remains gated.
Task-management MCP handoff (#707), active coding work and four-session survival
(#710) require their own complete qualification.
Codex (direct process) and Cursor now have process-state observers. OpenCode
1.19.5 exposes no selected conversation outside its interface
([details](#opencode-conversation-switches-2026-11-12)), so OpenCode recovery
stays an explicit choice of the launched conversation.

On 2026-11-09, the provenance qualification passed through real provider loss,
explicit native continuation and a new remembered-marker assistant response for
all four installed CLIs. Codex's embedded-profile case retained `process-state`;
Claude, Cursor and OpenCode retained `launch-selector`, with no promotion to a
verified active conversation. Broker regressions exclude launch selectors,
unavailable identity and legacy records from automatic execution while retaining
explicit continuation. Private manifests are under
`~/.local/share/webmux/recovery-qualification/`:
`configuration-06d50078-ee29-4d00-869c-d876e49323e0/manifest.json` (Codex/Claude)
and `configuration-a7b9d883-cfb0-4707-9013-2c33f86e0deb/manifest.json`
(Cursor/OpenCode). Both used executable SHA-256
`c7cceea75c096b58f9f5e0ff3c2009c05cc8de5a40cf32221e027e2374140515`.

## Acceptance record

| Requirement | Current evidence | Remaining work |
| --- | --- | --- |
| Durable owner-scoped activity and log references | Broker tests persist before shutdown; native VM SIGKILL/reboot retain activity and original transcript references | Remote/managed lifecycle qualification |
| Real shell command and directory capture | Bash/Zsh PTY probes preserve exit status; real WebMux local workflow records a long-running command, arguments and directory | Retain the separate Zsh probe in the qualification harness |
| Native conversation identity | All four installed CLIs recover a marker through WebMux provider loss and native recovery action; new native assistant records prove continuity; native preflight rejects another project; configuration-root and named-profile qualification below | Codex `-c` overrides and options that change the working root or worktree stay manual; OpenCode switches await upstream ([details](#opencode-conversation-switches-2026-11-12)) |
| Safe retained history | Bounded suffix, ANSI/OSC/C1 stripping, rotation and path controls; real local recovery retains the marker in API/UI history; redraw blank rows compacted only in the preview | Additional lifecycle/transport qualification |
| Surviving providers | Local, SSH and native mosh reconnect/restart/SIGKILL preserve provider and pane PIDs and job count; independent Linux user scopes avoid service-cgroup cleanup | Managed-provider qualification |
| Recovery preview and continuation | Owner-scoped API and browser actions; separate replay/handoff approval; broker tests for opt-in native auto resume and uncertain-outcome exclusion | Managed lifecycle integration and additional CLI lifecycle cases |

Mosh synchronizes terminal screen state rather than an arbitrary byte stream.
Its recovery metadata path uses the separate authenticated SSH control channel
and must not
repurpose clipboard operations as a metadata channel. Pause behavior and
execution-host ownership apply to that path as well.

## Continuation control

Recovery actions must not be submitted as typed terminal input. A prompt-ready
observation can become stale while a user edits a partial command or starts an
application. A revision check alone cannot make that input safe. The unpublished
typed-input prototype was removed. The recovery-action HTTP endpoint now uses
the execution-host worker instead.

Provider startup, broker actions and browser continuation controls are connected
to the execution-host worker. The real local browser workflow exercises the full
path with a long-running job and an explicit approved replay. The browser also
previews recorded work for disconnected terminals.
Its fixed `--recovery-rpc` helper reads one bounded JSON request from stdin;
authentication keys and action payloads never travel as typed terminal input.
The RPC `ensure` operation provisions a stable tmux provider through a private
stdin script. Native tmux tests confirm that concurrent reconnects create one
provider, a surviving process keeps its PID, and a lost provider with recorded
activity receives the startup wait gate. The SSH control client uses a fixed
remote helper command, configured account/key/port and a bounded JSON pipe;
native SSH and mosh lifecycle qualification is recorded below.

On Linux, a tmux daemon created inside the WebMux service would inherit its
cgroup and be killed by the service's normal `KillMode=mixed` cleanup. Provider
creation therefore uses an independent transient scope under the same account's
systemd user manager when available. It retains the private stdin provisioning
path. The helper verifies actual provider cgroup ownership and reports a fallback
warning if jobs remain bound to the service. It does not change the service's
kill policy or enable lingering on the user's host.

Provider scopes explicitly use `OOMPolicy=continue`. A workload killed by the
kernel must not cause systemd to stop the shared tmux server and unrelated
terminals. This preserves surviving processes; it cannot restore a process the
kernel killed, protect the tmux server from a direct OOM kill, or change an
already-running provider's scope policy. Native Linux qualification is available
with `WEBMUX_QUALIFY_PROVIDER_OOM=1 go test ./internal/recovery -run
TestProviderWorkloadOOMPreservesOtherSessions -count=1` from `webmux/server`.
It triggers an OOM within a private, swap-disabled 64 MiB cgroup and checks that
both original unrelated pane processes survive.

The control path has these boundaries:







The native identity tests must also cover changing conversations inside one CLI
process. An initially selected conversation ID is not sufficient evidence after
the user switches sessions. Codex and Cursor now recheck their owning
process's open native state instead of permanently caching the first selector,
and Claude has a scoped hook observer. OpenCode exposes no switch to observe
([details](#opencode-conversation-switches-2026-11-12)). Ambiguity requires an explicit fallback,
not a timestamp-based guess.

Remaining native integration includes observing active-session changes in each
interactive CLI, distinguishing a requested selector from verified active native
state, and extending supported invocation-specific settings without discarding
their policy. Configuration roots, a named Codex profile and the recorded
restrictions now have native continuation evidence below. Never carry
approval-bypass flags into a recovery command. The
four basic WebMux continuation paths now have native conversation proof below.
Those checks do not cover interactive session switches or every configuration
override.

Control tests exercise the real Unix socket, persisted consumption across a
worker's exit, stale and foreign requests, failed preflight, a revision change
during preflight, independent transcript/replay consent and one-time retrieval
of an approved replay script by its startup shell. A subprocess with its own
controlling PTY verifies that complete and partial input typed while waiting
cannot reach the reader started after recovery. These are worker/lifecycle
checks, not evidence of conversational CLI recovery or host-reboot acceptance.

Host lifecycle qualification uses a disposable native VM. Do not reboot
the user's workstation or existing shared workers. WebMux CLI-flow acceptance
needs a synthetic conversation marker recovered by each named CLI through its
continuation action, beyond
empty-session allocation/export or mocked adapter assertions.

## Native host lifecycle qualification

The disposable ARM64 QEMU guest passed orderly WebMux restart, abrupt SIGKILL,
actual guest host reboot, approved continuation and repeated reconnect tests on
2026-11-09. The guest uses the recommended systemd user-service model with
`KillMode=mixed`; its tmux provider runs in a separate user scope. Restart and
SIGKILL preserved provider PID 3227, pane PID 3228 and one job execution. Reboot
changed boot ID from `772b4a10-70fc-4867-af3e-84f8a3d1fdeb` to
`8c1097a8-c4c0-4245-adc7-e364a38257c9`, started a new waiting provider and kept
the execution count at one until explicit approval. Approved replay increased
the count to two. An identical action request and three reconnects kept it at
two and retained the original transcript reference.

A second complete run also performed atomic executable replacement. The update
artifact was built from commit `72285783b05c8529124e9be0f53a3eee22ab945d`,
SHA256 `b7877003c87d6d58cc136653ebb3f5bda05b7f55acf00ee50faa7372ba7db382`,
and differed from the retained baseline binary. Service PID changed from 2156 to
2574 while provider PID 1760, pane PID 1761 and one execution were preserved.
The installed guest hash was checked against the update artifact. The run then
passed SIGKILL and another actual reboot, from boot ID
`8c1097a8-c4c0-4245-adc7-e364a38257c9` to
`5a60bef7-c6ab-4307-b1a1-d953f1d70859`, followed by the same approval,
duplicate-request, retained-history and three-reconnect checks.

The fixture is based on the official
[Ubuntu Noble ARM64 image](https://cloud-images.ubuntu.com/noble/20261017/),
SHA256 `50e24e1fb79e89116e939d90aa7738f7af48c442fa1bc2510131e0b39c50348e`.
Its disk, private SSH key, QMP socket, source/binary receipt, service definitions
and JSON lifecycle receipt are retained under `_build/recovery-vm/`. This is a
real kernel reboot, not a process restart or mocked lifecycle signal.

The harness verifies the private QEMU process/socket and known fixture account
before running. It submits only a synthetic fixture job:

```bash
python3 scripts/qualify-recovery-vm.py --vm-root /absolute/path/to/disposable-fixture
# Add --update-binary /absolute/path/to/a/different-linux-arm64-webmux to
# exercise atomic executable replacement while preserving the provider.
```

The local VM and remote transport runs qualify provider lifecycle behavior.
Conversational CLI checks are recorded separately below; managed-provider
recovery remains open.

### Remote SSH and mosh

`scripts/qualify-recovery-remote.py` starts its own private controller and targets
only the verified disposable QEMU guest. Each transport passed controller
restart, controller SIGKILL, actual remote kernel reboot, explicit approved
replay and three reconnects. The native mosh run disables SSH fallback and
records a running descendant `mosh-client` at every stage. Separate authenticated
SSH snapshots capture its command metadata; screen rendering is not metadata.

SSH preserved provider/pane PIDs 2229/2230 across controller failures. Guest reboot
changed boot ID `2f11b5d2-254b-4573-8f1b-4ec6d9723fa2` to
`df1794d5-253c-429c-9964-db03c3f68540`. Mosh preserved PIDs 3513/3514; its reboot
changed boot ID `66fbf6c5-3bf1-411a-90e1-a52cf4a76804` to
`2f11b5d2-254b-4573-8f1b-4ec6d9723fa2`. Both retained execution count one until
approval, then count two after duplicate receipt lookup and repeated reconnects.
Original transcript references and pre-interruption markers remained available.

Receipts under the private VM evidence root are
`ssh-controller-8105a648-90d0-4c83-8df3-d5820c0e5fd6/receipt.json` and
`mosh-controller-da5d9c02-762d-4cc5-868a-46a54f207bfb/receipt.json`.
An earlier mosh attempt fell back to SSH and does not qualify mosh. Native
testing exposed mosh's option permutation: the launcher now terminates its own
options before the destination so remote `--session-attach` is passed to WebMux.

## Native conversation qualification

The Codex WebMux continuation path also passed a real interactive check. A
recorded running Codex provider was destroyed, then the structured native
recovery action resumed the same project and native ID. The new invocation kept
`--sandbox read-only`, `--no-daemon` and `--no-alt-screen`. A new assistant message
in the native rollout returned the earlier synthetic marker plus a fresh
post-recovery phrase; existing screen history was not the success oracle.
The private receipt is
`_build/recovery-qualification/webmux-native-15c396bf-4d2f-4253-bc1f-ceda0719dd62/codex-conversation-receipt.json`.
The following probes qualify the other named CLIs; session switching remains separate.

Claude Code also passed the WebMux provider-loss/native-action path. The installed
CLI updated from 2.1.318 to 2.1.321 during qualification; the supported resume
options were verified again. The resumed invocation retained `--safe-mode` and
`--tools ""`. A new assistant record in the original native JSONL returned the
earlier marker plus a fresh post-recovery phrase. Its receipt is beside the
Codex receipt as `claude-conversation-receipt.json`. The HTTP test client timed
out while waiting for preflight; the durable intent showed consumed and the
already-started native client was inspected without submitting another action.

Cursor Agent 2026.11.05-86047df passed the same WebMux continuation path with
`--mode ask --sandbox enabled` retained. The new assistant text was verified in
new JSON assistant blobs in the original project-scoped SQLite store, excluding
all blob IDs present before provider loss. Its private receipt is
`cursor-conversation-receipt.json` beside the Codex/Claude receipts. The executable
used was the verified `cursor-agent` alias, while `agent` resolved to Grok.

OpenCode 1.19.5 passed with `--pure --agent plan` retained. Its new assistant
message was verified by native export from the same session, excluding every
message ID present before provider loss. The receipt is
`opencode-conversation-receipt.json` in the same fixture directory. Thus all four
installed CLIs have actual WebMux provider-loss/native-action continuation
evidence, in addition to the separate headless checks. Interactive conversation
switches and managed lifecycle recovery remain open acceptance work. The tested
configuration-root/profile cases are recorded below.

### Original CLI configuration and profile qualification

`scripts/qualify-recovery-configuration.py` passed all four installed CLIs with
the private controller deliberately configured to use different state roots.
After provider loss, preflight and the resumed CLI used the original descriptor's
roots, including absence of an override. The before/after native argv matched,
and every CLI produced a new native assistant answer containing its previous
synthetic marker plus a fresh post-recovery phrase. Repeating the action returned
its consumed receipt. No transcript context was submitted.

Codex 0.167.0 retained a private `webmux-qualification` profile and read-only
sandbox. New native hook-trust prompts were answered by continuing without
trusting hooks. Claude Code 2.1.321 retained an unset `CLAUDE_CONFIG_DIR`, which
restored its original authenticated default despite the controller's override.
Cursor Agent 2026.11.05-86047df and OpenCode 1.19.5 retained their recorded roots
and ask/sandbox or plan restrictions. The private manifest is
`~/.local/share/webmux/recovery-qualification/configuration-99f75e1b-b49c-4173-84e1-15cfe5a3be67/manifest.json`,
with binary SHA256
`1ef5a0db50f3414da3b11003b90e5e26fcbdcff59370600fa78869bbba9f0fb1`.

Earlier fixture attempts did not qualify Claude: an invented configuration root
opened onboarding or lacked that root's native authentication. Those failures
are retained separately; they were not counted as recovery success. The harness
now preserves the already-authenticated native root or its original absence.
It references existing state paths rather than copying credentials and keeps
new fixture profile/state files in its private directory.

```bash
python3 scripts/qualify-recovery-configuration.py \
  --binary /absolute/path/to/standalone-webmux \
  --manifest /absolute/path/to/synthetic-native-manifest.json
```

These checks establish the tested root/profile cases, not interactive session
switches or every possible CLI flag/custom settings payload. Unsupported custom
settings continue to require explicit manual restoration.
The four-CLI root/profile comparison used `--no-daemon` for Codex. A separate
shared-daemon explicit-selection check now passes below; observing the active
conversation after in-process switches remains open acceptance work.

The configuration harness also accepts `--cli codex --codex-daemon` to exercise
explicit native continuation with the normal daemon, without the private
profile or `--no-daemon`. A failed
case writes a manifest with `passed: false`, the executable hash, last activity
and any completed receipts before fixture cleanup. A successful embedded case
must not stand in for this separate daemon case.

An earlier 2026-11-09 build displayed the synthetic conversation in the default
Codex 0.167.0 daemon case but cleared its explicitly selected native ID when the
TUI had no owned rollout file. That data-loss behavior is now corrected: a
verified native file for the exact selector/project is retained as a manual
choice. Later owned-process observations replace it; loss of observed ownership
removes automatic confidence while retaining the last known reference. This
does not establish which conversation is active after an unobserved switch.
Four observation experiments did not qualify a replacement:

- Routing through `--remote` rejected the original read-only sandbox override.
  That changes invocation semantics and is not used by the recovery adapter.
- Native TUI recording reported event kinds, including a conversation switch,
  without the selected conversation ID in the tested records.
- Native SQLite logs distinguish processes with a PID and process UUID, but the
  tested TUI records did not report its current conversation after resume and
  `/new`. Process-scoped log presence does not establish native identity.
- Injecting SessionStart hooks through `-c` produced Codex's warning that command
  configuration overrides require embedded mode. This does not establish
  shared-daemon observation. Only the fixture's reviewed metadata hook was
  trusted; existing hook trust and the shared daemon were not changed.

[Official Codex hook documentation](https://learn.chatgpt.com/docs/hooks) defines
session IDs and transcript paths in hook input. A viable integration still needs
to prove native lifecycle delivery, terminal ownership and conversation switches
while retaining the user's launch mode and hook policy. No unqualified observer
or permission workaround is installed by these experiments.

The corrected explicit-selection path passed real shared-daemon continuation
with Codex 0.167.0. WebMux retained the selected conversation and its native
state file after provider loss, accepted an explicit native action, and received
a fresh assistant record containing the earlier marker plus a new test phrase.
The native invocation retained `--sandbox read-only` and `--no-alt-screen`,
without adding `--no-daemon` or changing to remote mode. Both observations stayed
`launch-selector`; automatic recovery remained ineligible. The daemon's native
Unix peer PID `23567` and start time `2026-11-09 10:03:13` stayed unchanged.
Controller roots deliberately differed from the CLI's original roots.

Private receipt:
`~/.local/share/webmux/recovery-qualification/configuration-789c40d0-f922-480a-a61b-f5b87206a6ef/manifest.json`.
Executable SHA-256:
`215a449d59da42f09c4cbbb1390ec9a93438f69e7a6d311721019430fd25d1af`.
Qualification script SHA-256:
`42d36577e0cd9a57eefd5b07a842be72b18bc1b6ba73b4ccff7f8fc53672b846`.
The harness verifies its source stays unchanged and compares the daemon's native
peer PID/start identity before and after continuation. This qualifies explicit
recovery of the selected conversation, not automatic recovery of whichever
conversation is current after a switch.

### Codex shared-daemon observation (2026-11-10)

A further review of Codex 0.167.0 and upstream `main` through
`rust-v0.169.0-alpha.7` found no observation point that identifies a TUI's
current conversation while preserving the default daemon launch mode and
explicit sandbox policy:

- `thread/loaded/list` returns only the daemon's loaded thread IDs, with no
  per-connection mapping; `server/diagnostics` reports process gauges.
- The TUI session log (`CODEX_TUI_RECORD_SESSION`) records `/new` as a variant
  only. Outbound `UserTurn` ops include a `client_user_message_id`, but the
  daemon does not persist it in rollout records or thread items
  (`clientUserMessageId` appears only in turn/steer/queue inputs), so it cannot
  join a terminal to a thread. Matching prompt content or timestamps is not used.
- A transparent relay on the TUI's own connection reliably observes thread IDs in
  `thread/start`/`thread/resume` responses and `thread/started`, but requires
  `--remote`, which rejects the original `--sandbox read-only` override.
- The daemon socket is derived from `CODEX_HOME`; no separate socket override
  exists, and changing `CODEX_HOME` moves all native state.

**Decision (owner, 2026-11-10): Codex in default daemon mode is manual-only.**
Explicit selections remain qualified for manual continuation and observations
stay `launch-selector`; automatic recovery is not offered for these launches,
and WebMux does not change the user's launch mode to obtain evidence. A local,
opt-in way for the TUI to report its current thread was requested upstream as
[openai/codex#60625](https://github.com/openai/codex/issues/60625). Revisit when
that or an equivalent ships. A per-terminal `--no-daemon` opt-in was considered
and deferred.

On 2026-11-09, real two-process synthetic-marker checks passed for Codex
0.167.0, Claude Code 2.1.318, Cursor Agent 2026.11.05-86047df and OpenCode
1.19.5. Each first process exited before a second process selected its exact
native conversation ID and returned the remembered marker. The gated native
preflight test also passed for all four: it accepts their real native metadata
in the recorded directory and rejects the same ID from another project.
These checks do not establish interactive session-switch tracking, the WebMux
continuation path, transport recovery or reboot acceptance.

The retained harness uses installed authentication, submits only synthetic
content, and saves private evidence and projects outside existing Git checkouts:

```bash
python3 scripts/qualify-recovery-native.py
# Or select adapters with repeated --cli codex / --cli claude / ... options.
# The final JSON line gives the manifest's absolute filename.
```

Run metadata preflight on the same host and account using that explicit file:

```bash
cd webmux/server
WEBMUX_QUALIFY_NATIVE_MANIFEST=/absolute/path/to/manifest.json \
  go test -race -v ./internal/recovery -run TestQualifiedNativeConversationPreflight
```

The live checks uncovered two compatibility requirements now covered by
regressions: successful help can be written to stderr, and changing a subprocess
directory must also update its `PWD` environment. Identity commands continue to
read stdout alone; successful help includes both streams. Metadata output is
bounded during capture. No project-ownership validation was relaxed.

### Cursor chat switches (2026-11-12)

The Cursor Agent TUI opens `chats/<md5 of the project path>/<chat ID>/store.db`
under its configuration root when a chat is loaded, and closes it when the user
switches chats with `/resume`. A new chat has no store until its first turn.
WebMux's CLI wrapper now polls the open files of the agent's process tree (the
same bounded scan as Codex) and accepts a store only under the recorded
project's chat directory. Two open chats give no answer. An observed store sets
`process-state` evidence for that chat; losing it after an observation drops
current-state confidence (`unavailable`) while keeping the last chat for an
explicit choice. Before the first observation the launch selector stays.
Windows Cursor file descriptors are not observed. The Windows Codex observer
below is separate and does not enable Cursor observation.

`scripts/qualify-recovery-configuration.py --cli cursor --cursor-switch`
passed on 2026-11-12 with Cursor Agent 2026.11.11-b912975 (which updated
itself from the earlier qualified 2026.11.05). Through WebMux it resumed the
synthetic chat `6e902534-c8a6-45b0-8d92-bdb85f085158` (observed as
`process-state`), created a second synthetic chat in the same fixture project
with one turn, and switched to it in the running TUI with its own `/resume`
picker. WebMux followed the switch to
`70af6638-c988-4c1d-952f-b84bff3871f5` with `process-state`. After the provider
was killed, the native recovery action ran
`cursor-agent --resume 70af6638-… --mode ask --sandbox enabled`, kept that
evidence, and the resumed chat answered with its own marker plus a fresh nonce.
Receipt: `~/.local/share/webmux/recovery-qualification/configuration-0ad5570a-c49a-4c0a-bab8-a32c8a70d234/manifest.json`;
WebMux SHA-256
`e3d00f22a8ca1dd6e116263726cfebf8dd787ef070f77848f57b0edd8c16e9e3`; harness
SHA-256 `04654946a8f5631f18e3d30f863d6a5e2e91f8afa307856b9f5aa64c151765d3`.

The ordinary Cursor configuration run now expects `process-state` and passed
(`configuration-c07ed5fb-5db7-43ea-bc5c-b1b4aac0915a`, harness before the final
receipt-label change). Because Codex shares the open-file scan, its
embedded-profile run was repeated and passed with Codex 0.167.2
(`configuration-120903e7-e371-4716-bee6-1277d168dc97`, final harness).

With process-state evidence a Cursor conversation becomes eligible for the
owner's opt-in automatic native resume, like direct-process Codex. Earlier
failed attempts in this run are retained: two harness picker-handling errors
and one that checked evidence before the resumed agent had opened its store.

### OpenCode conversation switches (2026-11-12)

Probed with OpenCode 1.19.5 (Homebrew, macOS) on a synthetic conversation in
its fixture project, launched with `--port` and a private server password so
its own API and `/event` stream could be watched. Switching to a second
synthetic conversation with the TUI's `/sessions` picker produced no `/event`
bus event, no log line and no change to its state files. All conversations
share one `opencode.db`, so open files cannot identify the current one. Its
`/api/session/active` endpoint lists only conversations currently running a
turn. The first observable sign of the switch is the next prompt
(`message=loop session.id=…` in the shared log, message events on `/event`).

Decision (owner, 2026-11-12): do not add last-prompt tracking, which would
change how WebMux launches OpenCode and still not show the selected
conversation. OpenCode recovery continues to offer the launched conversation
as an explicit choice (`launch-selector`, never automatic). Upstream request:
[anomalyco/opencode#54329](https://github.com/anomalyco/opencode/issues/54329),
which asks for a TUI session-selected event and a query for attached TUIs'
open sessions; WebMux's external-client use case was added there. Newer
OpenCode TUI plugins can read the current route client-side; revisit when a
supported OpenCode release exposes the selection to an external client.

## Scoped Claude conversation observations

The macOS/Linux implementation for Claude Code 2.1.322 adds only a
SessionStart hook through per-invocation settings. It observes native startup,
clear and resume events without writing user/project settings or altering
permission rules. Hook merging and policy restrictions remain Claude's own
[settings and hook behavior](https://code.claude.com/docs/en/hooks). Existing
`--settings` or `--setting-sources` invocations, bare/safe mode, safe-mode
environment overrides, explicit `--agent` invocations and unqualified versions keep the original
launch path and manual evidence. Native managed-only or disabled-hook policy is
never overridden.

The callback sends bounded native JSON to a private per-launch Unix channel.
The receiver authenticates its token and OS peer process ancestry, rejects
subagent callbacks and unknown event sources, and validates the declared native
state file against the recorded project. Hook stdout stays empty; terminal
history and instructions are not sent through this channel. Nested coding CLI
commands cannot replace the foreground CLI's recovery identity. Logging pause
suppresses persistence while retaining prior evidence. Normal completion drains
already authenticated callbacks before saving the final activity.

The preview labels this provenance `native-hook` and explains why it remains
manual recovery evidence: hook settings can stop subsequent observations.
Cross-project changes remove current-identity confidence and preserve the last
known conversation for an explicit choice. This does not qualify automatic
Claude recovery, native Linux/Windows execution, remote hooks or every hook
configuration. Linux and Windows builds are checked separately from native
conversation proof.

The native macOS check passed `/clear` into a new conversation, `/resume` back to the
original, and `/resume` into the new conversation again. After actual tmux
provider loss, the structured native recovery action selected the new ID rather
than the original launch selector. A fresh assistant record returned the new
conversation's synthetic marker plus a fresh phrase. The recovered observation
matched the new waiting worker's instance, restrictions and original roots.
Duplicate recovery returned the consumed receipt. Native permission-settings
checksums stayed unchanged; the fixture provider was removed afterward.

Private receipt:
`~/.local/share/webmux/recovery-qualification/configuration-cbeb3e1c-c037-492a-be3f-a9f93c85ab30/manifest.json`.
Recovered native ID: `c91820c5-636f-4ccc-9731-b9a80087da40`.
Executable SHA-256:
`1a391c73434bc9f2c8f19b9326e03f97d406a03aa7c499a4044558d20bf31259`.
Qualification script SHA-256:
`9598ecc81084e1f7daef6f5fdf07c6b8de44bb98a318d37a6dd19119569f8aff`.

```bash
python3 scripts/qualify-recovery-configuration.py \
  --binary /absolute/path/to/standalone-webmux \
  --manifest /absolute/path/to/synthetic-native-manifest.json \
  --cli claude --claude-hooks
```

Earlier negative fixtures remain evidence: one exposed alias dispatch into the
coding CLI instead of the private helper; another raced the wrapper's initial
selector before the authenticated callback. The alias regression and the
new-worker/provenance wait conditions now cover these failures.

## Unsupported invocation options

Codex, Cursor and OpenCode also reject unknown or incomplete recovery options
rather than silently dropping them. Exact native selectors are replaced;
supported restrictions retain their original values. Unknown sandbox values
require manual recovery. Explicit bypass modes are omitted. Settings without a
qualified preservation path receive a manual explanation in the preview. This
leaves the original CLI launch unchanged; it limits the proposed recovery
action.

Since 2026-11-12 these settings are also resumed as given:

| CLI | Kept | Left out (the resumed CLI asks instead) | Still manual |
| --- | --- | --- | --- |
| Codex | `-m`/`--model`, `--search`, `--add-dir` (repeatable), `--oss`, `--local-provider` | `--approve-for-me`, `--dangerously-bypass-hook-trust` | `-c`/`--config`, `-C`/`--cd`, `--worktree`, `-i`/`--image`, `--remote` |
| Cursor | `--model` (including bracket parameters), `--add-dir`, `--plugin-dir` | `-f`/`--force`, `--auto-review`, `--approve-mcps`, `--trust` | `--workspace`, `--worktree`, `--api-key`, `--header`, `--endpoint` |
| OpenCode | `-m`/`--model`, any named `--agent`, `--mini`, `--no-replay`, `--replay-limit`, `--print-logs`, `--log-level` | `--prompt` (never replayed) | `--port`, `--hostname`, `--mdns`, `--cors`, `--fork` |

A named OpenCode agent is resumed by name, as Claude's named agents are; its
definition stays in the user's configuration. Options that change the working
root or start a new worktree stay manual because recovery validates the
recorded project. The preflight still requires each kept option to appear in
the installed CLI's own help.

Qualified on 2026-11-12 through real WebMux provider loss and the native
recovery action (`scripts/qualify-recovery-configuration.py --model CLI=MODEL`):

| CLI | Model given | Native record after recovery |
| --- | --- | --- |
| Codex 0.167.2 | `-m gpt-6-luna` (not the configured default) | Resumed command kept `-m gpt-6-luna`; the rollout's new turn records `gpt-6-luna` |
| Cursor 2026.11.11-b912975 | `--model gpt-5.2` (not the default) | Resumed command kept it; the chat records `lastUsedModel: gpt-5.2` |
| OpenCode 1.19.5 | `-m nvidia-inference/aws/anthropic/bedrock-claude-sonnet-4-6` | Resumed command kept it, but OpenCode used the conversation's existing model for both the original and the recovered launch: with `--session`, this version does not switch a conversation's model |

Each resumed conversation answered with its earlier marker plus a fresh nonce.
Receipts: `configuration-b8385b09-1bb6-42fc-9de2-c2d1d84994d0` (all three, with
Codex and OpenCode on their default models) and
`configuration-5a2f913a-093d-400e-9864-22ea7025813a` (Codex and OpenCode on
non-default models), under `~/.local/share/webmux/recovery-qualification/`.
WebMux SHA-256
`2e140579232cc5b2f18a0462916d09ecbf500934ad125c6d501c623f015b1252`; harness
SHA-256 `2e384fd8414dce22e63edcc68bf626d244ea6460411e043e765b62fbb4154f53`.

After this change, all four named CLIs passed real provider loss, explicit
native recovery and fresh remembered-marker responses with original supported
configuration roots and restrictions. Private receipt:
`~/.local/share/webmux/recovery-qualification/configuration-c84a70e7-c30e-413b-9eb0-edb26f434992/manifest.json`.
Executable SHA-256:
`5a020592f8d943230a51f87ca3f350046dfd6556f903ccb54e90ae83f967b9d5`.
Qualification script SHA-256:
`e2ed9340d13f735e576ede95f9edf725b4f3706f1ef812be3e1b4509dbbab63d`.
The full Go race suite and vet passed. An earlier attempt used a development
binary without embedded assets and stopped before controller startup; its
negative manifest is retained and does not count as native evidence.

## Claude invocation settings

Claude recovery parses supported invocation settings explicitly. Variadic
`--tools`, `--allowedTools`, `--disallowedTools` and `--add-dir` values retain
their order, including an explicitly empty tool list. Named model/agent, effort,
permission mode, settings sources and system-prompt snapshot selection are kept.
Original conversation selectors are replaced with the exact recorded ID, and
initial prompts and permission bypass flags are not replayed. Unknown flags,
opaque settings, custom prompt payloads and incomplete options produce a
bounded manual-recovery explanation when first observed, so the preview does
not offer an action that discards those settings. Inline agent JSON is redacted
from saved command arguments.

A real Claude Code 2.1.322 conversation on macOS passed provider loss followed
by the explicit WebMux native-resume action. The resumed invocation retained
its model, named main-session agent, plan mode, disabled tools, allow/deny rules,
project-only settings sources, effort, extra directory and snapshot setting.
A new assistant record returned the earlier marker, a fresh test phrase and the
agent-profile tag, which was never supplied in the user prompt. The native ID
was unchanged; the recovered activity belonged to the new worker instance.
The duplicate request returned its consumed result. The generated profile and
native permission-settings file checksums remained unchanged.

Private receipt:
`~/.local/share/webmux/recovery-qualification/configuration-126af277-39c9-49f2-9660-5f57ef997e1e/manifest.json`.
Executable SHA-256:
`2c878c3d81fe92fc15b7cc32f0686f493c3773331bf412a5fc63c18f9a3ab202`.
Qualification script SHA-256:
`e2ed9340d13f735e576ede95f9edf725b4f3706f1ef812be3e1b4509dbbab63d`.

The harness's `--claude-options --trust-owned-project` mode creates a private
project and approves the native trust prompt only after checking the exact
project path, sole generated profile file, absence of symlinks and profile
checksum. This uses Claude's native project-trust flow and records that choice;
it can add a native project-trust record. It does not change WebMux recovery's
trust behavior. Without the explicit harness flag, the prompt remains pending.
Fixture providers and generated active profile files are cleaned up; receipts,
profile definitions, logs and failed attempts remain available. Earlier failed
runs exposed an unavailable profile and a pending trust prompt; neither proved
recovery. This evidence covers the tested local invocation, not every Claude
setting, remote host or native Windows execution.

## Windows native baseline (2026-11-12)

On a native Windows 11 Enterprise AMD64 target, Codex 0.153.0 authenticated
through target-local device login. Two separate native executable invocations
created and resumed the same exact conversation ID: the second turn returned
the synthetic marker from the first turn without receiving it again. Both
used `exec --ignore-user-config --skip-git-repo-check --sandbox read-only
--json`; resume additionally selected the recorded ID. No tool actions were
observed. The CLI emitted warnings about an unknown enterprise
`ultrafast_mode` requirement; these were retained rather than suppressed.
This is headless native conversation continuity, not a WebMux recovery receipt.

Evidence is retained on that target below
`%LOCALAPPDATA%\WebMuxRecoveryQualification\native-28f90700c7e54716b2cd025055387a2d\`.
The native Codex executable SHA-256 is
`0f8ed9678bca539aa6517adb0c8d50ad9a94ff5df4d21e149ae700d219fff69d`.
No authentication files were copied between hosts.

Native Windows tests reproduced an adapter lookup defect: the original
resolver required Unix executable permission bits and did not append `.exe`
to suffixless resume commands. The fixed resolver accepts native `.exe`
files, excludes shell wrappers, relative PATH entries, itself and the helper
directory, and preserves Unix executable/symlink handling. The identical
Windows tests failed against the prior resolver and passed against the fix
on the native target. The npm `codex.cmd` wrapper is outside this native
executable contract; this probe scoped its original PATH to npm's native
vendor executable directory without changing the account's PATH.

Windows still lacks a qualified durable lifecycle provider and shell
capture/alias integration. The waiting worker is covered separately below.
Controller restart/update/crash,
survivor reattachment, explicit recovery, duplicate prevention and actual
host reboot remain unqualified on Windows. The shared-daemon/manual-resume
boundary and unsupported-invocation fallbacks still apply. #318 stays open.

## Windows recovery worker (2026-11-12)

The internal Windows recovery worker now shares the Unix worker's authenticated,
revision-bound action acceptance and durable once-only receipt. It advertises
an AF_UNIX socket in a temporary directory with a protected DACL granting access
only to the execution account. It suppresses echo, discards queued console
input while waiting, joins its input drainer and restores the original console
mode before handing the console to an approved native CLI or returning to the
startup shell. Cancellation restores the mode and removes the socket too.
Windows shell replay is rejected before consumption: Windows command capture
and a shell evaluation contract remain unimplemented.

The native Windows 11 AMD64 target passed ten repetitions of the socket,
access-control, replay-rejection and real ConPTY handoff controls. Both approval
and cancellation discarded complete and partial drafts; the following reader
received only newly submitted input. Wrong-key requests were rejected, and a
repeated accepted action retained its consumed receipt after the worker exited.
The worker test executable SHA-256 is
`702881137e9ba372ff35c9ec51744326a4fcd23e76915849541b602f05b5d4dd`;
private receipts are `recovery-worker-v3-native-receipt.json` and
`recovery-worker-v3-native.log` in the existing Windows qualification directory.
The full native recovery suite also passed (58 passing cases, five explicit
skips), retained as `recovery-worker-v3-full-native.log` and its receipt.
Unix recovery/terminal race suites and vet also passed after sharing the worker.

This verifies the worker primitive. It does not enable Windows local terminals
or prove native coding-conversation recovery through the UI. The durable
provider, shell integration and restart/crash/reboot qualification remain open
under #318; provider creation continues to fail explicitly until implemented.

### Worker RPC latency and cancellation

Post-merge main `88d8086` hit the socket fixture's five-second deadline in
Windows tooling CI run `43366112445` (job `131690795994`). The independent Go
race job and Packaging passed. The retained log does not establish whether
transport EOF, scheduling or durable I/O was delayed; 100 unchanged native
repetitions passed afterward. [#342](https://github.com/jordanhubbard/webmux/issues/342)
tracks this qualification gap. Socket tests now use the existing production
25-second RPC budget, exercise six-second preparation, and retain worker-phase
diagnostics on failure. The production upper bound is unchanged.

An established socket now wakes when its caller cancels. Cancellation leaves
an unanswered approved request uncertain; the worker may still commit it, and
reconnect must see its consumed receipt rather than execute it again. The
native cancellation control failed with the prior client and passed 20 times
with the fix. The fixed client also passed 100 normal native round trips and
the full recovery suite (60 passing cases), including the slow preparation
control. Fixed test executable SHA-256:
`500d6514b672f04734bba3bf9b1da9fd4beab8bdc9d916e52881cc11f195f24e`.
Private evidence includes `socket-fix-native-receipt.json`, stage logs and the
preserved `main-88d8086-ci-failure.log`. These controls do not prove the cause of
the original hosted delay or complete Windows lifecycle acceptance.

A later hosted Windows ConPTY handoff failed after 20.37 seconds with an
uncertain, invalid control response ([#348](https://github.com/jordanhubbard/webmux/issues/348)).
Waiting sockets now read one bounded newline-terminated JSON value rather than
waiting for EOF. Existing writers already send this delimiter; clients retain
their half-close for older surviving workers. Stdio RPC still validates its
whole input. No request is retried, and missing replies remain uncertain.

On native Windows, both deliberate delayed-EOF controls failed on the prior
implementation. The fix passed 40 request/reply controls, ten real ConPTY
approval/cancellation repetitions (30 test cases), and the full recovery suite
(63 passing cases, five platform skips). Fixed executable SHA-256:
`1eda29a78e78ac0275d6e5981216cc75e1bbc1984b742ba0f3b64908680b2224`.
Private evidence is `worker-framing-receipts.json` and its four stage logs.
Local recovery race tests and vet also passed. These controls prove the EOF
dependency and compatible framing improvement; they do not establish what
caused the original hosted failure.

## Independent Windows ConPTY owner (2026-11-12)

The private `nativeprovider` primitive owns a real ConPTY/job in a detached
process, with a short-lived bootstrap between it and the controller. An
account/session-scoped protected Windows mutex authorizes creation independently
of the identity file. Missing state, an unreachable endpoint, a lost startup
reply and concurrent callers cannot authorize another job while its owner lives.
Authenticated framed sockets carry attach, input, resize and explicit stop.
Closing a viewer detaches it. Launch environment and keys stay in private pipes;
the account-owned record contains identity and a key digest. An immutable helper
image is cached separately from the controller executable.

Native Windows 11 AMD64 controls passed with no skips or forced fixture cleanup:
five concurrent creators and lost bootstrap replies produced one Node/ConPTY
job; viewer detach and controller/job termination preserved the original owner
and process root; the controller image became replaceable; missing/unreachable
records refused replacement; abrupt owner death reaped the process root before
one explicit replacement; and a restrictive outer job refused creation. Resize
reached the real child's console. A canceled probe wakes an established read,
while an attached stream survives the end of its handshake context.

The expanded run passed seven cases in 4.969 seconds. Native test executable
SHA-256: `d0f8ce39d60b9c59bbce7a29cfec825a5e4c997ddb5fd1192412f8477ce8b89a`.
Private evidence is `provider-v3-native.log` and `provider-v3-native-receipt.json`
in the existing Windows qualification directory; lifecycle rows retain the
tested owner/process transitions. Earlier native runs and source backup are
also retained. Local affected race suites and Windows vet passed.

The retained history copy now filters terminal requests before buffering them;
live output is unchanged. String controls (including browser/recovery metadata
and clipboard requests), terminal queries and window operations are omitted
from replay, while display editing, rendition and screen-selection sequences
are retained. Portable race-tested controls exercise every read boundary, C1
forms and unbounded unterminated strings. Twenty native Windows history controls
passed (ten repetitions each of bounded ordering and request filtering with
unchanged live bytes), using executable SHA-256
`e950fce0d599929df9ab4f0d352600cb42ad2bb9f11742ec9991b7aca0444aee`.
This addresses repeated request side effects, not complete screen restoration.

This is a provider primitive, not enabled Windows local-terminal recovery.
`recovery.EnsureProvider` still fails explicitly. Provider/shell integration,
replay safety, full-screen restoration and UI/native coding-session qualification
across restart/update/crash/reboot remain open under #318. Replacing a fixture
controller image does not qualify an actual application update.

### Screen mirror qualification (2026-11-13)

Attachments now start from a bounded screen mirror rather than the filtered
one-MiB output tail. The owner captures the screen and registers the live queue
at the same output boundary, then sends the snapshot before subsequent output.
Snapshot encoding runs outside the owner lock. The snapshot has a two-MiB
encoded limit, history is bounded by viewport width, and incomplete UTF-8,
controls or synchronized updates refuse attachment without replacing the job.
The existing viewer count, queue and socket write limits still apply. A private
`screen-v1` capability prevents a new client from silently accepting an older
owner's tail-only replay. Mirror-generated terminal responses are discarded.

The mirror uses pinned MIT-licensed `tuios.dev/vt v0.3.2`, with its default
pure-Go backend. The initial dependency encoder omitted saved DECSC cursor
state, left/right margins, protected cells and REP state. The local encoder
and browser profile changes below address the demonstrated saved-cursor and
protection failures. REP and filtered OSC display features remain qualification
work under #355; this primitive is still disabled for normal Windows terminals.

Portable race controls retain a header drawn once after more than a MiB of
subsequent output, exercise partial/private controls, preserve immutable
captures and refuse oversized snapshots. Native Windows AMD64 passed nine
provider cases with zero skips or forced cleanup in 6.234 seconds, including
real ConPTY screen reattachment and continued input in one surviving process.
Executable SHA-256:
`bac213462d9434a6cf21a68165d8c08579ae020addbce31770eda708c2cca70a`.
Windows ARM64 cross-compilation passed; this is not an ARM64 runtime result.

The captured native output and snapshot were independently rendered in real
Chrome with the frontend's xterm library. Visible cells, widths, colors,
attributes, cursor, active buffer and input modes matched before and after
continued output, and after returning to the underlying normal screen. The
comparison treats an unoccupied width-one cell and a literal space as the same
visible blank, while retaining its style. Private evidence includes
`provider-screen-v2-native.log`, `provider-screen-v2-native-receipt.json`,
`provider-screen-v2-capture.json` and `provider-screen-v2-xterm-result.json`.
This is component evidence; authenticated coding-session recovery and actual
application restart/update/crash/reboot acceptance remain open.

### Continuation state and xterm profile (2026-11-13)

The local ANSI encoder now restores saved cursor position, pen and character
sets, protected cells and pen, pending wraps including wide characters, and
underlying main-screen margins/wrap flags. It is adapted from the pinned
module's encoder with its MIT notice retained in the source. Native archives
also carry `THIRD_PARTY_NOTICES.md`; this adds the screen component's notice,
while the broader dependency inventory remains under #91.

The mirror follows the frontend xterm profile for DEC private mode 69: xterm
ignores it, so a following CSI s saves the cursor instead of setting horizontal
margins. The retained mirror strips only that mode from a batch and preserves
supported modes; live output remains unchanged. Treating mode 69 as supported
made the mirror disagree with the actual browser even when its own replay was
internally consistent.

The prior code failed seven initial continuation controls. Expanded portable
race controls cover saved pen/character sets, active and saved wide pending
wraps, protected wide/blank cells and the underlying shell's state after leaving
an alternate screen. A separate explicit xterm-profile control verifies cursor
save and restoration after ignored/batched mode 69.

The final native Windows AMD64 run passed fourteen cases in 9.578 seconds,
with zero skips and no forced fixture cleanup. Test executable SHA-256:
`ec0ea202334b64aab34c64e80e0a1732af32b2398380d5816d97b2a353094fce`.
Four real ConPTY jobs compared a continuously attached reference with a snapshot
viewer after subsequent output: saved cursor, underlying main-screen pen,
mode-69 handling and protected selective erase. Their native captures also
matched in independent real Chrome/xterm comparisons, including a subsequent
1049 reset. Private receipts and renderer results use the
`provider-continuation-v3-*` prefix. Full local Go race tests and vet passed;
Windows AMD64/ARM64 test compilation passed.

These cases address the confirmed native failures, not every state in either
emulator. REP, OSC palette/hyperlink display and complete xterm profile parity
remain open under #355. Normal Windows recovery, authenticated coding-session
recovery and actual application lifecycle acceptance remain open under #318.

### REP boundaries and repeatable browser regression (2026-11-13)

The mirror now follows xterm's REP lifetime across arbitrary reads: complete
controls clear the preceding-print state even when those controls are excluded
from retained display output. A valid repeat immediately after a printed cluster
is retained. Snapshots that need to preserve it reprint the final cluster only
after all mode/pen/cursor setup, so those setup controls cannot clear it again.
Insert mode removes that cell before re-inserting it to avoid shifting the row
a second time. Unicode, combining clusters and wide pending wraps are covered.
Live provider bytes are unchanged and mirror replies remain discarded.

C0 controls and DEL inside an ESC/CSI sequence no longer prematurely finish the
retained parser boundary. Executable C0 controls retain their display effect;
DEL is ignored. Attachment still refuses the unfinished sequence until its
final byte arrives. Controls also clear REP as the frontend parser requires.

Sixteen independent real Chrome/xterm regressions generate actual Go snapshots,
compare initial cells/styles/wraps/cursor/modes, continue output, then compare a
second attachment after more output. They also assert that snapshots emit no
query replies. All sixteen failed against the prior `8f5720f` implementation
in the matching parent-overlay browser control and pass with these changes.
The reproducible suite is `screen-replay.spec.ts`; it runs in normal hosted
browser testing. Strict E2E TypeScript, full local Go race tests and vet passed.
The fixture serves scripts and documents with explicit UTF-8 and compares
attribute flags as booleans plus extended underline style/color values. The
earlier private character-set mismatch disappeared with corrected fixture
encoding; it was a harness artifact. The saved-origin/pending-wrap and extended
underline mismatches persist in the corrected retained controls.

With autowrap disabled at the final column, the current emulator cannot
represent xterm's distinction between a cursor in that cell and one advanced
past it. Such snapshots explicitly refuse attachment while retaining the job;
this remains an open profile limit. The Windows wire-level refusal control
verifies no terminal close or retained viewer, followed by a successful later
safe attachment to the same owner. It uses a test terminal, not another native
coding CLI.

The final native Windows AMD64 provider suite passed fifteen cases with zero
skips or forced fixture cleanup in 9.750 seconds, including existing real
ConPTY lifecycle controls and the new refusal control. Executable SHA-256:
`67cd581694496bdc1c4cc11ba04b0b768d744fe2600472efdd1a3ac5f3f1e9fc`.
The native Windows fixture generator emitted sixteen fixtures (26,174 bytes),
using SHA-256
`8f5324dbf304cad9e3df1a5a7e817ea9d74f3666417f65b565ea81c4c7cd7f53`.
The Windows fixtures were byte-identical to the sixteen locally generated
fixtures that passed the Chrome suite. Windows ARM64 test compilation passed;
no ARM64 hardware run is claimed. Private evidence uses `provider-repeat-v4-*`, `screen-repeat-v5-*`,
`repeat-parent-v5-*` and `test-results/screen-repeat-355-utf8-final`.

Saved origin/pending-wrap behavior, extended underline details, the no-wrap
edge and OSC display features remain under #355. These changes preserve the
existing boundary: normal Windows recovery stays disabled, and application
lifecycle/native-session acceptance remains open under #318.

### Saved cursor and alternate-screen wraps (2026-11-13)

Cursor restoration now follows the frontend xterm profile: it preserves the
current origin mode, clears pending wrap, and clamps the restored position to
the current viewport or origin-mode margins. Clamping leaves the saved
coordinates intact for a later restore after widening the margins. Mode
callbacks correct each individual 1048/1049 operation in order, including
batched mode changes and the return to the main buffer. RIS and DECSTR reset
the origin tracker. The profile uses state APIs without recursively parsing
input, and cursor restoration does not finish a synchronized update.
Alternate-screen painting now flows through rows so replay retains soft-wrap
links, including wrapped blank rows.

The independent real Chrome/xterm suite now has 31 cases. Eleven of the thirteen
new cursor controls failed before the profile correction. The complete suite
against parent `8be1176` failed thirteen cases, including two alternate-screen
wrap controls; all 31 pass with this change. Comparisons cover the initial
attachment, continued output and a second attachment, with semantic attributes,
extended underline details, wraps, cursor and modes. Full local Go race tests,
vet, Windows cross-vet and strict E2E TypeScript checks passed.

The final native Windows AMD64 provider suite passed 21 cases in 14.235 seconds,
with zero skips and no forced fixture cleanup. Executable SHA-256:
`7e0027c9f50d1506026dac1fba9dee80d0470a99a2dba01c8fb0520d53d79c20`.
Five real ConPTY jobs cover origin restoration, clamping, batched modes and
pending wrap on both buffers. Each compares a continuously attached viewer
with a snapshot viewer before further display output, then again after output
and another attachment. All ten independently rendered Chrome comparisons
passed; the collector also verifies one job per case and rejects replayed
private synchronization markers. These are provider component controls.

The native Windows fixture generator emitted 31 fixtures (53,550 bytes),
byte-identical to the locally generated fixtures that passed Chrome. Its
executable SHA-256 is
`caaf0dd70c7821801636aa3dbed5d1b44d38e1a939c177f087c18eca27b38acf`.
Windows AMD64 and ARM64 test compilation passed; ARM64 hardware execution is
not claimed. Private evidence uses `provider-cursor-v2-*`,
`cursor-native-v2-*`, `screen-cursor-*` and
`test-results/saved-cursor-355-v2`.

Extended saved underline state, the refused no-wrap edge and OSC display
features remain open under #355. Normal Windows recovery remains disabled;
provider/shell/UI integration and application lifecycle/native-session
acceptance remain open under #318.

### Saved underline restoration (2026-11-16)

The screen mirror now follows the frontend's split saved-attribute behavior:
cursor restore reinstates basic attributes while keeping the live extended
underline style and color. ESC 8, CSI u and DEC 1048/1049, including mode
batches, share the correction. The mirror also follows the pinned xterm
renderer’s SGR 59 color-reset behavior; numeric RGB/indexed color payloads are
not mistaken for reset commands. Generic retained-history filtering is unchanged.

Some xterm states cannot be represented by the dependency's single underline
field: a restored basic underline flag can contradict the live extended style,
or hide an extended object that later output can expose again. Those states
now refuse new snapshot attachments explicitly instead of silently changing
styles. Refusal preserves the owner/job and existing viewers. Movement, erase,
SGR reset, resize and DECSTR do not clear the refusal because they cannot repair
previously affected cells/hidden state. RIS clears both buffers and repairs the
mirror; previously captured images retain their original acceptance/refusal.

Four of five initial exploratory Chrome controls failed against the previous
implementation, all on second attachment after continued output. The expanded
portable suite has 40 initial/live/recaptured comparisons; all pass locally on
Linux ARM64. Eight portable refusal controls cover ESC/CSI/1048/1049, immutable
captures, partial input boundaries and reset behavior. Windows wire controls
cover refusal without owner/job replacement and successful attachment after
repair. Windows CI additionally collects seven actual ConPTY cases, requires
zero skipped cases and one job per case, and compares the two attachments and
continued output with the frontend's real Chrome/xterm renderer. Its retained
JSON streams and browser receipts establish native interoperability only when
that exact-head job passes. The first hosted attempt correctly failed because
GitHub's outer Windows process job skipped the independent-provider capture.
The collector now uses a temporary, deadline-bounded SYSTEM scheduled task on
the disposable runner to execute only the synthetic native fixture outside
that restrictive job, then removes its task registration. Chrome remains under
the runner account. No user sign-in state is used or copied; zero-skip and
one-job assertions remain mandatory. The renderer also records the focus
notifications xterm sends immediately when DECSET 1004 is restored, checking
them against the production owner-local input policy. They are not device,
status or color query replies; every such replay reply remains forbidden.
The seven actual Windows captures from source `7fa692e` also passed the
corrected renderer locally alongside all 40 portable cases (47 total).

Full local Go race tests passed, as did affected vet and Windows cross-vet,
and Windows AMD64/ARM64 provider-test compilation. Cross-compilation does not
establish native execution. Broader underline-state support, the refused
no-wrap edge and OSC display features remain under #355. Installed-service
native conversation acceptance and the other #318 platform/CLI requirements
remain separate; this change does not claim them.

### Guest palette and default colors (2026-11-16)

The mirror now retains OSC 4 palette overrides and OSC 10/11/12 default
foreground/background/cursor colors, including batches and the corresponding
104/110/111/112 resets. Values are normalized to the pinned frontend's RGB
rules and kept as bounded metadata outside the VT dependency. That separation
preserves palette indices: later palette changes recolor already-drawn cells,
instead of baking their old RGB value into the snapshot. Captures own their
color state, and RIS clears it. Snapshot encoding emits only fixed numeric RGB
setters, never color queries or clipboard/browser/recovery requests.

Streaming OSC storage is limited to 8192 bytes. Oversized or unsupported color
updates explicitly refuse a new attachment while retaining the job; wire
controls cover refusal and repair after RIS. Other string controls keep their
existing filtering behavior. This does not establish hyperlink restoration or
complete the other display-profile requirements in #355.

The frontend now preserves setters in OSC batches that also contain queries;
previously its parser swallowed the entire batch. Pure queries are still
consumed, and any generated OSC replies remain blocked from terminal input.
The independent renderer compares the actual palette/default colors as well
as cells, cursor, wraps and modes. All 11 new color cases fail against the
prior source; all 51 portable initial/live/second-attachment cases pass with
the correction. Cases include different hexadecimal/RGB precisions, mixed
queries/setters, indexed cells that recolor later, and color resets. Two new
ConPTY capture cases extend the native renderer gate to nine actual jobs.
Native acceptance for this change requires its own exact-head hosted result.

Local validation includes the full Go race suite, affected vet/Windows
cross-vet, Windows AMD64/ARM64 provider-test compilation, strict TypeScript,
352 frontend tests, lint and a production build. These do not qualify an
authenticated coding conversation or ARM64 hardware execution.

### Windows shell startup and native CLI aliases (2026-11-13)

The Windows browser shell now installs aliases for available native coding CLI
executables, using the same original-PATH resolver as native recovery. Aliases
share the immutable cached helper image where hard links are supported; other
filesystems receive copies. The cache identity includes the set of available
native aliases so later shells do not inherit an obsolete alias over a script
installation. Script-only `.cmd` installations keep their ordinary shell
behavior; they have no qualified direct-executable recovery contract.

When launched with recovery metadata, the shell emits its initial signed shell
event. Native aliases then capture the CLI's version, original arguments,
configuration and explicit conversation selector through the existing adapter.
A launch selector remains manual-choice evidence on Windows; it does not prove
which conversation is selected after an interactive switch.

A recovery-wait launch runs the existing worker on the console before starting
`cmd.exe`, removes the one-shot wait flag from descendants and starts the shell
only after a successful choice. A failed worker, including a replay-style exit
status, returns an error instead of interpreting it as Windows shell input.
Ordinary command capture and arbitrary Windows command replay remain unsupported.

Native Windows AMD64 passed all five browser-open package cases in 3.063 seconds,
with zero skips. Three controls use actual ConPTY and `cmd.exe` to verify native
alias argument preservation and durable launch evidence, `.cmd` pass-through,
queued-input disposal before the shell choice, and refusal after worker failure.
The CLI fixture is synthetic; this is shell/worker integration evidence, not a
new authenticated conversation recovery claim. Test executable SHA-256:
`2c9a1a330f81da2dd1ed22e9d220b7fdc614c9d621b6df605cdb96b922d65d9f`.
Private receipts use `browser-shell-v4-*`. Local recovery/browser-open race tests
and vet passed, as did Windows cross-vet and AMD64/ARM64 compilation. ARM64
hardware execution is not claimed.

Normal Windows local-terminal recovery remains disabled: durable provider
creation/attachment, launcher integration and actual application lifecycle
qualification remain open under #318. This startup path prepares that integration
without changing the tmux requirement in the current local launcher.

### Windows local-provider integration (2026-11-13)

Windows local terminals now create or reattach the independent native provider
directly, without tmux or a second ConPTY layer. A viewer owns its authenticated
stream connection; controller close detaches it while retaining the owner and
job. The launcher initializes durable host evidence and emits a fresh signed
provider event to start authenticated state polling. It does not replay cached
shell/CLI observations as live events: the snapshot reconciler uses the current
control state to determine readiness. A lost provider starts a waiting worker
when prior activity exists. Failed or unsupported snapshots retain the job and
return an attachment error rather than creating a replacement.

The local connection button is labeled Localhost across platforms. Windows
session titles no longer claim tmux. The legacy remote ensure/attach route still
refuses Windows before allocating an unattachable provider; remote native
attachment is not enabled by this local path.

Native ConPTY integration controls exercise actual launcher processes. Abrupt
controller loss preserves the owner instance, owner/root PIDs and one synthetic
coding job; the replacement can read, send input, resize and detach without
stopping that job. Explicit provider loss starts a new waiting worker with the
recorded selector intact and no duplicate CLI. It rejects arbitrary Windows
command replay before durable consumption, accepts a deliberate shell fallback,
and recognizes a repeated recovery request as already consumed. CLI-only
evidence retains its own platform and shell instance, so the fallback completes
the correct prior activity even without a preceding command hook.

The final Windows AMD64 run passed six targeted cases in 4.562 seconds, with zero
skips. Controls include remote-path refusal, initial-reset handling and a real
socket peer verifying that a rejected snapshot closes its unread stream rather
than leaving Wait blocked. Test executable SHA-256:
`ee79e569729edf44a3b25243a8ae42346cd0891fafc1d517ad08ac00076de415`.
Private fixture receipts use `local-provider-v10-*`.

A private production application used local account authentication, the real
browser connection dialog and terminal, and authenticated Codex 0.153.0 with
`gpt-6-astra`. Abrupt application termination/restart preserved the measured
owner, root and actual Codex PIDs, with one coding CLI. Replacing the application
executable in place with a different compiled image also preserved that owner
and CLI. Fresh questions through the restored browser returned the remembered
marker without including its value; answers were verified in the exact selected
native conversation file. The original project and explicit selector were
retained, and all three earlier transcript files remained nonempty and contained
the marker. The initial and replacement application SHA-256 values were
`ee727fb939ecfaae1d1b4ce429fb6a6b24e95cf540403a46b5473a458b63d5ee` and
`219b9bdb6dc3748feb340672b0f409fb6f0fac95c74cf2678106fb0ccc093e28`.

The application run also exposed a history/viewport ordering defect on provider
loss. The waiting provider now establishes pending recovery before its first
image, including after an earlier consumed action. The viewer reset precedes
plain history, LF lines become CRLF, and history moves above the native
viewport before the image and live output arrive. The application bridge removes
only the provider image's leading reset because the browser already resets on
connected/viewer status; later program resets remain untouched. Independent
Chrome comparisons prove matching viewport cells, cursor, wraps and modes with
old history retained above it. The broker regression fails against the prior
implementation and runs in the maintained browser suite.

With these fixes, a production image verified a clean waiting viewport, the
manual-only configuration explanation, a deliberate Start a shell action,
working input and duplicate-request receipt lookup. The completed CLI activity
was correctly marked stopped. Manually resuming the exact native ID with its
recorded project and restrictions restored the conversation; another application
crash/restart preserved that new CLI and produced a fresh remembered-marker
answer. This application image's SHA-256 is
`ce6ce892ba53275db508050dc487b282145c651c2fe5e018ed3d9bd7a2829218`.
Private application evidence uses `app-local-v1-*`, `app-local-v2-*`,
`app-local-v5-*` and `app-local-v1-browser/`.

The invocation's configuration overrides remain manual-only, as the preview
reports. The structured native-resume action for those overrides, automatic
active-thread observation, actual Windows host reboot, additional CLI/policy
coverage and ARM64 hardware execution remain unqualified. #318 remains open;
screen-profile limits remain under #355.

Full local Go race tests, affected final race suites, vet/Windows cross-vet,
strict TypeScript, 350 frontend tests, production frontend build, fourteen
Chrome workflow checks and the additional native-history browser regression
passed. Windows AMD64/ARM64 test compilation passed. A local browser attempt
could not launch a missing bundled Chromium; completed runs used installed
Chrome. Synthetic CLI fixture controls remain separate from the authenticated
application evidence above.

### Windows sandbox override preflight (2026-11-13)

Native Codex recovery now preserves a single supported configuration setting:
`windows.sandbox='unelevated'` (also accepted with double quotes), supplied with
`--config` or `-c`. The adapter retains the literal assignment and the original
sandbox, approval, model and other supported restrictions. It rejects other
configuration assignments, additional TOML content and unsupported project
overrides. A recorded launch selector still requires a deliberate conversation
choice; this support does not add active-thread observation.

The production Windows AMD64 executable passed twenty native preflight checks
against Codex 0.153.0 and the exact previously qualified conversation in its
original project. Each flag/quote combination restored the expected argv;
changing the project, adding another policy assignment, supplying `--cd`, or
appending a second TOML assignment was rejected. The executable SHA-256 was
`0208a51e680fc8527d4e8c0ed7c98c9f7686ed8d5a7c8e4a0ee10da4cc729415`.
Private evidence is `sandbox-resume-preflight-result.json`.

This preflight submitted no model turn and performed no provider-loss recovery.
The earlier application invocation also included `--cd`, so that recorded
invocation still requires manual restoration. The subsequent application run
below qualifies the native recovery action using only supported settings.

### Windows structured native resume (2026-11-13)

A standalone application built from clean commit
`b46485c06284f9a8283dc80c1540e25aea0c0e65` qualified the browser's native Resume
action with authenticated Codex 0.153.0 on Windows AMD64. Its SHA-256 was
`e35eea77d14923e0c87e60f5af4680305da05a2341b8c38d0f50eee481b932a6`.
The run used a private application home/cache and the existing native
conversation in its original project. The invocation preserved
`--model gpt-6-astra --config windows.sandbox='unelevated' --sandbox read-only
--ask-for-approval never`; the shell entered the project before launch, without
an additional `--cd` override.

Codex first acknowledged a fresh marker. An authenticated provider Stop then
terminated only the fixture's owner and ConPTY job. The application controller
was forcibly terminated and replaced. Reconnection offered the recorded native
conversation with retained history and no command replay. Clicking **Resume
codex conversation** returned `consumed`, cleared waiting, and launched the
exact recorded native ID with the original restrictions and no initial prompt.
A new question that omitted the marker received the exact remembered marker in
a fresh assistant message in that same native conversation file.

Repeating the same recovery request returned the existing `consumed` receipt;
the owner/root identity and single actual Codex process remained unchanged.
Another forced controller termination and replacement preserved those same
identities. A second fresh remembered-marker response verified input and native
conversation continuity through the replacement controller. The native turn
records for all three turns confirmed the original project, model, `read-only`
sandbox and `never` approval policy; no tool calls occurred. Typed follow-up
questions required a separate later Enter to submit the CLI's retained draft.

Cleanup verified that the owned controllers, providers, roots and coding
processes exited, and the SSH tunnel stopped. Five nonempty application logs
were retained: four contain the marker, and one contains only the waiting
screen and its reconnect boundary. Private evidence uses `app-policy-v1-*` and
`app-policy-v1-browser/`; the native audit, duplicate-action receipt, process
identity comparisons and log hashes are retained there.

This qualifies deliberate exact-ID application recovery for these supported
settings after controlled provider loss, followed by controller crash survival.
Launch-selector evidence still requires the user's explicit conversation
choice. Actual Windows host reboot, installed-service recovery, active-thread
observation, additional CLI/policy/profile coverage and ARM64 hardware execution
remain open under #318. The screen-profile limits remain under #355.

### Windows profile-root recovery (2026-11-13)

New native configuration snapshots use version 1 and record `USERPROFILE`,
including its absence, alongside the existing CLI-specific roots. Both the
preflight subprocess and execution helper restore that snapshot. Windows
preflight filtering treats environment names without regard to case; Unix
names retain their case-sensitive behavior. Unknown snapshot versions are
rejected before execution. Unversioned snapshots retain their prior behavior:
their missing `USERPROFILE` was never recorded, so it does not clear an
inherited profile or invent an original value. JSON/YAML persistence and
snapshot cloning retain the version.

The profile-capture regression fails against the prior implementation. Four
maintained tests passed on native Windows AMD64 with zero skips, including
legacy compatibility, an explicitly unset profile, platform case rules and
both actual helper process boundaries. Their native CLI is a synthetic root
fixture, kept separate from the authenticated application evidence below.
The test executable SHA-256 was
`6df2a5bd55e786dd93e10b275d8a7eca4547d964fd5831015c1187134b8adb58`.
Affected recovery/session/terminal race suites, recovery vet, Windows cross-vet
and strict TypeScript checks also passed.

A standalone application from clean source
`3bc3ea257002ad04954c2accc039f71a995a867c` then qualified authenticated Codex
0.153.0 recovery with an altered replacement-controller profile. Its SHA-256
was `7ef4387aad35ccc7eab39e63d644d3f4c07dde6ffa4c9ae8c704675dd30c536d`.
The original invocation recorded its real `USERPROFILE` in a version-1 snapshot.
After controlled provider loss, the replacement controller was launched with
`USERPROFILE` pointing at a different empty directory inside the private fixture.
The browser preview displayed the original profile. Clicking native Resume
restored it in the execution helper: the resumed CLI recorded the original
profile and exact native ID, then answered a fresh remembered-marker question
in the original conversation. No authentication files were copied.

Repeating the recovery request returned the existing `consumed` receipt without
another CLI. A further controller crash/replacement, still using the altered
profile, retained the same owner/root/CLI identities and produced another fresh
marker answer. All three native turn records confirmed the original project,
model, read-only sandbox and never approval policy, with zero tool calls.
Cleanup verified that all owned processes and the tunnel stopped; five nonempty
application logs remained, including the waiting-only reconnect log. Private
evidence uses `roots-native-*`, `app-roots-v1-*` and `app-roots-v1-browser/`.

This adds original-profile restoration for new snapshots; it does not recover
unknown profile information from older records. The subsequent standalone
host-reboot qualification is recorded below. Authenticated installed-service
recovery, active-thread observation and other CLI/platform qualification
boundaries remain open under #318.

### Windows native conversation after host reboot (2026-11-13)

An explicitly approved Windows AMD64 host reboot passed authenticated Codex
0.153.0 continuation through the production browser recovery action. The test
used the standalone executable from clean source
`3bc3ea257002ad04954c2accc039f71a995a867c`, SHA-256
`7ef4387aad35ccc7eab39e63d644d3f4c07dde6ffa4c9ae8c704675dd30c536d`.
Its Go/frontend source is identical to merged main
`90cca32a269633a6541307aca386cc4d97da7683`; the intervening differences are
documentation. No installed service or startup registration was changed.

Before reboot, the private application had one actual Codex process and a fresh
native marker acknowledgement. The original execution project, exact native
conversation ID, version-1 configuration, provider identity and transcript were
retained. One approved `shutdown.exe /r /t 0` command was issued without `/f`.
SSH disconnected, then returned with a changed
`Win32_OperatingSystem.LastBootUpTime`. The old authenticated provider probe
failed. Codex's existing ChatGPT sign-in remained valid; no authentication files
were copied and no new sign-in was needed.

The standalone application was restarted through SSH under the same account
and private home/cache. Reconnection offered retained history and native Resume
for the original conversation, with command replay unavailable. The deliberate
browser action returned `consumed`, created one new post-boot owner/job and
resumed the exact conversation with its original project, model, Windows sandbox
setting, read-only sandbox and never approval policy. A new question omitting
the marker received the exact pre-reboot marker in a fresh native assistant
message. This establishes native conversation continuity after the actual OS
reboot, beyond reopening a window or launching a fresh CLI.

Repeating the action returned the existing `consumed` receipt and preserved the
single native CLI. A subsequent forced controller termination/replacement
retained the same post-boot owner/root/CLI identities. Repeating the original
request against that reconstructed controller again returned `consumed`;
another fresh remembered-marker response verified continued input and native
state. All three native turn records confirmed the original project/model and
read-only/never policy, with zero tool calls. Launch-selector evidence still
requires the user's explicit conversation choice.

The original 33,614 transcript bytes and 152,049 native-conversation bytes
remained byte-identical prefixes after reboot and subsequent continuation,
verified against pre-reboot SHA-256 digests. Five nonempty application logs
were retained, including one waiting-only reconnect log. Cleanup verified all
current-boot owned processes exited and the tunnel stopped. Pre-boot PIDs were
not treated as current process identities or targeted for cleanup. Private
evidence uses `app-reboot-v1-*` and `app-reboot-v1-browser/`, including the one-shot
approval/command receipt, changed boot identity, native audit, prefix digests,
duplicate receipts, process comparisons and cleanup audit.

This qualifies deliberate native continuation for the tested standalone Windows
AMD64/Codex invocation after a normal host reboot, followed by controller-crash
survival. It does not qualify installed-service startup/account behavior, power
loss, automatic active-thread observation, other CLI/policy/profile cases or
ARM64 hardware execution. Those boundaries remain under #318; the independent
screen-profile limits remain under #355.

## Sources

- [Official Codex command reference](https://learn.chatgpt.com/docs/developer-commands#codex-exec)
- [Claude Code command reference](https://code.claude.com/docs/en/commands)
- [Claude Code permissions and tool-name deny globs](https://code.claude.com/docs/en/permissions#tool-name-wildcards)
- [Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference)
- [OpenCode CLI](https://opencode.ai/docs/cli/), checked against installed CLI help
- [Cursor CLI sessions](https://cursor.com/docs/cli/overview#sessions)
- [Mosh screen-state protocol](https://mosh.org/mosh-paper-draft.pdf)
- [Windows console modes](https://learn.microsoft.com/en-us/windows/console/setconsolemode)
- [Windows console input-buffer discard](https://learn.microsoft.com/en-us/windows/console/flushconsoleinputbuffer)
- [Windows process creation and breakaway flags](https://learn.microsoft.com/en-us/windows/win32/procthread/process-creation-flags)
- [Windows job ownership and kill-on-close](https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects)



### Windows installed-service security block (2026-11-16)

The Windows 11 Pro AMD64 worker on the ubumeh KubeVirt host ran the official
ZIP/WinSW installation as LocalSystem. Health checks and an authenticated browser
login passed. The first local terminal never became shell-ready; no coding CLI
was launched through that terminal and installed-service recovery remains
**unqualified**. A separate headless Codex 0.153.0 seed succeeded using existing
target-local authentication in place; that does not establish service recovery.

The candidate came from PR #380, source
`0d34ffabdf0f433eea4f9e53049831f2eea73e67`. Its installed executable SHA-256,
verified before execution, was
`7c10f7c246bd1ffbdf0050e0e67f3b0df0989478d83af994e844ebc108ab23ef`.
A later read of that image returned Windows' virus/PUA error. Defender associated
its path and running controller PID with `Program:Win32/Contebrew.A!ml`, threat
ID 251873, signature version 1.463.330.0 and product version 4.18.26100.4.
The earlier unconfirmed-provider timeout does not prove where the block first
occurred. Artifact provenance and the classification require investigation in
[#384](https://github.com/jordanhubbard/webmux/issues/384), alongside signing
[#63](https://github.com/jordanhubbard/webmux/issues/63).

The owned service was stopped and its temporary inbound firewall rule removed.
Antivirus and real-time protection remained enabled; no exclusions, quarantine
restores or native authentication copies were used. The private qualification
state and diagnostic receipts were retained.

Provider startup now retains recognized Windows security-block diagnostics from
image pinning and both helper launch hops. It still checks the published owner
until the observation deadline, so a failed helper cannot authorize a duplicate
job. Only recognized OS codes become child diagnostics; arbitrary child error
text is discarded. Native tests on the worker passed blocked/unrecognized reply
controls, credential-text suppression, survivor precedence and the existing
concurrent-creation/lost-reply/uncertain-cache controls. These are synthetic
process controls, not acceptance of the blocked product image.

### Re-enabling wrapping at an ambiguous edge (2026-11-17)

Issue #412 reproduces an accepted-but-inaccurate snapshot after disabling
wrapping, printing in the final column and re-enabling wrapping. On an 80-column
screen the continuously attached xterm retains column 80, while the mirror has
clamped it to 79. The next character wraps in the reference but overwrites the
last cell in both the restored viewer and a second mirror capture. A real Chrome
comparison reproduces all three differences through a read-only Go overlay.
This is portable renderer evidence, not a ConPTY reproduction of this sequence.

The xterm profile now refuses this transition when it cannot distinguish an
addressed final-column cursor from one advanced past it. A captured refusal remains immutable. The continuing mirror refuses new
attachments until a full terminal reset; later output or a soft reset cannot
repair cells that may already have diverged. The owner,
terminal and existing viewers remain alive. A retained pending wrap remains
representable, as does an explicit movement away from the edge before wrapping
is enabled. This keeps the existing refusal boundary honest rather than
implementing full no-wrap restoration.

Eight single/split-feed refusal controls fail against the previous profile and
pass with the guard. Go race tests and vet pass. The real Chrome suite passes 63
portable initial/continued/second-attachment comparisons and its additional
hyperlink lifecycle control, including two positive wrap-toggle controls.
The Windows owner-wire test adds refusal/reset coverage with a test terminal;
its native execution and the ordinary ConPTY renderer suite remain hosted gates.
Broader no-wrap, underline and application/native-session acceptance remain open
under #355 and #318.


The first #412 Windows browser gate failed separately in the saved-profile
qualification's final temporary-worker navigation: the title stayed
`about:blank` instead of the synthetic `empty-profile` page. Earlier persistence,
lease and worker-replacement checks passed. The retained failure does not
establish a cause. That fixture now attaches a bounded phase/action/frame and
loopback-document timeline under #282, omitting tokens, internal profile keys,
images, clipboard and file bodies. Browser behavior, actions and deadlines are
unchanged; a later pass cannot by itself establish that this historical failure
was fixed.


### Windows ARM64 native component qualification candidate (2026-11-17)

[#456](https://github.com/jordanhubbard/webmux/issues/456) adds an independent
Windows 11 ARM64 server/UV/VT and real ConPTY renderer gate, with exact source,
tool/capture PE architecture and raw result receipts. Existing race gates remain
unchanged. The renderer browser's architecture is recorded separately to avoid
calling emulation native browser execution. The [candidate scope](validation/windows-arm64-native-2026-11-17/README.md)
has portable admission controls and strict types passing; native execution is
pending. This does not establish authenticated ARM64 conversation or
installed-service recovery, and does not close #318 or the earlier #450 panic.

### Windows installed-service conversation recovery (2026-11-17)

The CI-built main artifact `8f5d3225fac65804554a65bc08381a03a70654fe` passed
authenticated ZIP/WinSW LocalSystem recovery with Codex 0.153.0 on Windows 11
AMD64. An actual controller crash preserved the owner/root/CLI identities and a
fresh native conversation answer. An actual guest reboot preserved native-file
and transcript prefixes, automatically started the service, and offered explicit
native recovery without starting a coding process. The browser's Resume action
continued the original conversation/project/policy; fresh answers and duplicate
requests were verified through another ordinary service restart.

See [source bindings, controls and limits](validation/windows-installed-recovery-2026-11-17/README.md).
This newer artifact does not resolve the earlier image's Defender classification
or qualify other service accounts, every CLI/profile, different-executable
updates or Windows ARM64 hardware. Broader #318 remains open.


## Native Codex project trust and original creation retry (2026-11-18)



The browser retains the submitted values, shows a safely quoted native review
command for the original folder, and requires confirmation before retry. On the
computer running WebMux, the native owner can use the displayed qualified CLI:

```sh
codex --no-daemon --sandbox workspace-write --ask-for-approval on-request -C '/path/to/project'
```

Confirm the exact folder's “Trust and continue” prompt, wait for the main native
screen, then exit without starting a task. Those flags apply to the temporary
review CLI. WebMux re-resolves the intended project policy after that CLI exits.
The application itself never executes the review command or grants trust.



Actual Go/Chrome/native qualification executes the displayed command for a
folder containing an apostrophe and a space, confirms native trust without a
model turn, and preserves the intended read-only configuration byte for byte.
The test discards an actual public HTTP 202 response after approved creation.
The UI preserves uncertainty and the original selection; another ordinary
request posts nothing and starts no observer. Deliberate continuation reaches
the existing original-operation inspection flow. All member, topology and
recovery POSTs retain their respective original UUIDs/bodies.

The same run passes read-only/on-request coding, survivor reattachment after
restart, owned CLI loss plus explicit idle-seat Stop, controller SIGKILL during
original recovery, exact-conversation no-tool recall, fresh owner environment
and denied-write/network probes, native/terminal log prefixes, duplicates,
sibling/viewer retention and private cleanup. Review/merge remains required.
Loss of the initial public creation response before a trust selection is known
now has separate [#530 native qualification](validation/codex-initial-response-loss-2026-11-18/README.md). Broader
#438/#318 startup/profile/platform, service/reboot and release acceptance
remains open.


## Lost initial native creation response (#530)



Before topology allocation, the controller durably binds that UUID in the
current owner's private namespace to the submitted project, pod, member, host,
folder, runtime and grid position. A changed selection or a legacy/adopted member
refuses before a member launch. Both first dispatch and continuation require the
native path; the public UUID never replaces a native operation UUID.

Transport loss, response JSON failure, an incomplete success response, or an
unclassified server error retains the submitted selection. The dialog offers
an explicit continuation using the same UUID and values. If the request never
arrived, this can perform its first native execution. If native dispatch was
already consumed, the existing journal returns uncertainty without another
POST; a returned native operation then uses the existing explicit inspection
flow. There is no automatic retry or fallback to a legacy endpoint. A refusal
of a continuation does not prove that the first request had no effect.

Contract, runner-process, API and UI tests cover these boundaries, including
explicit grid placement and inventory refresh changing suggested names. The
separate [native qualification](validation/codex-initial-response-loss-2026-11-18/README.md)
passes 24 actual Go/Chrome/native controls on clean 1c58810 code. With project
trust already reviewed, the first browser request is not delivered; after a
controller restart, the same public UUID executes for the first time. The test
then discards the actual initial native/public creation responses and preserves
uncertainty. Ordinary duplicates and controller reconstruction send no creation
POST and start no account observer. Changed selections refuse before topology.
Explicit continuation and subsequent native inspection retain the original
request, node, provider and conversation.

The same run proves native coding, restart survivor reattachment, owned CLI loss
plus explicit idle-seat Stop, controller SIGKILL during original recovery,
no-tool recall, read-only/on-request restrictions, retained owner environment,
native/terminal log prefixes, duplicates, sibling/viewer retention and cleanup.
The live case uses normal initial viewer placement; explicit placement is covered
by contract tests. The earlier #529 receipt remains a separate trust-retry case.
[#530](https://github.com/jordanhubbard/webmux/issues/530) awaits review/merge;
broader #438/#318 and release acceptance remain open.


## Linux observer signal delivery follow-up (#533)

Bounded disposable-fixture diagnostics exposed a signal-thread panic and forced
cleanup even when the earlier policy assertions passed. The policy helper now
permits only addressless signal-pair send/receive forms with restricted flags;
endpoint creation, connections, addressed I/O, message/descriptor transfer and
process/exec/filter replacement remain denied. Strict qualification refuses
panics, forced cleanup, incomplete diagnostics and unexpected exits.

The [native receipt](validation/codex-observer-signal-2026-11-18/README.md) binds
646c4ce to actual AMD64/ARM64 kernel controls and twelve native startup cases.
All 24 subprocesses stop without panic or forced kill, and full/read/workspace
policy snapshots and late-integration denials remain unchanged. These are
disposable unauthenticated startup controls, with no model turn. Authenticated
Linux coding/conversation recovery under #523 and broad #438/#318 acceptance
remain open. The earlier stdout EOF lacked stderr; the recorded signal defect
is repaired, while that exact historical exit cause remains unproven.


## Windows native active-tool executable upgrade (2026-11-18)

The [native receipt](validation/windows-functional-upgrade-2026-11-18/README.md)
qualifies a private user-run Windows AMD64/Codex 0.153.0 case with explicit
cmd.exe tools and read-only/never policy. An actual active Python tool survives
replacement of main8f by clean 5fad: provider, native CLI and tool PIDs, creation
times and image hashes stay unchanged. The original native tool session exits
zero after release without Resume or duplicate launch. Fresh no-tool recall and
a new tool read follow through the replacement controller.

After owned provider loss, explicit Reconnect opens the wait screen; the public
Resume action targets the original conversation, project, model, policy and
profile roots without replaying the initial prompt. Fresh no-tool recall and
actual tool results verify the new nonce and both filesystem write denials.
Repeating the same recovery action across another controller crash remains
consumed, with the provider/native CLI, sibling environment and two persistent
browser pages retained. All 28 captured transcript/native-journal prefixes match.

This is scoped functional evidence, not complete Windows acceptance. The legacy
default PowerShell and loopback-denial failures in #538 remain open. On that
5fad candidate, public local session DELETE detached durable jobs while removing
saved entries. #541 subsequently adds the qualified Stop/hide workflow below. The first fixture cleanup
therefore found live owners; verified explicit private-owner termination was
required. Final checks find all 23 recorded processes gone and no holders for
ten fixture image/log files. Failed attempts and the initial partial cleanup are
retained alongside the passing results. Installed-service/MSI upgrades, other
accounts/policies, authenticated ARM64, additional reboot coverage and the full
#318 roadmap audit remain separate requirements.

The separate [native stop-confirmation check](validation/windows-stop-confirmation-2026-11-18/README.md)
repairs a prerequisite for #541: `nativeprovider.Stop` retains the original
Windows process handle and confirms owner exit after the authenticated stopping
acknowledgement. Cancellation/unobservable completion remains an error. Actual
ConPTY root/child teardown, ten repetitions of both new controls, a failing
acknowledgement-only negative control and the full native-provider package pass.
That component receipt does not expose the application workflow. The subsequent
implementation and native application qualification are described below.

### Explicit local Windows close and Stop (#541)



The broker banks a native session/key and execution-host/account scope before
launch, so a failed post-launch save retains recoverable access. A private owner
snapshot binds instance, endpoint, image digest, PID and creation time. The
browser receives only a selection fingerprint. Stop requires a deliberate
request with a UUID and matching selection; its original target and intent are
saved before authenticated dispatch. Pending/uncertain stops block automatic
restore, reconnect and terminal input. Ordinary duplicates only inspect the
original process; deliberate continuation addresses the same original target.
Lost replies or failed result saves retain the intent. A different host/account
or stale owner refuses rather than selecting a replacement. No browser-supplied
PID or executable is accepted.

Broker/API and browser-component tests cover ownership, pre/post-dispatch save
failures, reconstruction without a new launch, concurrent requests, original-only
continuation, stale selections, metadata redaction and lost replies. Native
application [qualification](validation/windows-local-stop-2026-11-18/README.md)
now passes Hide/restore, same-process authenticated Codex work across controller
loss, old-client DELETE refusal, lost Stop replies, durable uncertainty and
original-only inspection across another crash, unchanged siblings, two live
viewers and retained logs. The first viewer case exposed stale minimized layout;
the corrected workspace refresh passes its failing-before integration regression
and a fresh native two-viewer run. All four private fixture terminals stop via
the product protocol; final checks find all twenty recorded process objects gone
and zero file holders. Exact-source review/CI and integration remain required;
the earlier component receipt alone does not close #541.


### Windows Codex owned-journal observation (2026-11-20)

Windows AMD64 and ARM64 now have a Codex-specific process-file observer. The
wrapper pins the launched process before its waiter starts, then binds each
observation to that PID and its creation time. A disposable same-executable
helper verifies the account, process lifetime and current descendant-parent
relationships. It enumerates at most 32 processes and 2,048 handles per process.
Only disk-file names below the configured Codex sessions root are returned;
the existing journal reader still requires a valid native ID, matching physical
project directory and a unique conversation. No directory recency heuristic is
used. Cursor and the Unix observers retain their existing implementations.

Duplicated file handles receive at most `FILE_READ_ATTRIBUTES`, intersected with
the source handle's rights. They cannot read or write file data. Native handle
layout, process access, file-query and lifetime failures reject the observation;
partial results are not accepted. The parent kills only its metadata helper
at the two-second deadline and rejects oversized or malformed responses. The
native CLI remains attached directly to its original terminal. A failed scan
drops current-process confidence while retaining the last known conversation
for an explicit choice, as before.

The native process-handle interface is version dependent. Unsupported Windows
layouts or permissions leave observation unavailable; they do not trigger a
privilege increase or a fallback to the newest journal. Windows' documented
`GetFileType` distinction between a valid unknown device type and a failed call
is preserved, so crypto-device handles do not turn a complete scan into a
spurious failure.

Native fixture controls and the narrower live-process check are recorded in
[the acceptance report](validation/windows-codex-observation-2026-11-20/report.md).
They qualify conversation discovery only. Authenticated Windows coding and
recovery remain open: the first ARM64 Codex 0.169.0 tool attempt failed before
command dispatch with a sandbox runner `pipe-in` connection timeout.

## Isolated four-Codex continuity qualification (#710)

`scripts/qualify-four-codex-sessions.py` owns a private WebMux controller, private
`TMUX_TMPDIR`, four durable local providers, and one separately managed native
daemon selected from an independently hash-verified binary. It references only
the supplied account's `auth.json`; configuration, packages, updater settings,
projects and conversations are private. The installed controller, daemon and
user viewers are not targets. A preexisting receipt is refused.

The coordinator allows up to 120 seconds for the lifecycle start command because
the unoptimized producer fingerprints the entire executable before spawning. A
525 MB diagnostic artifact took about 50 seconds in that preparation stage; the
original producer is about 954 MB. This outer fixture allowance does not change
native readiness, management RPC or production source deadlines. Lifecycle
elapsed times and failures remain in the receipt.

Coding qualification also requires the producer's matching executable
`codex-code-mode-host` adjacent to the supplied CLI, with its independent hash.
Missing or mismatched runtime helpers are refused before fixture creation or
model dispatch; a CLI-only metadata qualifier does not establish coding ability.

Each actual TUI first loads a distinct synthetic saved conversation and must
publish its selected ID through the actual WebMux launcher. Every registered
management listener must belong to the expected native executable. The fixture
calls each thread's real authenticated `codex_tui/read_thread` before submitting
any model request. A broken baseline ends qualification before disruption.
Each completed baseline is journaled with thread/session IDs, viewer/provider
epochs, management listener port, and project/worktree-read digests before the
next viewer starts. Login-profile PATH changes cannot select another CLI: the
fixture uses an absolute private Go alias and an explicit private native lookup.

The fixture then submits one new coding request per thread, asking the model to
write a small Python program, check assertions, and run a bounded foreground loop.
Progress counts only when returned as command output by that same thread's
native management tool. Both plain `commandExecution` output and Code Mode
`exec`/`wait` delegated command-result JSON are supported. Code Mode summaries,
arbitrary console dictionaries and command arguments cannot contribute. Each
actual Python worker must also be found by the kernel in its unique project
with `proof.py` in its command, and its process epoch and program digest must
remain unchanged through controller phases and viewer migration. Prompt text, command source, file growth alone, another
turn and a completed turn cannot establish continuing work. The exact original
thread and turn IDs, native viewer, durable provider and execution-daemon epochs
must remain unchanged while all four work counters advance after orderly
controller restart, controller SIGKILL/restart, and explicit provider reconnect.
No coding request is replayed, and the native daemon is never restarted to pass.

For example, after the matching native handoff and selection builds pass:

```sh
python3 scripts/qualify-four-codex-sessions.py \
  --native /absolute/verified/codex --native-sha256 NATIVE_SHA256 \
  --webmux /absolute/verified/webmux --webmux-sha256 WEBMUX_SHA256 \
  --code-mode-host-sha256 MATCHING_HELPER_SHA256 \
  --node /absolute/node24 --auth-home /original/account/.codex \
  --model ACCOUNT_MODEL --output /new/private/receipt.json
```

To qualify a controller image transition, also supply `--initial-webmux` and
`--initial-webmux-sha256`. The baseline starts that independently verified old
controller; the orderly restart starts `--webmux`, and the crash restart uses
the replacement again. Identical old and replacement hashes are refused. Each
start rechecks the image hash and records the controller epoch and image digest.
`controller_image_cutover_qualified` requires the complete coding and cleanup
proof to pass. This tests the controller transition only: the viewer launcher
and SSH helpers use the replacement WebMux image throughout, and the native
daemon remains the supplied candidate. It does not qualify an old native client
or daemon upgrade.

Use `--embedded-assets` when the installed replacement will serve its embedded
assets. This omits `-root` for every controller start; otherwise the historical
checkout asset override remains. The receipt records the selected asset mode.
The API-driven fixture does not exercise browser rendering. Private configuration
is still initialized from the checkout defaults before session creation.

The default `--profile full` requires every phase below. An explicit
`--profile controller` qualifies only the four original coding turns across
controller restart, crash and reconnect, plus their completion and cleanup.
It never replaces viewers and always leaves `active_viewer_handoff_qualified`
and `worktree_read_parity_qualified` false. This permits independent controller
qualification while the separate native handoff build is pending.

After those controller phases preserve the four original viewer epochs, a
separately recorded migration phase replaces each fixture viewer. The original
model turn, provider and execution-daemon epochs must persist, work must advance
through the replacement viewer's actual authenticated management tool, and the
worktree tool inventory and `list_worktrees` results must retain parity. Worktree
creation is not qualified by a read-only listing.

The four original model turns must finish after their private STOP files are
created. Success also requires process settlement; same-account process epochs
and actual private working directories fence any cleanup signals. Original
failure receipts and fixture files remain available. The small Python refusal
controls and TypeScript checks do not qualify native continuity. A native run
is still required; this fixture covers local durable providers and managed
native viewers. SSH transports, installed/legacy viewer migration, worktree-tool
parity and the four current user sessions require their own evidence.

The selection qualifier's `--profile forwarded-default` binds an owned byte relay
directly at the private fixture's advertised default Codex socket. It requires
bidirectional native traffic, rendering of the actual synthetic conversation,
and only unavailable selection events. Socket ownership and permissions must
not promote that forward into execution-host confidence. The fixture backend,
relay, viewer and owned helper groups must all settle. This checks default-path
classification; it does not qualify SSH transport or any model work.

The four-Codex coordinator also accepts `--ssh-host puck.local` to exercise real
OpenSSH. It first verifies the peer's kernel boot identity and account UID match
the local execution account used by its process/socket inspectors. The private
SSH launcher scopes remote helper lookup, HOME, native configuration, tmux and
recovery caches to the fixture, and disables SSH connection multiplexing. It
uses the supplied WebMux binary as a private helper without installing it or
attaching to the user's tmux server. Each viewer explicitly selects the owned
managed daemon. Other physical execution hosts need their own native binary and
process-inspection adapter; this profile cannot map their PIDs into the local
kernel. Source/refusal controls alone do not qualify the SSH coding profile.
