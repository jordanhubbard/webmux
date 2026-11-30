# Changelog

All notable changes to WebMux are documented here.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

## [Unreleased]

### Changed
- Source UI/tooling builds require Node.js 24.x >= 24.15.0 for jsdom31 compatibility. `make` selects its existing private, checksum-verified 24.22.3 toolchain for older default runtimes; explicit incompatible overrides fail. Direct npm installs enforce the same build policy. Installed Go-only applications gain no Node dependency (#905).

### Removed
- External coordination integration code, options and historical setup documentation; WebMux is the sole coordinator (#846). Unrecognized saved session metadata remains private and cannot become an ordinary automatic launch.


### Fixed
- On macOS, Homebrew's service starts `WebMux.app` directly so a GUI LaunchAgent can hold TCC grants for local PTYs and tmux servers it starts. Terminal, SSH, and ad-hoc rebuilds do not keep those grants. `make check-macos-signature` fails when the app is unsigned or ad-hoc and does not re-sign it (#152).

## [1.4.7] - 2026-11-27

### Fixed
- Keep surviving terminal processes running when a Linux provider workload is killed for exceeding its memory limit. New provider scopes explicitly use `OOMPolicy=continue`; processes directly killed by the kernel and existing scopes are outside this guarantee.

### Documentation
- Clarify the qualified Node 24.x and Go toolchains for native helper tests, including Linux ARM64 validation, and align coordinator setup guidance with the maintained installer.


## [1.4.6] - 2026-11-27

### Changed
- Generalize USB forwarding guidance to robots, USB security keys and other
  peripherals. Accept a simple simulated USB device for roadmap qualification;
  physical hardware, an iPhone and Xcode are optional (#120).

### Added
- Show owner-scoped USB forwarding leases and request Stop from the browser.
  Pair the foreground helper once, retain control through a dashboard restart,
  and distinguish requested cleanup from acknowledged remote release (#485, #120).
- Keep explicit models and other ordinary settings (Codex `--search` and
  `--add-dir`, Cursor `--add-dir`, named OpenCode agents and display options)
  when recovering Codex, Cursor and OpenCode conversations, instead of
  requiring manual recovery; approval and trust automation is left out (#318).
- Follow in-process Cursor Agent chat switches for session recovery by
  observing the chat store the running agent holds open, limited to the
  recorded project (#318).

### Fixed
- Build and operate fresh Unix source checkouts through the public Make targets,
  with qualified Node/Go bootstrapping and consistent client/server installation.
- Keep browser profiles and transfer files inside private WebMux storage,
  preserve saved profiles, and wait for owned Linux browser processes before cleanup.
- Map remote browser input to the displayed image during resize and recover
  interrupted first frames without replaying navigation.
- Preserve literal runtime values and OS-selected ports; retain failed release
  preparation state and require exact-main platform qualification before publication.
- Honor saved HTTP and HTTPS ports when starting from Make, while preserving explicit overrides, OS-selected ports and existing configuration (#774).
- Retain guest palette and default colors across Windows screen reattachment,
  preserving indexed colors when the running job changes its palette. Keep
  color setters in mixed query/setter batches and block query replies (#355).
- Preserve live extended underline styles/colors when a Windows terminal screen
  is restored after another attachment. Refuse unrepresentable snapshots while
  retaining the running job, and verify real ConPTY snapshots against the
  frontend renderer in Windows CI (#355).

### Security
- Require Go 1.27.4 to address the net/http MaxBytesReader header race
  (GO-2026-6859) reported by the dependency audit.

## [1.4.5] - 2026-11-06

### Changed
- Offer local-only, selected-server-only and all-connected-server terminal views
  in a shared matrix, with owning-server badges and stable colors (#256).
- Update the Chrome DevTools protocol dependency.

### Added
- Expose window project editing and cluster lifecycle controls (#294).
- Add opt-in native two-host qualification for remote views, targeted messages,
  owner isolation, viewer lifecycle, grant revocation and peer restart recovery.

### Fixed
- Automatically copy completed terminal text selections to the browser host
  clipboard for native paste into other windows, without a clipboard dialog (#296).
- Complete saved remote host details when older entries lack a username (#297).
- Support Windows application clipboard reads through the bundled ConPTY, with
  native round-trip and focused-session isolation qualification (#268).
- Embed the pinned, MIT-licensed Microsoft ConPTY runtime on Windows so
  alternate-screen switches survive browser replay, including on Server 2022;
  qualify lifecycle cleanup and startup handshakes (#259).
- Preserve alternate-screen selection when truncating terminal replay, preventing
  stale full-screen status bars from entering scrolling text after reconnect
  and resize (#255).
- Complete macOS service installation even when restarting WebMux disconnects
  the invoking terminal (#292).

## [1.4.4] - 2026-11-04

### Added
- Add, edit, remove and test connected server peers from **Manage servers**,
  available in the toolbar before any peers are configured (#287).
- Configure incoming grants and repair missing credentials through the UI.
  Save credentials privately on the server while retaining service-environment
  configuration support (#287).
- Refresh one server or all selected servers, reload session lists and reconnect
  viewers without restarting their terminal processes (#287).
- Discover managed-host server ports from local multicast or DNS SRV records
  when `webmux-client` receives a bare hostname, and rediscover after a lost
  connection while preserving its enrolled identity (#285).

### Fixed
- Explain unavailable and rejected peer credentials with actionable recovery
  guidance, and prevent older session polls from replacing newer results (#287).

## [1.4.3] - 2026-11-04

### Fixed
- Restore the lower-right thumbnail explorer when viewing another server's
  terminals or all connected servers. Keep click/drag navigation aligned with
  grouped and packed layouts, hidden viewers, and viewport changes (#279, #280).

### Added
- Expose bounded server compatibility and build observations through the
  server-info endpoint, with qualification and integration gaps documented (#277).

### Changed
- Document native bridge integration capabilities and remaining qualification
  gaps (#275).

## [1.4.2] - 2026-11-02

### Added
- Expand the built-in browser with responsive/expanded views, tabs and popups,
  page search, selection copy, file uploads/downloads, JavaScript dialogs and
  native select controls. Improve pointer, keyboard and Unicode input (#271).
- Reuse sign-in handoff for browser links that return to the terminal host;
  open public sites directly in the desktop browser (#271).
- Let compatible applications in focused macOS/Linux terminals read the browser
  pasteboard through OSC 52. Keep replies scoped to the requesting session and
  provider, including with Type to All enabled (#267).
- Add touch-only page-scroll controls for terminal tiles (#237).

### Fixed
- Copy terminal application text immediately without the intrusive confirmation
  badge; retain keyboard and toolbar copy/paste and the native copy fallback (#267).
- Keep Pack above the local scrolling grid and provide Pack in connected-server
  views. Retain the compact matrix across reloads without restarting providers (#267).
- Reject expired, duplicate, wrong-viewer and previous-provider clipboard replies,
  including reads completed after focus leaves and returns (#267).

### Changed
- Update Vite and test matchers, keep React/React DOM and TypeScript ESLint
  parser/plugin versions aligned, and refresh Go networking/YAML dependencies
  (#217, #219, #260, #261, #265).

### Known limitations
- Windows ConPTY consumes application clipboard-read queries before WebMux can
  see them. Automatic application copies and keyboard/toolbar paste remain
  supported; app-driven reads are tracked in #268 and covered by a native
  Windows boundary regression.
- Browser companion sessions require an updated WebMux on the terminal host.
  Headless-browser restrictions, hardware authentication, native OS dialogs, and
  external-provider qualification remain tracked in #110.

## [1.4.1] - 2026-10-31

### Changed
- Migrate legacy coordinator selections to independent preferences. Existing
  agents and terminal viewers keep their owners and continue running (#245).


### Fixed
- Attribute integration activity at the adapter boundary so omitted CLI provider
  fields cannot hide messages or misroute actions in combined views (#245).

## [1.4.0] - 2026-10-31

### Added
- Connect independently running WebMux servers through an optional authenticated
  directory. Keep peer credentials on the servers, map inbound grants to one
  session owner, verify TLS and revoke active viewers when access changes (#238).
- Choose This server, a selected server or All servers. Show server and durable
  project/session labels, interact with remote terminals, and hide or reconnect
  viewers without duplicating or stopping providers (#238).


### Fixed
- Distinguish provider state from viewer transport, retain stale-state warnings
  during server outages, and bound unresponsive peer connections with heartbeats.
- Keep directory polling separate from the mutation request budget and require
  confirmation before restarting a stopped provider.
- Avoid reporting dropped background resize controls as unsent user input;
  continue reporting actual input failures during reconnect gaps.
- Update the lint toolchain's minimatch dependency to 11.0.3 and retire the old
  brace-expansion override so its compatible fixed dependency is used (#240).

### Documentation
- Record the recovered multi-server priority and remaining work in the active
  roadmap; document configuration, ownership, message semantics and limitations.

## [1.3.29] - 2026-10-28

### Changed
- Restore the terminal-first home: start with a 2×2 grid, keep coordination in
  its own tab, and put display preferences, account/host tools, and per-session
  browser helpers behind deliberate controls (#228).
- Guide agent creation from a code folder, suggest editable project and
  purpose-based session names, and keep coordinator activity collapsed (#228).
- Show durable project/session identity in terminal titles, the dock and browser
  window titles. Use coordinator-owned identity for managed sessions and saved
  project labels for ordinary terminals, independently of changing CWD (#228).

### Fixed
- Hide dot-prefixed folders in the coordination workspace browser by default;
  use **Show all** to reveal them (#230).
- Keep **Code folder** synchronized with the folder shown in the browser,
  including parent-folder navigation, so launching an agent does not require
  selecting the same folder again (#232).

### Documentation


## [1.3.28] - 2026-10-28

### Fixed
- Retry macOS service registration while launchd finishes unloading the previous
  job, avoiding intermittent bootstrap error 5 during source upgrades (#225).
- Build the replacement server before interrupting the installed service, so a
  failed source build or parallel `make install-all` leaves the running server
  available (#225).
- Check that the macOS LaunchAgent remains running before reporting a successful
  server installation; propagate startup errors and point to the server log
  instead of silently accepting an exited job (#225).

## [1.3.27] - 2026-10-27

### Other


### Added


### Changed


### Fixed


## [1.3.26] - 2026-10-26

### Added


### Fixed
- Resolve `.local` WebMux server names through mDNS in static Linux
  `webmux-client` builds instead of sending them to unicast DNS (#208).
- Direct client installs to the exact URL shown by the Managed host dialog
  instead of assuming HTTPS on port 8443 with an unspecified certificate name
  (#208).

## [1.3.25] - 2026-10-25

### Added
- Add an optional `webmux-client` that connects outward to an authenticated WebMux server. Pair it explicitly with a saved SSH host to show OS, architecture, CPU count, optional load average, and last check-in; refresh facts, unlink the host, or revoke the client from the Host dialog (#199).
- Publish separate client-only and server-only native archives for macOS, Linux, Windows x64, and Windows ARM64 alongside the combined archives and Windows MSI (#204).

### Changed
- Make `make install` build and install only the client. Use `make install-server` for the server service or `make install-all` for both; corresponding build, package, and uninstall targets are separate (#202).
- Require all three archive variants and their checksums in the native release gate (#204).

### Limitations


## [1.3.24] - 2026-10-24

### Added


### Changed


### Fixed


### Limitations


## [1.3.23] - 2026-10-22

### Added
- Record and independently verify a live Claude Code/Codex challenge-response-ACK exchange, plus a production Codex coding/review workload against Trickle with WebMux restart persistence (#172, #174).


### Changed
- Integrate the pending xterm 6, Vite 8 / React plugin 6, and chromedp 0.21 / CDP 0.158.1 upgrades together (#170).
- Require new linked worktrees to use the repository-owned Literate AI worktree root (#182).

### Fixed
- Keep browser-test tmux cleanup outside Playwright's web-server process group. Treat absent or refused private sockets as already stopped while retaining failures for listening endpoints and unexpected cleanup errors (#156, #186).
- Scroll near workspace edges during tile drags, and cancel safely on Escape or focus loss (#180).
- Send the current terminal size when a viewer connects so text dashboards render correctly on their first frame (#172).
- Require Go 1.27.3 to address the standard-library certificate-trust advisory reported by the dependency audit (#170).
- Update terminal selection fixtures to xterm 6's interactive surface while retaining clipboard-byte and mouse-routing assertions (#170).
- Migrate remote browser actions and screenshot capture to the typed CDP API, and preserve terminal/browser vendor chunks with Rolldown's supported grouping (#170).

### Limitations
- macOS production notarization and Windows Authenticode signing remain pending; physical USB/iPhone/Xcode qualification remains open (#152, #63, #120).

## [1.3.22] - 2026-10-17

### Fixed
- Handle disappearing sysfs serial files while the USB integration fixture polls device detach, preserving unexpected I/O failures (#161).

### Removed
- Remove the unused Host sessions workspace and external session-manager integration (#162).

### Changed
- Update xterm fit and web-links addons to 0.11.0 and 0.12.0 (#138, #137).
- Update golang.org/x/crypto to 0.58.0, x/sys to 0.49.0, and x/text to 0.43.0 (#134).

## [1.3.21] - 2026-10-16

### Added
- Add a Pack control to compact the terminal grid (#147).
- Add a host session-manager workspace with provider-backed session controls (#149).
- Guide macOS local and SSH folder permissions and install a signed app bundle with a stable application identity (#151).
- Integrate desktop clipboard support, deliver pasted terminal images to their hosts, and support clipboard forwarding between separate WebMux windows (#154).

### Fixed
- Keep one macOS local-access check alive while desktop prompts are answered, remove each granted or denied folder from the pending list, and automatically close and remember completion without remounting the dialog (#157).
- Isolate browser-suite request budgets and keep first-run setup from interrupting terminal workflow fixtures (#154).

### Limitations
- Source and native macOS builds use a development signature unless Developer ID signing and notarization are configured; permission persistence across upgrades remains subject to macOS (#152).

## [1.3.20] - 2026-10-12

### Fixed
- Supply a UTF-8 locale for Mosh when a service manager launches WebMux without locale settings; preserve explicitly configured locales (#142).
- Honor SSH fallback for Mosh startup errors and initial UDP connection timeouts. Preserve diagnostics, retain SSH for reconnects, and avoid fallback loops, duplicate initial commands, or replacing established Mosh sessions (#144).

## [1.3.19] - 2026-10-12

### Fixed
- Silently fall back to a normal SSH terminal when optional browser integration is unavailable (#125).
- Recover browser-companion polling after transient navigation or request failures (#110).
- Scope RDP keyboard handling to the viewer and release held keys on blur; provide explicit desktop clipboard access with a manual fallback (#90).
- Add terminal Copy/Paste controls, preserve selection and bracketed paste, and report disconnected or oversized input (#88, #92).
- Release stale agent attachments, serialize polling, report failed mutations, and compensate/reload partially saved layouts (#92).
- Repair dependency lock identities, remove the stale frontend lock, and update vulnerable build dependencies (#89, #93).
- Give SSH USB tests bounded startup time, guaranteed child cleanup and captured diagnostics; exercise the built CLI and worker with a dummy exporter (#127, #128).

### Changed
- Require Go 1.27.2, pin GitHub Actions by commit, add dependency audit/update automation and include component provenance in native bundles (#91).
- Use noVNC 1.7's ESM entry point without the obsolete CommonJS build patch.
- Test native USB/IP enumeration, storage traffic and interruption cleanup through WebMux in a pinned Linux VM (#128).

### Limitations
- Physical USB/iPhone/Xcode acceptance remains unqualified; the Linux virtual fixture does not qualify macOS/Windows USB drivers. Windows signing requires publisher enrollment; WinGet publication awaits upstream review. Remote identity-provider and advanced browser-companion work remain tracked separately.

## [1.3.18] - 2026-10-10

### Added
- Add a USB setup button in every workspace with native software guidance, validated local forwarding commands, and cross-platform peer instructions (#120).
- Add an experimental, bounded SSH transport for separately configured native USB exporters, with verified host keys, loopback-only receiving listeners and automatic cleanup on expiry or disconnect (#120).

### Fixed
- Treat a closed USB transport pipe as normal shutdown when it races context cancellation.

### Documentation
- Record the frontend clipboard, keyboard lifecycle and dependency audit with tracked follow-ups (#87).

### Limitations
- USB redirection requires compatible native exporter/importer software and destination device drivers. Physical USB compatibility, iPhone/Xcode discovery/install/debug and live browser device status remain unverified; the USB button currently guides setup.

## [1.3.17] - 2026-10-07

### Added
- Session-linked CLI sign-in panels use the viewing browser for device codes and passkeys, with a one-shot, state-bound localhost callback relay and explicit terminal-host browser fallback (#114).

### Fixed
- Keep an older viewer from cancelling a newer sign-in attempt for the same terminal.
- Preserve the pinned Node 24 runtime after Homebrew setup changes the CI PATH, keeping packaging verification reliable (#116).

## [1.3.16] - 2026-10-03

### Other
- Separate browser input rate budget from workspace APIs (#110)
- Accept combined browser keyboard modifiers and explain passkey limits (#110)
- Send companion launches to the active terminal viewer (#110)
- Route CLI browser launches through linked terminal companions (#110)
- Route terminal link clicks into the companion browser (#109)
- Make the terminal browser launcher visible and explicit (#109)
- Add terminal browser companion for remote authentication (#109)

## [1.3.15] - 2026-09-29

### Added
- Add a Localhost · tmux quick-connect option for persistent local shells alongside remote SSH sessions in the same terminal workspace.
- Reattach local terminals to their existing tmux shells across reconnects and WebMux process restarts.

### Fixed
- Unlink the hosted macOS runner's legacy OpenSSL before Homebrew dependency upgrades so packaging checks can complete.

## [1.3.14] - 2026-09-22

### Fixed
- Drain Windows terminal output through ConPTY shutdown and cancel input before terminating the process tree, preventing reconnect and close hangs.
- On macOS, launch a local login shell for same-user loopback sessions using the default SSH port and no explicit credentials, retaining the WebMux process's GUI/keychain context.
- Continue using SSH for custom ports, explicit credentials, other users, remote hosts, and non-macOS platforms.

## [1.3.13] - 2026-09-21

### Changed
- Ship standalone Go executables with the web interface and default configuration embedded.
- Remove the legacy Node.js server; use the Go server for runtime sessions and APIs.
- Use native release bundles for Homebrew installations.

### Fixed
- Terminate Windows terminal process trees on reconnect and close to prevent raw-input children from hanging ConPTY teardown.
- Keep mouse and focus reports in their originating terminal when Type to All is enabled.
- Reset terminal modes on reconnect so stale mouse tracking does not leak into a new process.
- Suppress unbuttoned mouse movement reports that appear as stray characters; clicks, dragging, and scrolling remain available. Application hover behavior is intentionally disabled.
- Allow Option-drag text selection on macOS in mouse-enabled terminal applications and restore terminal focus after toggling transcript logging.

### Documentation
- Clarify terminal copy/paste, selection modifiers, and broadcast behavior in the in-app help.

## [1.3.12] - 2026-09-21

### Other
- Migrate server APIs and terminal sessions to Go with checked TypeScript tooling (#78)
- docs: connect the project narrative to the chronological AI chronicle (#76)

## [1.3.11] - 2026-09-12

### Other
- Unify dialogs and preserve terminal application shortcuts (#70)
- Add Windows ARM64 packaging job (best-effort) (#67)
- Fix vulnerable dependencies and switch release helper to PR-based flow (#66)
- Update Homebrew formula for v1.3.10 (#58) (#62)

## [1.3.10] - 2026-09-10

### Added
- publish a tested Windows x64 runtime ZIP and per-user MSI with checksum files and foreground/service launchers

### Fixed
- document and continuously test the Homebrew 6 formula-trust bootstrap required before tapping the custom repository URL

## [1.3.9] - 2026-09-10

### Added
- install WebMux with one Homebrew formula on macOS and Linux, including per-user launchd and systemd services
- publish macOS ARM64 and Linux x86-64 runtime bundles with SHA-256 checksums
- test Homebrew installations and extracted bundles on both platforms in CI

### Documentation
- document Homebrew installation, migration from source checkouts, upgrades, and configuration preservation

## [1.3.8] - 2026-09-09

### Changed
- require Node.js 24 LTS and upgrade GitHub Actions to their Node 24-based v7 releases
- replace unchecked VNC and RDP client types so frontend lint runs without warnings

## [1.3.7] - 2026-09-09

### Added
- add Ctrl+Shift+L to pause or resume transcript logging for the focused terminal
- show a REC indicator while transcript logging is active

## [1.3.6] - 2026-09-08

### Fixed
- queue WebSocket messages sent during connection setup so the initial terminal resize reaches the remote PTY ([#27](https://github.com/jordanhubbard/webmux/pull/27), thanks [@de-ataka](https://github.com/de-ataka))

## [1.3.5] - 2026-09-08

### Added
- add an operator settings dialog for runtime-safe application configuration
- expose session logging, terminal, workspace, transport, hosted-font, and host-switcher settings from the top-bar gear

### Security
- restrict application configuration writes to administrators in secure mode while retaining operator access in trusted mode

## [1.3.4] - 2026-09-08

### Added
- add opt-in, per-launch terminal transcript logging under `WEBMUX_HOME/logs/sessions/`

### Documentation
- refresh feature, architecture, development, and contributor documentation
- split macOS, Linux, and Windows setup into focused platform guides
- point the WebMux origin story at the successor `mac` project

## [1.3.3] - 2026-08-27

### Added
- show a prominent refresh action in disconnected terminal, VNC, and RDP windows
- add GitHub issue forms and a pull request template

### Changed
- replace beads task management with GitHub Issues and pull requests

## [1.3.2] - 2026-08-25

### Added
- add prominent reconnect overlays

### Other
- bd: update sync.remote

## [1.3.1] - 2026-08-23

### Fixed
- roll back xterm.js 6 mouse regression

## [1.3.0] - 2026-08-23

### Added
- upgrade terminal stack to xterm.js 6

## [1.2.7] - 2026-08-23

### Other
- Fix SSH sessions receiving xterm query escape replies.
- bd init: initialize beads issue tracking

### Fixed
- suppress xterm.js OSC/CPR query replies in SSH sessions so interactive
  programs like `gh auth login` no longer fail with unexpected `\x1b]` escapes

## [1.2.6] - 2026-08-23

### Fixed
- highlight the dock icon for the focused terminal

## [1.2.5] - 2026-08-21

### Fixed
- handle expired login sessions

## [1.2.4] - 2026-08-11

### Added
- admin-managed multi-user accounts with richer login UI

### Fixed
- refresh auth status on logout so login screen shows correct mode
- make start/stop/restart service-manager aware

### Other
- chore: make e2e test harness provision its own browser

## [1.2.3] - 2026-08-07

### Other
- test: wait for terminal cycle state

## [1.2.2] - 2026-08-07

### Fixed
- await persistence shutdown on Windows

### Other
- test: retry Windows temporary directory cleanup

## [1.2.1] - 2026-08-07

### Added
- add native Windows hosting support
- add terminal prompt favicon
- scroll focused terminal into view
- add keyboard terminal cycling
- add terminal grid limits
- add workspace minimap for quick navigation
- add client-side color themes from .itermcolors files
- add shift-to-scroll hint in terminal workspace
- add RDP support via Apache Guacamole (guacd)
- check port availability before binding to avoid collisions

### Fixed
- validate active GitHub account for releases
- await session event writes
- await session event writes
- recognize shifted terminal cycling keys
- load terminal grid config after auth
- add comment to empty catch block in useAuth test
- remove eslint-disable for missing react-hooks plugin
- repair test suite after RDP/rename feature additions
- prevent server crash on PTY resize and stop 1Password triggering
- improve diagnostics for startup port display and VNC connect errors
- correct MCP server config schema in .mcp.json
- add comment to empty catch block in useAuth test
- remove eslint-disable for missing react-hooks plugin

### Other
- Confine hosted fonts to config directory
- Improve touch terminal sizing and input handling
- Add config-directed terminal font hosting
- Add configurable terminal font family
- Fix agent session access enforcement
- Document agent views setup
- Add optional agent status hook
- Add configurable agent workspace UI
- Add configurable agent session backend
- Fix upstream PR integration issues
- test: clean up frontend renders
- test: clean up frontend renders
- security: code-review pass — auth, SSRF guard, input validation
- Persist minimize state on server for cross-device sync
- Restore minimized tiles to nearest empty cell instead of original position
- Force terminal re-render on restore from minimized
- Fix CI: update tests for new props, fix upload size limit handling
- Fix drag-and-drop, sticky tab bar, visual bell, and content preservation
- Persist minimize state across reloads and add direct geometry input
- Sort tab bar alphabetically by session title
- Add minimize/restore for terminal tiles with tab bar
- Add window lock/delete protection with global and per-window toggles
- Add configurable auto-scroll with global and per-window toggles
- Remove AI sidebar, suppress 1Password doorhanger
- Fix CI: update tests for new props, fix upload size limit handling
- Add window lock/delete protection with global and per-window toggles
- Add configurable auto-scroll with global and per-window toggles

## [1.2.0] - 2026-04-12

### Other
- Add VNC desktop session support with dual-pane workspace
- Fix release script clobbering dependency versions in package-lock.json

## [1.1.2] - 2026-03-11

### Other
- Fix release script to include package-lock.json in version bumps

## [1.1.1] - 2026-03-11

### Other
- Add release automation (make release / release-minor / release-major)

## [1.1.0] - 2026-03-11

### Added
- Window drag-to-move: drag any tile by its title bar to swap it with another tile, keeping the grid packed with no holes
- Scroll-to-bottom button (↓) in every window's title bar

### Fixed
- Test flakiness: wrap async `useEffect` calls in `act()` to suppress React warnings
- Wait for component data-loading in ConnectionDialog tests before firing events
- Use `--localstorage-file` flag to isolate localStorage state across vitest runs
- Add `--no-deprecation` to Playwright `NODE_OPTIONS` to silence Node warnings
- Split inline `border` shorthand that triggered a CSS parser warning

## [1.0.0] - 2026-03-05

### Added
- Configurable terminal tile size (cols/rows) with top bar controls
- Persistent service with auto-reconnect on startup
- Grid-based session placement
- Move runtime config to `~/.config/webmux`
- Multi-user auth, session scoping, saved hosts, input broadcast
- Web-native terminal multiplexer with SSH and Mosh support
- xterm.js frontend with React, Vite, and TypeScript
- Express + ws + node-pty backend
- launchd/systemd service management
- Full test suite: unit, integration, and E2E (Playwright)
