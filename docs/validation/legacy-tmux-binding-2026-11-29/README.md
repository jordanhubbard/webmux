# Owner-reviewed native tmux bindings (#464 / #816)

The pre-repair [reused-socket control](../legacy-tmux-incarnation-2026-11-29/README.md)
proved that a bounded command and an exact socket/session name could attach a
replacement server. This repair preserves that control's requirement in the
extended native test. It adds durable owner approval, a native server-side
incarnation check and transactional publication of the verified client.

## Behavior

An old saved local viewer has no binding and cannot attach automatically. Its
owner can inspect the current destination through the owner-authorized, read-only
preview endpoint and deliberately approve that selection. Preview and Cancel do
not launch a client. The selection binds owner/window, route and working directory,
resolved executable/socket, controller host/boot/account, native server PID/start
time and session ID/creation time. Once approved, the resolved executable/socket
stay pinned even if inherited PATH or `TMUX` changes.

The native `if-shell -F` checks identity on the destination server before running
`attach-session -E`. WebMux observes that exact native child PID attached to the
expected incarnation, rechecks the route and persists approval before replacing
the old viewer. Native queries run outside the broker lock with a five-second
bound. A refusal, metadata race, deletion or failed candidate preserves the old
viewer and history. No provider is created, adopted or stopped as fallback.

Unknown binding versions, scripts and remote wrappers require manual attachment.
Socket whitespace is preserved, relative sockets use the recorded working
directory, and quoted option values retain their literal data. Native input still
uses #826's readiness gate; queued input from an old viewer is never replayed.

## Executed checks

The [receipt](receipt.json) hashes all changed production/test source and the
executables used. These checks ran on that component source before its commit:

- Full Go server race suite and vet passed on Linux; no fixture environment leaked
  into the run. Native targeted tests include a real local-owner HTTP server.
- Twelve targeted controls passed without skips using a verified Ubuntu tmux
  3.2a package on the Linux host. This qualifies that userspace version, not the
  native Ubuntu 22.04 operating system.
- The same eleven session controls and one owner-authorized HTTP control passed
  without skips on Puck macOS ARM64 with native tmux 3.8. Both cross-built Go test
  executables passed strict ad-hoc signature verification and their remote hashes
  matched locally retained binaries. No WebMux or user coding service was changed.
- The real native session test starts two servers with identical session names.
  It exercises explicit review, automatic restore, inherited-server drift,
  socket replacement while the old viewer remains alive, deliberate rebind and
  recreation of a session on the same server. Input reaches only the selected
  provider; the sibling and original provider survive. A replacement-server hook
  proves that refusal occurs before the wrong attachment, not after it.
- Applying only [the guard mutation](guard-disabled.patch), leaving the remaining
  post-launch checks enabled, makes that same test fail with
  `unreviewed replacement server was attached before refusal: "yes" <nil>`.
  This is the expected failed negative control, retained in its log.
- The native HTTP check proves unauthenticated 401, another owner's 404,
  unreviewed 409, no-store preview, reviewed 200/connected, private persisted
  binding metadata and retention of the original server.
- All five maintained strict TypeScript projects, frontend lint, the production
  build and 412 frontend tests passed. Four new dialog tests cover deliberate
  approval, Cancel, uncertain failure without automatic retry and response identity.
- Fresh-profile Linux Chrome drove a private loopback application home with a
  real tmux provider. Preview/Cancel dispatched no reconnect. Deliberate review
  attached, a later approved reconnect used no new selection, and an orderly
  controller stop/new process restored the same viewer/provider without another
  reconnect POST. Browser keystrokes reached the native pane both times. The
  [browser receipt](browser-receipt.json), stage JSON, screenshot and exact ad-hoc
  drivers are retained here. Drivers contain execution-specific build paths and
  are historical evidence, not general installed tooling. The JavaScript driver is
  archived as `browser-check.mjs.txt`; it is evidence text, not maintained source.
- Windows AMD64 server tests cross-compiled; native external tmux is unsupported.

To rerun the core native cases from `webmux/server` with Go and tmux on PATH:

```sh
env -u WEBMUX_COORDINATION_EXPECTED_SESSION -u WEBMUX_RECOVERY_SESSION \
  go test -count=1 -v ./internal/session ./internal/httpapi \
  -run '^(TestExternalTmux|TestGuardedExternalTmux|TestRestoreReattachesSavedTmux|TestNativeLegacyTmuxRestore|TestOrdinarySilentTerminal|TestNativeExternalAttachmentHTTPRequiresOwnerReview)'
```

## Acceptance boundaries

This qualifies a local native viewer migration component. It does not establish
that an unverified tmux destination contains the original work. Identity fields
are not cryptographic provider authentication, and controller/account scope does
not attest a pane's actual remote execution host, lifecycle owner, coding
conversation, worktree or policy. The dialog makes this uncertainty visible.

Rig/Agent Deck version-specific behavior was retired, not implemented by this
change. #464 remains open for explicit supersession/integration acceptance; #318
follow-ups, #816's complete roadmap, exact-final-source native/reboot qualification,
signed/notarized release delivery and installed upgrade acceptance remain open.
