# Changelog

All notable changes to WebMux are documented here.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

## [Unreleased]

## [1.9.24] - 2027-01-01

### Added
- Open a localhost tmux terminal with the top-bar **New Terminal** button and place it in the next available workspace slot (#1663).
- Pan with arrow buttons and use a full extra row and column of empty slots to open or move terminal panes (#1663).

### Fixed
- Retry timed-out build-source Git observations once at the existing five-second deadline; refuse unavailable metadata for tracked sources while preserving unknown Git identity for source archives (#1693).
- Keep the touch overview at a stable height so terminal panes stop resizing and their scroll controls remain tappable (#1688).
- Preserve pane sizes and empty source positions when extending the workspace, including after reload; reveal newly created terminals from zoom and keep toolbar controls visible when wrapping (#1663).
- Retain every requested terminal placement when inventory replies overlap, and keep live navigation working when browser session storage is unavailable (#1663).
- Keep delayed file uploads bound to the original session, provider run and pane; retain delivered paths for manual paste when that target changes, and preserve focus when users switch terminals during upload or clipboard decoding (#1666, #1682).

### Changed
- Share desktop clipboard decoding and terminal file-transfer handling across renderers while preserving paste encoding, focus and broadcast isolation (#1666).
- Retire the unused standalone VNC workspace and move its useful coverage to the active desktop workspace (#1667).
- Reuse the CLI JSON request executor and share bounded HTTP request parsing while preserving endpoint-specific schemas, limits and errors (#1669, #1670).
- Separate pure evaluator review parsing and intervention preparation from budget, persistence and dispatch orchestration (#1668).

## [1.9.23] - 2026-12-31

### Fixed
- Restore Claude session recovery and waiting worker ownership (#1303).
- Update `ws`, `minimatch` and their glob dependencies to compatible patched releases; the npm dependency audit reports no vulnerabilities (#1660).

## [1.9.22] - 2026-12-29

### Fixed
- Install Linux source-built servers into a durable versioned runtime before registering systemd; migrate historical executable overrides while retaining their other settings (#1652).
- Preserve managed Codex review recovery when its supervisor is lost or an earlier review was discarded (#1510, #1599).
- Keep protected local terminals registered when an explicit Unix delete cannot verify their shutdown (#1563).
- Refresh terminal search highlights after resize and reflow, and hide successfully exited shell windows while retaining recovery state (#1623, #1625, #1648).

### Added
- Integrate scoped MAC project observations and verified OpenCode task continuation with their existing opt-in policy and documented qualification boundaries (#674, #1225).
- Retain exact-viewer browser relay support for its explicitly pinned native client, plus bounded Windows process and publication diagnostics (#1053, #913).

### Changed
- Reconcile all inventoried local and remote branch tips, retaining historical recovery archives and frozen diagnostic definitions without replacing current release gates (#1654).
- Update locked Go and frontend dependencies, including the ANSI parser, MCP SDK, cryptography library, Vite and browser test tools.


## [1.9.21] - 2026-12-19

### Fixed
- Keep shared terminal redraws aligned across browsers with different viewport sizes, and measure the workspace after loading finishes (#1600, #1601).
- Restore a movable floating overview and clickable empty rectangles for opening terminal panes (#1600, #1601).

### Security
- Update the locked semver dependency to 7.8.6, fixing GHSA-rfgr-cjwv-66j6 (#1602).

### Other
- Align release contract checks with protected local owners and launch validation (refs #1581, refs #1577)
- Update semver to patched 7.8.6 for release audit (refs #1602)
- Fix shared terminal geometry and restore workspace interactions (refs #1600)
- Add vteam.project.json build & worker metadata (#1576)
- test: retain worker navigation trace when first companion navigate stalls (#282) (#1588)
- Trace launchd fake-manager invocations for timeout attribution (#324) (#1587)
- Record Darwin boot and process identity for terminal recovery (refs #1574)
- Continue an interrupted Linux terminal stop only on explicit confirmation (refs #1563)
- Connect Linux terminal Stop confirmation to the browser (refs #1563)
- Dispatch Linux terminal Stop against its pinned workload scope (refs #1563)
- Bind Linux Stop selections to the saved terminal workload (refs #1563)
- Isolate new Linux local terminal workloads in their own scopes (refs #1563)
- Retain the saved local Stop outcome when publication fails (refs #1563)
- Require exclusive tmux ownership for local restart (refs #1563)
- Keep local registration during an in-flight delete (refs #1563)
- Save Unix local terminal identity before launching its provider (refs #1564)
- Retire provisional review workers on controller exit (refs #1561)
- Retire unpublished managed review workers when recovery fails (refs #1559)
- Explain missing exec launch commands during recovery (refs #1557)
- Time Windows Git job closure (refs #855)
- Show waiting recovery in terminal headers (refs #1554)
- Qualify Claude 2.1.346 and 2.1.347 Linux checkpoints
- Record Claude 2.1.345 task evidence on Apple Silicon (refs #1303)
- Recheck execution and repository evidence after writer wait
- Cancel scoped actions that expire before ledger admission (refs #844)
- Trace Git witnesses for the original remote handoff (refs #1528)
- Release the broker before waiting on scoped-view ledger contention (refs #844)
- Read checkpoint restore receipts after lost browser replies (refs #1548)
- Qualify refusal after losing the managed worker supervisor (refs #1510)
- Reopen idle managed Codex after verified worker exit (refs #1510)
- Anchor terminal Close against the pane edge (refs #1545)
- Reconcile signed recovery receipts after a lost reply (refs #1543)
- Preserve unresolved recovery intents (refs #1541)
- Record managed peer rejoin discovery coverage (refs #631)
- Qualify native recovery through the single Recover click (refs #895)
- Assert recovery minimization on visible terminal panes (refs #1526)
- Qualify stock OpenCode sessions through their versioned adapter (refs #1536)
- Require the dirty destination Git witness in artifact acceptance (refs #855)
- Isolate the Close button layout fixture from native startup (refs #1013)
- Keep named checkpoints bound to the saved conversation (refs #895)
- Qualify managed peer listener loss and rejoin (refs #664)
- Compare the Windows Git launcher with its native payload (refs #855)
- Scope close assertions to visible terminal tiles (refs #1427)
- Exercise window close with both local lifecycle paths (refs #1427)
- Keep active local terminals registered on window close (refs #1427)
- Qualify managed peer coordination across controller restart
- Use Windows lifecycle cleanup in the pane resize test
- Keep Close visible when terminal panes are resized
- Protect pending recovery when an open tab closes a window
- Close terminal windows without discarding pending recovery (#1526)
- Separate builder readiness from reap and trace CLI waits (#1523 #1524)
- Trace Windows Codex journal worker deadlines on demand (#1513)
- Archive madmax managed workspace recovery data
- Qualify managed coordination through discovered node enrollment (#631)
- Archive sparky managed workspace recovery data
- Archive sparky managed workspace recovery data
- Exercise repository-bound managed recovery across reboot (#1510)
- Verify the observed repository for unscoped managed recovery (#1510)
- Archive meateater managed workspace recovery data
- Archive madmax managed workspace recovery data
- Archive puck managed workspace recovery data
- Use a native absolute path in the managed-pane test (#1510)
- Refuse active managed Codex recovery before supervisor launch (#1510)
- Verify managed recovery refuses active goals across Linux reboot (#1510)
- Qualify managed Codex recovery across a Linux guest hard reset (#1510)
- Reopen an idle managed Codex pane after verified reboot (#1510)
- Review history from completed managed handoff panes (#1510)
- Inventory unlinked Linux executables still running after updates
- Verify managed recipients for remote coordination handoffs (#1499)
- Exercise managed coordination access across abrupt controller loss (#1499)
- Bind native Codex goal tool calls to their managed thread (#1499)
- Grant managed Codex coordination before its first goal (#1499)
- Publish verified managed Codex peers without a viewer (#1499)
- Retain the original project on managed Codex executions (#1499)
- Verify the managed Codex source project before launch (#1499)
### Other
- Attribute Windows Git witness deadlines to process creation, repository reads, or live job members in coordination inspection traces (#1528)

## [1.9.20] - 2026-12-14

### Other
- Keep native Windows provider fixture switches after Codex launch (#1496)
- Normalize combined module checksum order
- Bump eslint from 10.14.0 to 10.16.0 in /webmux
- Bump github.com/chromedp/chromedp in /webmux/server
- Bump @types/node from 26.6.6 to 26.6.12 in /webmux
- Bump golang.org/x/sys from 0.50.0 to 0.51.0 in /webmux/server
- Bump github.com/prometheus/prometheus in /webmux/server
- Bump js-yaml from 5.5.0 to 5.6.0 in /webmux
- Bump @typescript-eslint/parser from 8.74.0 to 8.75.0 in /webmux
- Bump go.etcd.io/bbolt from 1.5.0 to 1.5.1 in /webmux/server
- Bump github.com/golang-jwt/jwt/v5 from 5.3.1 to 5.4.0 in /webmux/server
- Bump jsdom from 31.0.1 to 31.2.0 in /webmux
- Wait for the interactive Claude recovery refusal (#1333)
- Retain the managed Claude recovery diagnostic on Windows (#1333)
- Admit qualified Claude 2.1.345 idle recovery on Apple silicon
- Preserve waiting coding sessions when Recover cannot reopen them
- Roll back canceled agent views before ledger updates
- Retain native Windows discovery wire and scope diagnostics
- Verify retired pane preparation rejects unsupported platforms
- Recover retired local panes from authenticated ownership (refs #1427)
- Restore Windows process-ownership diagnostics (#1479)
- Document checkpoint management and verified boot recovery (refs #895) (#1478)
- Bound recovery delivery to stalled tmux clients (#1099) (#1477)
- Authenticate host-managed Claude transport inputs in task checkpoints (#1442)
- Trace the CLI deletion wait through authorization and persistence (#1265) (#1476)
- Trace project proof used for a refused coordination claim (#913) (#1475)
- Reconcile authenticated shell readiness in recovery (#1472) (#1474)
- Record native Windows ARM64 discovery in the roadmap (#631) (#1473)
- Upload full Windows MSI diagnostics only on failed qualification (#572) (#1470)
- Profile native Windows coordination ledger timeouts on demand (#1471)

## [1.9.19] - 2026-12-13

### Other
- Allow qualified idle recovery for Claude 2.1.327 on arm64 macOS (#1468)
- Observe Codex journals with large tool results (#1466)

## [1.9.18] - 2026-12-13

### Changed

- Use Ghostty for browser terminal rendering and add split-pane tiling. [#1423](https://github.com/jordanhubbard/webmux/pull/1423)
- Save the session ID, deletion source, and timestamp alongside the inventory update so a missing tile can be traced after a controller restart. [#1432](https://github.com/jordanhubbard/webmux/pull/1432) · [#1433](https://github.com/jordanhubbard/webmux/pull/1433)

### Fixed

- Wheel input scrolls the selected terminal's output, including retained alternate-screen output. Shift-wheel pans the grid. Copying wrapped selections keeps the original line breaks. [#1423](https://github.com/jordanhubbard/webmux/pull/1423)
- Preserve the first command when a Linux terminal connects or a Windows snapshot renderer starts. [#1431](https://github.com/jordanhubbard/webmux/pull/1431) · [#1423](https://github.com/jordanhubbard/webmux/pull/1423)
- On Linux, one-click Recover can repair the exact original stock Codex daemon executable for a signed package checkpoint on Codex 0.177.3 or 0.177.4. It retains the install policy and the original conversation. [#1435](https://github.com/jordanhubbard/webmux/pull/1435)
- Claude recovery waits for native startup prompts and leaves a task in manual review when a tool error leaves its outcome uncertain. [#1420](https://github.com/jordanhubbard/webmux/pull/1420) · [#1421](https://github.com/jordanhubbard/webmux/pull/1421)
- Restore the original local terminal tile from a verified inventory backup and waiting worker. [#1428](https://github.com/jordanhubbard/webmux/pull/1428)
- Keep temporary macOS browser contexts working with the companion navigation flow. [#1424](https://github.com/jordanhubbard/webmux/pull/1424)

### Diagnostics

- Add bounded traces for native node enrollment failures and mobile companion navigation. [#1426](https://github.com/jordanhubbard/webmux/pull/1426) · [#1429](https://github.com/jordanhubbard/webmux/pull/1429)
- Record updated native host and recovery test evidence in the roadmap. [#1422](https://github.com/jordanhubbard/webmux/pull/1422)


## [1.9.17] - 2026-12-12

### Other
- Bound optional Windows MSI diagnostic uploads (#572)
- Enable native coordination for Claude Code 2.1.341 (#1415)
- Retain macOS race test timing on failure (#1211)
- Persist the live Codex daemon executable with task checkpoints (#1411)
- Report native recovery exit after intent acceptance (#1411)

## [1.9.16] - 2026-12-12

### Other
- Log bounded Codex startup blockers (#895) (#1409)
- Trace browser companion navigation requests (#282) (#1408)
- Trace TLS node enrollment in the identity mutation fixture (#1406)
- Resolve remote message routes without scanning work ledgers (#844) (#1407)
- Preserve signed Claude history when observing completion (#1403)
- Isolate time-sensitive service helper tests (#1404)
- Verify absence before retrying an in-flight handoff (#1402)

## [1.9.15] - 2026-12-12

### Other
- Trace failing settings dialog test phases (#1383)
- Drive handoff retries during recipient proof tests (#1394)
- Cover ambiguous Claude Monitor expiry notifications (#1303)
- Recognize Claude Monitor and Agent background launches (#1303)
- Keep Claude checkpoints unsettled during background work (#1303)
- Refresh outdated waiting recovery helpers on reattach (#1395)
- Authorize recovery after a verified Linux Codex writer exit (#1391)
- Retain verified Codex task status in a waiting terminal (#1391)
- Point waiting terminal panes to the Recover button (#1387)
- Read the recovery receipt when the browser loses its response (#1384)

## [1.9.14] - 2026-12-12

### Other
- Qualify manual Claude 2.1.333 recovery on Linux ARM64 (#1387)
- Wait for recipient visibility in lost coordination reply tests (#1312)
- Offer Claude recovery when the Windows terminal worker survives (#1381)
- Preserve Claude review identity after a delayed startup hook (#1358)

## [1.9.13] - 2026-12-12

### Fixed

- Keep one-click Recover working when a saved setting changes just before the request. [#1376](https://github.com/jordanhubbard/webmux/pull/1376)
- Stop a stalled macOS permission helper during WebMux shutdown so the controller can restart and reattach terminals. [#1374](https://github.com/jordanhubbard/webmux/pull/1374)
- Keep terminal scroll buttons working with retained alternate-screen output and applications that handle mouse scrolling. [#1373](https://github.com/jordanhubbard/webmux/pull/1373)

### Changed

- Support native steering in official OpenCode 2.5.1. [#1372](https://github.com/jordanhubbard/webmux/pull/1372)
- Report why startup recovery could not verify a task checkpoint. [#1371](https://github.com/jordanhubbard/webmux/pull/1371)

### Other

- Verify delayed peer snapshot admission in the revocation test. [#1375](https://github.com/jordanhubbard/webmux/pull/1375)
- Make the storage symlink permission test independent of umask. [#1380](https://github.com/jordanhubbard/webmux/pull/1380)

## [1.9.12] - 2026-12-12

### Changed

- Show the verified outcome of an OpenCode steering step alongside its delivery in the evaluator, including after a WebMux restart. [#1367](https://github.com/jordanhubbard/webmux/pull/1367)

### Fixed

- Start repository configuration and root checks while Git layout verification runs, keeping the same verification deadline. [#1368](https://github.com/jordanhubbard/webmux/pull/1368)
- Retry discovery five seconds after startup so peers still opening their DNS-SD sockets can respond. [#1369](https://github.com/jordanhubbard/webmux/pull/1369)

### Other
- Show verified OpenCode steering delivery in the evaluator (#1094)
- Start independent repository witnesses concurrently (#855)
- Keep coordination maintenance provisioning outside the broker lock (#844)
- Reap Windows Git jobs before joining their results (#855)
- Split Windows Git wait timing at process exit (#855)
- Check the current CLI wait state as the event stream opens (#1265)
- Describe the one-click recovery controls (#1358)
- Cancel the CLI test event stream after early failures (#1359)
- Give each Windows source diagnostic sample its own deadline (#855)
- Keep repository witness causes in work input verification (#855)
- Distinguish zero-duration Windows Git launch samples (#1355)
- Verify viewer heartbeats traverse a real federation relay (#1234)
- Preserve Git repository verification deadline causes (#855)
- Allow receipt retries after recipient repository proof returns (#1351)
- Reconnect terminal viewers after a stalled WebSocket (#1234)
- Reconnect live terminal viewers after a normal socket close (#1234)

## [1.9.11] - 2026-12-11

### Fixed

- Recover a terminal with one click. WebMux reconnects the terminal and reopens the verified saved conversation when available. The tile shows when the terminal is opening the conversation or shell and points to the terminal for the outcome. [#1315](https://github.com/jordanhubbard/webmux/pull/1315) · [#1338](https://github.com/jordanhubbard/webmux/pull/1338)
- Recover eligible Codex 0.177.1 work, connect to the pinned Codex socket in long home paths, and preserve evidence of a goal that finished between observations. [#1294](https://github.com/jordanhubbard/webmux/pull/1294) · [#1298](https://github.com/jordanhubbard/webmux/pull/1298) · [#1300](https://github.com/jordanhubbard/webmux/pull/1300)
- Recognize settled Claude Code turns through authenticated hooks on Unix and Windows. Retain deliberate native recovery for interrupted sessions. [#1306](https://github.com/jordanhubbard/webmux/pull/1306) · [#1308](https://github.com/jordanhubbard/webmux/pull/1308) · [#1309](https://github.com/jordanhubbard/webmux/pull/1309)
- Recognize verified unfinished Claude turns from the native journal. With supported Claude releases, one-click Recover verifies the original conversation and leaves it ready for input, including Claude Code 2.1.341 under Windows x64 and ARM64 managed settings, and Claude Code 2.1.345 on Linux ARM64. [#1332](https://github.com/jordanhubbard/webmux/pull/1332) · [#1334](https://github.com/jordanhubbard/webmux/pull/1334) · [#1339](https://github.com/jordanhubbard/webmux/pull/1339)
- Stop the private OpenCode server on Linux when its WebMux supervisor exits unexpectedly. [#1342](https://github.com/jordanhubbard/webmux/pull/1342)
- Retry removal of temporarily locked Windows service files and verify cleanup before reporting a successful uninstall. [#1318](https://github.com/jordanhubbard/webmux/pull/1318)
- Keep remote handoffs available when an older failed refresh arrives after a newer request has verified the peer. [#1320](https://github.com/jordanhubbard/webmux/pull/1320)
- Retry remote handoffs when the receiving session temporarily loses repository verification. [#1324](https://github.com/jordanhubbard/webmux/pull/1324)
- Stop Windows Git child processes when repository verification is canceled or times out. [#1329](https://github.com/jordanhubbard/webmux/pull/1329)
- Keep repository verification from waiting for unused Git error output held open by a descendant. [#1343](https://github.com/jordanhubbard/webmux/pull/1343)
- Enforce the SSH recovery probe deadline when a child keeps the output pipe open, and reject oversized capability replies. [#1322](https://github.com/jordanhubbard/webmux/pull/1322)

### Packaging

- Preserve the Developer ID signing identity when reinstalling the macOS client from source. [#1336](https://github.com/jordanhubbard/webmux/pull/1336)
- Support Developer ID signatures and notarization for the standalone macOS server and client when distribution credentials are configured. [#1268](https://github.com/jordanhubbard/webmux/pull/1268)
- Report Windows MSI fixture verification, clean installation, and upgrade as separate packaging steps with their own deadlines. [#1321](https://github.com/jordanhubbard/webmux/pull/1321)

### Diagnostics

- Report automatic recovery refusal stages, Windows peer route failures, Xvfb startup failures, and Windows Git process and output-drain timings. [#1302](https://github.com/jordanhubbard/webmux/pull/1302) · [#1313](https://github.com/jordanhubbard/webmux/pull/1313) · [#1311](https://github.com/jordanhubbard/webmux/pull/1311) · [#1316](https://github.com/jordanhubbard/webmux/pull/1316)
- Record where native Windows browser handle snapshots spend their diagnostic deadline. [#1331](https://github.com/jordanhubbard/webmux/pull/1331)
- Measure broker lock wait, inventory copying, and authority work during peer snapshot export. [#1345](https://github.com/jordanhubbard/webmux/pull/1345)

## [1.9.10] - 2026-12-10

### Fixed

- Restore verified Codex 0.177.0 work on shared daemons. Persist native goal evidence before publishing recovery and keep the original goal boundary across repeated hints. [#1279](https://github.com/jordanhubbard/webmux/pull/1279) · [#1280](https://github.com/jordanhubbard/webmux/pull/1280) · [#1282](https://github.com/jordanhubbard/webmux/pull/1282) · [#1286](https://github.com/jordanhubbard/webmux/pull/1286)
- Stop accepting HTTP and HTTPS connections together during shutdown. Close idle event streams and incomplete headers while active requests finish within the existing grace period. [#1276](https://github.com/jordanhubbard/webmux/pull/1276) · [#1287](https://github.com/jordanhubbard/webmux/pull/1287) · [#1292](https://github.com/jordanhubbard/webmux/pull/1292)
- Keep the server ready for terminal sessions and manual peers while network discovery starts. A blocked discovery call no longer delays shutdown. [#1288](https://github.com/jordanhubbard/webmux/pull/1288)
- Recover CLI wait progress when the event feed is full by checking session state directly. [#1277](https://github.com/jordanhubbard/webmux/pull/1277)
- Use limited rights to identify Codex descendants on Windows and retry transient WinSW gateway failures. [#1275](https://github.com/jordanhubbard/webmux/pull/1275) · [#1274](https://github.com/jordanhubbard/webmux/pull/1274)
- Return exit status 0 from `webmux-client --help`. [#1272](https://github.com/jordanhubbard/webmux/pull/1272)

### Observability

- Record where coordination peer snapshots spend time, including broker lock acquisition and copying. [#1283](https://github.com/jordanhubbard/webmux/pull/1283) · [#1284](https://github.com/jordanhubbard/webmux/pull/1284)

### Documentation

- Correct macOS Guacamole RDP proxy installation and plugin lookup guidance. [#1289](https://github.com/jordanhubbard/webmux/pull/1289)
- Record the scoped MCP refresh behavior verified on Codex 0.177.0. [#1278](https://github.com/jordanhubbard/webmux/pull/1278)

## [1.9.9] - 2026-12-10

### Security

- Build with Go 1.27.5 to incorporate upstream HTTP, MIME and JSON security fixes (#1259).
- Update `golang.org/x/net` to v0.64.0 for GO-2026-7051 and GO-2026-7052 (#1269).

### Other
- Discard stale alternate scrollback on full redraw (#1249)
- Scroll terminal output without sending shell history keys (#1249)
- Qualify hosted Ubuntu package fallback with cold and warm controls (#1243)
- Separate original launch and durable receipt deadlines in the regression (#1239)
- Bound full Ubuntu USB fixture package downloads (#1243)
- Retain Windows MSI qualification progress before installer phases (#572)
- Overlap source commit and ref observations (#855)
- Distinguish original creation lock and receipt timeouts (#1239)
- Qualify supervisor freeze through its native input fence (#523)
- Bind promoted macOS archives to notarization evidence (#152)
- Bind macOS notarization to exact-main release admission (#152)
- Require Developer ID signature before macOS distribution (#152)
- Guide macOS users through Local Network discovery permission (#1165)
- Make OpenCode task evidence durable before publication (#1230)
- Prove work context rejects a configured repository filter (#855)
- Keep one supervised owner per selected OpenCode conversation (#1225)
- Reject false OpenCode completion after an aborted model result (#1225)
- Qualify ordinary handoffs across a canceled Git witness (#1223)
- Retain handoffs during temporary repository proof loss (#1223)
- Report verified OpenCode advice as queued

## [1.9.8] - 2026-12-10

### Fixed

- Select and copy complete terminal lines when dragging from a triple-click across soft wraps. [#1220](https://github.com/jordanhubbard/webmux/pull/1220)
- Resume verified Codex work after a Windows reboot even when shutdown interrupts the live process observation. Completed tasks stay idle, and missing or damaged journals require review. [#1217](https://github.com/jordanhubbard/webmux/pull/1217)
- Keep terminal recording active through bursts of small reads within the existing four MiB queue limit. [#1215](https://github.com/jordanhubbard/webmux/pull/1215)
- Serialize session coordination binding refreshes so concurrent maintenance passes advance their cursor safely. [#1221](https://github.com/jordanhubbard/webmux/issues/1221)
- Preserve Windows Codex recovery checkpoints by flushing the verified journal and its directory hierarchy before publishing the checkpoint. [#1161](https://github.com/jordanhubbard/webmux/pull/1161)
- Keep recovery available for manual review when Codex tool outcomes cannot be verified. Recover Work explains when checkpoint evidence is missing. [#1203](https://github.com/jordanhubbard/webmux/pull/1203) · [#1204](https://github.com/jordanhubbard/webmux/pull/1204) · [#1209](https://github.com/jordanhubbard/webmux/pull/1209) · [#1213](https://github.com/jordanhubbard/webmux/pull/1213)
- Start local coordination on IPv6-only hosts and keep private browser sockets within Linux path limits. [#1198](https://github.com/jordanhubbard/webmux/pull/1198) · [#1196](https://github.com/jordanhubbard/webmux/pull/1196)
- Declare Local Network usage and Bonjour service types in the macOS server bundle. [#1183](https://github.com/jordanhubbard/webmux/pull/1183)
- Wait for sender project verification before delivering overlap notifications. [#1191](https://github.com/jordanhubbard/webmux/pull/1191)
- Keep surviving Windows console owners outside the application directory so the installer can remove it. [#1185](https://github.com/jordanhubbard/webmux/pull/1185)

### Added

- Log each startup recovery decision so an operator can see whether a task was eligible and whether WebMux prepared a continuation. [#1199](https://github.com/jordanhubbard/webmux/pull/1199)

### Verified

- Input revocation on a live SSH stream and native OpenCode dispatch fencing. [#1210](https://github.com/jordanhubbard/webmux/pull/1210) · [#1207](https://github.com/jordanhubbard/webmux/pull/1207)

### Other
- Hold automatic recovery when Codex Code Mode effects are unverified
- Qualify live SSH stream input revocation
- Require a terminal result for yielded Codex shell sessions
- Exercise native OpenCode dispatch fencing
- Run Windows ARM64 recovery qualification separately
- Retain accessible-link navigation diagnostics
- Keep recovery guidance changes independently mergeable
- Require recorded Codex tool results for automatic recovery
- Explain missing task evidence in Recover Work (#895)
- Keep the manual endpoint fixture private under a shared umask (#1197)
- Use IPv6 loopback for local coordination when IPv4 is unavailable (#1197)
- Keep private browser sockets within the Linux path budget (#916)
- Qualify idle OpenCode advice refusal with the native coordinator (#1094)
- Requalify replaced Codex observer endpoints (#1192)
- Exercise restrictive Windows provider bootstrap jobs (#1013)
- Bind native tool provenance to live Linux process images (#91)
- Record current native discovery acceptance (#631)
- Report per-session startup recovery decisions (#895)
- Document overlap notices waiting for sender project verification (#1190)
- Defer overlap delivery while the sender project is unverified (#1190)
- Exercise legacy peer claim context over authenticated HTTPS (#1188)
- Delete the protected WinSW smoke home through NTFS APIs (#1184)
- Clean up the WinSW smoke home as its service account (#1184)
- Install the recovery fixture under its preserved service identity
- Preserve the first installed terminal fixture failure
- Release the recovery state lock before the NTFS ancestor barrier
- Load Windows PowerShell Utility for the installed service control
- Exercise installed Windows terminal custody across WinSW lifecycle
- Keep detached Windows console owners outside the install directory
- Fix the frozen Windows Codex journal control for #837
- Document the macOS discovery permission check (#1165)
- Declare macOS local network discovery usage (#1165)
- Rescan after a Windows journal handle closes (#1181)
- Allow stock Codex executable verification to finish (#1179)
- Avoid duplicate Windows task snapshot durability barriers (#912)
- Keep the native SSH controller crash qualification reproducible (#631)
- Verify a lost claim reply stays idempotent across restart (#631)
- Qualify an active worker lease across a verifier restart (#631)
- Verify a released worker fence stays historical after restart (#631)
- Use an absolute executable in native Codex fixture (#895)
- Document Windows HTTPS enrollment firewall evidence (#631)
- Verify native handoff persistence across receiver restart (#631)
- Pin the fixture runtime and preserve native tool receipts (#631)
- Use the ordinary launcher in the discovered native pair (#631)
- Keep coordination observations off the recovery publication path (#912)
- Avoid a redundant recovery policy publication barrier (#912)
- Require NTFS directory barriers at the task publication boundary
- Flush newly created Windows cache ancestors (#912)
- Refuse automatic recovery without NTFS publication #912
- Flush pinned cache ancestors for NTFS recovery #912
- Flush the pinned NTFS recovery directory #912

## [1.9.7] - 2026-12-09

### Other
- Preserve RDP tunnel authentication (#1170)
- Provision scoped MCP for one-shot Codex launches (#1168)
- Enroll discovered nodes before native agent qualification (#631)
- Wait for the native viewer selection to settle in restart tests (#1160)
- Document macOS inbound firewall checks for discovery (#1165)
- Read the typed Codex viewer selection in the native fixture (#1160)
- Record remote message receipt outcomes in the lost reply regression (#1163)
- Persist verified Codex journals before Linux and macOS recovery checkpoints (#1157)
- Observe first shared Codex launch when its native startup policy allows it (#1160)
- Recognize stale Codex sockets after a verified reboot (#1160)
- Retain the settled Codex journal when its viewer disconnects (#1160)
- Carry reboot evidence through isolated Codex preflight (#1160)
- Preserve waiting-worker boot evidence when sending terminal hints (#1160)
- Wait for authenticated readiness of manually launched servers (#1159)
- Reserve shared Codex recovery once per conversation and boot (#1160)
- Authenticate capture and waiting host boot evidence (#1160)
- Observe Codex viewer selections on the scoped native connection (#1160)
- Document Windows Firewall requirements for mDNS discovery (#1153)
- Advertise concrete macOS discovery listener addresses (#1154)

## [1.9.6] - 2026-12-09

### Other
- Record OpenCode V2 task checkpoints and unresolved tool effects (#1149)
- Keep observing Codex during native recovery startup (#1144)
- Keep self-hosted Go module caches outside the checkout (#1150) (#1151)
- Honor mDNS interface selection on Windows (#1141)
- Restore exact OpenCode V2 conversations (#1148)
- Fetch Guacamole verification metadata from Apache CDN #1145 (#1146)
- Resolve macOS DNS-SD listener records without address records (#1142) (#1143)
- Allow scoped IPv6 URLs in the server manager (#631) (#1140)

## [1.9.5] - 2026-12-09

### Other
- Keep recovery previews bound to the current host observation (#1139)
- Update @vitejs/plugin-react to 6.3.1 (#1061)
- Distinguish native Windows Codex ownership probe failures (#1138)
- Update tuios.dev/progstatus to 0.1.1 (#1056)
- Update golang.org/x/net to 0.63.0 (#1058)
- Isolate Windows browser fixture homes per invocation (#1136)
- Update modernc.org/sqlite to 1.64.0 (#1055)
- Update github.com/chromedp/cdproto to 0.161.1 (#1059)
- Support scoped IPv6 link-local discovery listeners (#1134)
- Exclude the exited process inventory helper from native state observation (#1133)
- Clean up private OpenCode backends when their wrapper exits (#1132)
- Verify terminal clipboard after reconnect and resize (#1130)
- Bound Ubuntu package mirror selection for native USB CI (#1071)
- Select the pinned Go toolchain for native TypeScript (#1131)
- build(deps): bump github.com/chromedp/chromedp in /webmux/server (#1057)
- build(deps-dev): bump @playwright/test from 1.65.0 to 1.65.2 in /webmux (#1062)
- build(deps-dev): bump globals from 17.14.0 to 17.15.0 in /webmux (#1063)
- build(deps-dev): bump @typescript-eslint/parser in /webmux (#1064)
- build(deps-dev): bump ws from 8.23.0 to 8.23.1 in /webmux (#1065)
- build(deps): bump actions/setup-node from 7.1.0 to 7.2.0 (#1054)

## [1.9.4] - 2026-12-08

### Fixed
- Allow reviewer guidance during an already-running Codex turn whose persistent goal remains blocked, without resuming that goal or changing its scope, usage or limits. Work placement, result notification and migration retain their active-goal requirement (#1126).
- Admit native Claude conversation advice in qualified idle and background-shell states on official versions 2.1.337/2.1.339. Preserve receiver policy, same-session identity and phase checks, one-attempt dispatch and independent native delivery receipts (#1126).
- Keep an uncertain Claude advisory as its own bounded, durable message record so it cannot permanently block different guidance for new findings. Preserve late receipt reconciliation across service restoration, refuse duplicate input and retain execution and migration fences (#1128).

## [1.9.3] - 2026-12-08

### Fixed
- Isolate native activity long-polls from short status and control requests. Watching four local or remote hosts no longer exhausts the client’s request slots and prevents steering; activity subscriptions retain bounded admission and release their slots on cancellation (#1123).

## [1.9.2] - 2026-12-08

### Added
- A floating cluster statistics page with host-wide CPU, memory, network receive/transmit and disk read/write graphs. Each server persists measurements in embedded Prometheus TSDB across restart, with day/week/month line charts and live stacked bars, without requiring a model connection; authenticated cluster reads preserve existing HTTPS node identity and fleet observation grants (#1112).

### Changed
- Put Resources and Steering behind explicit icon-and-label toolbar toggle buttons in modeless floating panels, preserving the session grid dimensions and reviewer draft while hidden. Move optional MAC/Hermes status under More (#1112).

### Fixed
- Allow native CI jobs to finish integration checks and cache cleanup within a 45-minute job budget; retain all individual test deadlines (#1115).
- Restore minimized sessions using the visibility state currently rendered by the session menu, avoiding a race with delayed effect refs (#1113).

## [1.9.1] - 2026-12-08

### Fixed
- Preserve native-session credentials independently when fleet coordination enrollment changes a peer credential. Explicit native credential rotation is checked against the receiving account and enrolled runtime audiences before saving; failed checks leave both grants unchanged (#1108).
- Distinguish peer authorization, missing enrollment, unavailable runtimes and transport failures without exposing private receiver responses (#1108).
- Explain migration preflight failures for missing project authority pins, private worker paths, unavailable execution managers and retained identity conflicts. Authenticated API errors and Settings status provide bounded repair hints before source execution is paused (#1109).

### Changed
- Groom the complete open backlog: retire obsolete Codex-fork qualification and the superseded blanket release campaign; close scoped fixes already shipped while retaining current defects and unfinished feature work. The full disposition inventory is in `docs/backlog-2026-12-08.md` (#1110).

## [1.9.0] - 2026-12-08

### Added
- Move supported already-running managed Codex jobs between Linux hosts while retaining the original goal, history, scope and cumulative accounting. Native input drain, sealed checkpoints, independently verified source stop and destination readiness precede continuation; the original authority validates and accepts the result once (#1049).
- Configure separate sending, receiving and automatic migration permissions, approved peers, local managed workers and scope-bound validation from Settings or the administrator API. Migration defaults off and requires pinned HTTPS peer grants.
- Start an explicit new managed job through Settings/API and open the official Codex TUI in the session grid. Reconnect and controller-crash recovery retain the original owned worker rather than launching a replacement.
- Review and steer an admitted continuation under its original task authority, including paused-goal resumption and retained acknowledgements after lost replies.

### Fixed
- Allow enrolled native workflow steering outside Git using a local native-session namespace. This grants no repository, file-claim, work-placement or migration authority; repository-bound tasks cannot escape their original authority by losing Git metadata (#1105).
- Separate immutable execution custody from later reviewer lease generations, reconcile uncertain native outcomes without repeating input, and avoid receipt-audit deadlock while an operating-mode change waits.
- Retain managed worker activity notifications across subscription startup and refresh races, preserving prompt discovery of newly registered work (#1107).

Supported migration requires Linux managed execution and self-contained workspace metadata. Existing unmanaged/remote work and linked Git worktrees are refused; controller SIGKILL qualification does not imply host-reboot recovery.

## [1.8.1] - 2026-12-08

### Fixed
- Allow native workflow advice for the independently qualified official Claude Code 2.1.339 on Linux, preserving existing workers, native permission controls and strict delivery receipts (#1102).
- Extend the isolated native qualification tool to exercise the actual interactive CLI as well as print mode.

## [1.8.0] - 2026-12-08

### Added
- Independent server-side review with persistent provider URL/key/model configuration, editable steering guidance, visible decisions and native advice receipts. Terminal mode remains independent of model configuration; Coordinator mode enables fleet observations and steering.
- Resource-aware independent work assignments with owner/task bindings, capacity reservations, local worker interfaces and reviewer-requested work proposals. Existing running work is not migrated without verified checkpoint/stop support.
- Native steering integrations for official Codex, Claude, Pi and OpenCode, including durable delivery/readback and native paused-goal resumption where the runtime supports it. No coding CLI fork is required.
- Optional session-log discovery/read APIs and timestamped host resource telemetry for authorized coordination.
- Scoped native loaded-session and goal activity subscriptions, with owner-fenced snapshots, content-free invalidations and peer forwarding (#995).

### Changed
- Reviewer visibility is controlled from the menu bar; the session menu selects and navigates directly to a grid window.
- Login token lifetime is configurable independently of browser idle sign-out.
- Native TypeScript 7 source builds and strict source-inventory checks, rebuilt from pinned upstream source with the fixed Go runtime/text dependency; ESLint retains its supported TypeScript 6 compatibility API (#264, #948).
- Release admission has a complete historical gate inventory. Duplicate builds/test passes and the blanket sixteen-item backlog checklist are removed; investigation workflows are manual-only. Publication promotes verified exact-main artifacts instead of rebuilding them.

### Fixed
- Preserve native task bindings, advice receipts, model budgets and steering cooldowns across server restarts and large output pages.
- Ignore background sampling and tmux clock repaints when assessing task progress, and retain capacity ownership while native background commands run.


## [1.7.1] - 2026-12-03

### Fixed
- Signing in again after an idle sign-out no longer signs the browser straight back out: the stored last-activity time is now cleared on sign-out (#926, #940)

## [1.7.0] - 2026-12-03

### Added
- Idle session timeout setting (Settings, `app.ui.idle_timeout_minutes`): sign a browser out after N whole minutes (1-10080) of keyboard, mouse, touch or wheel inactivity; `0`/blank means Never (the default). Browser sign-out only: terminals, agent sessions and recovery checkpoints keep running and the login token lifetime is unchanged. Activity is shared across same-owner tabs, the deadline uses wall-clock time, and malformed values are rejected with HTTP 400 (#926, #938)

## [1.6.0] - 2026-12-02

### Added
- Owner messages are addressed by (host, session) and need no project binding: `session send` / `POST /api/session-coordination/messages` now reaches sessions without a verified project, and a target on another node is forwarded over the peer's `coordination_messages` grant via the new `POST /api/federation/coordination/owner-messages` (synchronous, idempotent on `request_id`) (#929, #936)

### Other
- test(cli): pin Windows local-session terminate refusal (#934) (#935)

## [1.5.1] - 2026-12-02

### Added
- session create/terminate/input and cross-server arrival events (#932)

## [1.5.0] - 2026-12-02

### Added
- owner messages to sessions, coordination events and 'session send' CLI
- catalog-derived OpenAPI, /api/help and /llms.txt with route drift test (WM-R01)
- read-only headless session list/inspect/wait and events client (WM-R02)
- owner-scoped resumable SSE event feed at GET /api/events (WM-R03)
- surface OSC 7501 program status as live reported session state (WM-R04)
- show program-reported status in terminal tile header
- resume sessions after an unclean webmux exit
- share scoped credentials through native WebMux hubs (#804)
- enforce FIFO admission at the fenced worker authority (#790)

### Fixed
- bump minimatch to 11.0.10 for high-severity advisories
- allow program states on WebSocketMessage and narrow connection states
- allocate a globally unclaimed closed-port fixture (refs #921, #816)
- retain readiness at final query budget exhaustion (refs #916)
- update cross-spawn to patched 7.1.2 (refs #91, #816)
- verify and refresh legacy WinSW fixture downloads for #915
- preserve Go telemetry routing across private fixtures for #919
- handle queued startup interruption before #916 browser admission
- query private keyring through an owned initialized client for #916
- wait for owned encrypted collection within #916 startup budget
- drain startup frames within the existing byte budget (#110)
- retain input until local tmux configures its PTY (#110)
- refresh expired WinSW authorization within verified download bounds (#915)
- retain readiness at final query budget exhaustion (refs #916)
- update cross-spawn to patched 7.1.2 (refs #91, #816)
- verify and refresh legacy WinSW fixture downloads for #915
- preserve Go telemetry routing across private fixtures for #919
- handle queued startup interruption before #916 browser admission
- query private keyring through an owned initialized client for #916
- wait for owned encrypted collection within #916 startup budget
- refresh expired WinSW authorization within verified download bounds (#915)
- drain startup frames within the existing byte budget (#110)
- retain input until local tmux configures its PTY (#110)
- join the USB relay cancellation closer before release (refs #900, #816)
- isolate parallel native screen fixture outputs (#857)
- observe remote MAC hubs from worker hosts (#848)
- keep TCP owners reachable throughout port probing (#839)
- preserve saved Make listener ports across restart (#839)
- retain compiled Go cache across browser credential fixtures (#828)
- migrate stopped legacy service wrappers with rollback (#832)
- preserve installed Playwright cache in private keyring fixtures (#828)
- adopt WinSW process-lifetime stop fix for qualification (#832)
- validate legacy tmux reattachment before restoring viewers (Closes #821, Refs #816)
- remove retired coordinators from installation guidance (#819)
- include private daemon qualifier in strict TypeScript coverage (Refs #264, #816)
- normalize VNC fixture data with updated Node types (#369)
- keep macOS privacy grants on a stable WebMux.app signature
- stop mDNS advertisements from claiming the hostname
- advertise explicit bound discovery addresses [skip ci]

### Other
- docs: record R01 disposition
- docs: architectural review and disposition matrix for WM-R01..R14
- docs: retain admission timing checks with current input fixes (refs #844)
- docs: retain admission timing checks with current input fixes (refs #844)
- test(qualification): resolve WinSW fixture defaults after legacy binding for #915
- test(qualification): use platform-native expected path for #919
- diagnose(test): retain private keyring exit classification for #916
- test(windows): load interpreter utility module for #915 controls
- test(windows): resolve first Node executable for #915 controls
- ci: qualify stacked pull requests with original source and packaging gates (#915)
- test(terminal): verify startup input order and stale epoch isolation (#110)
- diagnostics: distinguish coordination admission waits (refs #844, #816)
- test(qualification): resolve WinSW fixture defaults after legacy binding for #915
- test(qualification): use platform-native expected path for #919
- diagnose(test): retain private keyring exit classification for #916
- test(windows): load interpreter utility module for #915 controls
- test(windows): resolve first Node executable for #915 controls
- ci: qualify stacked pull requests with original source and packaging gates (#915)
- test(terminal): verify startup input order and stale epoch isolation (#110)
- docs: retain Node24 build compatibility acceptance (refs #905, #816)
- build: align Node24 minimum with jsdom31 (refs #905, #894, #816)
- build(deps-dev): bump jsdom from 24.1.3 to 31.0.1 in /webmux
- test: retain authentication handoff phases and failure artifacts (refs #110, #816)
- docs: retain exact-window presentation acceptance (refs #902, #816)
- docs: reconcile recovery source and retain USB shutdown acceptance (refs #895, #900, #816)
- build(deps-dev): bump @vitejs/plugin-react in /webmux
- docs: retain any-host cluster continuity acceptance (refs #898, #816)
- docs: retain task-aware restart acceptance in release scope (refs #895, #816)
- build(deps-dev): bump @testing-library/jest-dom in /webmux
- build(deps): bump github.com/chromedp/chromedp in /webmux/server
- build(deps-dev): bump vite from 8.3.5 to 8.4.0 in /webmux
- build(deps): bump github.com/chromedp/cdproto in /webmux/server
- build(deps): bump github.com/charmbracelet/x/ansi in /webmux/server
- build(deps): bump github.com/modelcontextprotocol/go-sdk
- build(deps-dev): bump the vitest group in /webmux with 2 updates
- build(deps): bump golang.org/x/crypto in /webmux/server
- build(deps): bump actions/setup-go from 7.0.0 to 7.1.0
- docs: retain Core timeout and native policy-close failure (#816, #880, #881)
- docs: preserve new native feature-discovery failures (#816, #877, #878)
- docs: retain complete GNU proof and additional acceptance criteria (#816)
- Verify Linux ARM64 archives and preserve complete acceptance inventory (#870)
- docs: retain native timer failure and current qualification boundaries (#867)
- ci: use native ARM64 runner on existing Linux baseline (#870)
- ci: preserve per-release libc floors and ARM64 receipts (#870)
- ci: add Linux ARM64 native packaging gates (#870)
- docs: retain native timer failure and current qualification boundaries (#867)
- docs: preserve recovered native qualification evidence for #816
- docs: retain new native findings and integration boundaries for #816
- Scope native fixture privilege changes to explicit child modes (Refs #863)
- Attribute installed Homebrew tools and separate SBOM declarations (Refs #91)
- Retain native ARM64 witness phases under full package concurrency (#855)
- Remove inherited debug bypass from native permission fixture (#837)
- Check Windows descendant ownership before requesting duplicate rights (#837)
- Archive the remaining obsolete producer report without altering its evidence (#846)
- ci: repeat the native Windows owned-journal inventory (#837)
- diagnostics: retain native repository witness phases (#855)
- Record composed source admission and preserve all 91 acceptance sources (#816)
- diagnostics: identify refused Windows ownership scan operations (#837)
- Retain label correction controls and new native acceptance findings (#816)
- test: isolate coordination clients from inherited sessions (#847)
- Describe unverified saved attachments without claiming a live tmux process (#846)
- Record integrated cleanup checks and retained failure controls (#846)
- Preserve reviewed socket pinning with current attachment bindings (#846)
- Archive merged historical receipts and reconcile all release sources (#846)
- Remove retired coordinators and retain private saved-session data (#846)
- Isolate coordination client fixtures from live session identity (#847)
- Trace bounded coordination request phases for native timeout diagnosis (Refs #844)
- Reject unsupported APT config paths before writing output (Closes #842)
- Bind native and Make receipts to the final port-ownership repair (#839)
- Retain TCP ownership regression and final Make receipts (#839)
- Record native listener and public Make acceptance (#839)
- test: make private keyring path assertions portable (#828)
- test: retain combined qualification and bounded native failure phases (#816)
- docs: retain full current merge and defect acceptance scope (#816)
- test: retain reservation reply barrier phases on failure (#834)
- docs: retain native encrypted-keyring qualification and original failures (#828)
- docs: reconcile partial branch custody and retired host guidance (#816)
- test: isolate Linux browser fixtures in encrypted keyrings (#828)
- Isolate upload gate deadline from closed-service assertion (#813)
- Archive historical browser driver as evidence text (#464)
- Require owner-reviewed native tmux bindings before replacing external viewers (#464)
- Queue legacy tmux input until native PTY setup completes (#826)
- Retain phase and native output on legacy restore timeout (#826)
- Retain native reused-socket restore failure under #464 and #816
- docs: freeze release acceptance sources and branch custody for #816
- Show Hermes sessions when a local mac is discovered (#815)
- Restore verified CWD for reattached local providers (#808)
- test: distinguish terminal soft wraps from application hard breaks (#801)
- test: qualify duplicate-host discovery isolation [skip ci]
- docs: reconcile Make workflow acceptance for #762 [skip ci] (#798)
- docs: reconcile browser storage and relocation acceptance [skip ci]
- docs: reconcile discovery evidence and active coordination tracker [skip ci]
- docs: retain native unavailable-discovery qualification [skip ci]
- test: qualify manual peers with unavailable discovery [skip ci]
- docs: bind browser preflight gates to current main integration
- docs: retain native IPv6 endpoint qualification and original failure [skip ci]
- test: admit explicit native IPv6 discovery qualification [skip ci]
- docs: reconcile completed USB acceptance guidance (#120) (#792)
- docs: bind corrected application preflight scope and regression proof
- test: keep browser-free Playwright invocations independent
- test: preserve same-actor queue ticket across fresh request IDs (#790)
- Read canonical MAC project registrations through scoped bindings (#789)
- test: qualify native Linux discovered-peer application lifecycle (#794) [skip ci]
- test: preflight Linux companion sandbox before E2E (#784)
- Qualify Linux native baseline and reproduce owner config drift (#788)
- Update Homebrew to WebMux 1.4.7 (#786)
- docs: qualify full native Windows core target (#760) [skip ci]
- docs: record installed backend handoff compatibility (#707) [skip ci]
- docs: record native Windows MCP cohort comparison (#760) [skip ci]
- docs: record scoped four-session continuity proof (#752) [skip ci]
- test: check model availability before coding proof (Refs #736, #752) [skip ci]
- test: isolate qualification SSH host trust (Refs #736, #752) [skip ci]
- test: qualify controller image cutovers (Refs #736, #752) [skip ci]
- docs: describe backward daemon compatibility qualification (Refs #752) [skip ci]
- test: qualify private native daemon upgrades (Refs #752) [skip ci]
- build(deps): bump actions/setup-go from 7.0.0 to 7.1.0
- build(deps): bump actions/cache from 5.1.0 to 6.1.0
- build(deps): bump golang.org/x/text in /webmux/server
- build(deps): bump github.com/charmbracelet/x/ansi in /webmux/server
- diagnostics: preserve reserve control UTF-8 bytes on Windows (#450)
- diagnostics: compare pinned Windows exception reserve for #450
- build(deps-dev): bump ws from 8.22.1 to 8.23.0 in /webmux
- build(deps-dev): bump @typescript-eslint/parser in /webmux
- build(deps): bump github.com/chromedp/cdproto in /webmux/server
- build(deps): bump golang.org/x/sys in /webmux/server
- build(deps): bump golang.org/x/term in /webmux/server
- build(deps-dev): bump argon2 from 0.45.1 to 0.45.2 in /webmux
- build(deps-dev): bump @typescript-eslint/eslint-plugin in /webmux
- build(deps-dev): bump @types/node from 24.19.2 to 26.6.6 in /webmux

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
- [2026-12-17T10:25:01Z] Attribute launchd fake-manager query timeouts (#324): the native fixture records per-invocation entry/exit receipts and timed launchd tests print them with host load/pressure on failure; production checker, one-second query deadline and assertions unchanged (task:01a27d98, by:Software Engineer/software_engineer)
- [2026-12-17T10:51:08Z] Browser companion e2e failures with a still-pending first navigate now wait (bounded 20 s) behind it for the worker's navigation trace and retain it as workerSettlement in browser-input-diagnostics; test deadlines unchanged (#282) (task:01a27d98, by:Software Engineer/software_engineer)
- [2026-12-17T14:02:21Z] Correct vteam.project.json: deployment sources point at packaging.yml, drop release-prep 'make release' from build commands, add linux/arm64 and windows/arm64 workers (PR #1576) (task:01a27dd7, by:Software Engineer/software_engineer)
- [2026-12-17T00:46:38Z] Add native orchestration qualification ledger, exact-source runner and receipt; unsupported requirements remain tracked as open gaps (#989) (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T04:22:06Z] Bound coordination-agent repository-binding refresh by request age (3.5s) so responses precede the original 5s client header deadline; attributed from hosted ARM64 trace 91c0dc54 (bindings 1.055s→5.333s) (#844) (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T04:27:20Z] Windows Codex discovery excludes earlier-born stale Toolhelp parent links instead of refusing the owned scan; native regression added (#837) (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T04:39:44Z] Windows Codex discovery also excludes query-denied stale Toolhelp children proven earlier-born by a handle-free system snapshot; native foreign-account counterexample added (#837) (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T05:42:17Z] Repeat TestCoordinationSharedReservationRevocationDuringRecovery in the opt-in native Windows coordination repetition workflow so the buffered resolver stages can attribute a #834 recurrence (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T01:28:11Z] Fix coordination ledger-writer wait livelock: WaitForLedgerWriter no longer reserves the writer, so concurrent scoped views cannot starve each other (#722) (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T01:37:20Z] SSH recovery capability probe now reports the failing SSH phase (incl. sshd MaxStartups/PerSourcePenalties admission refusal) from bounded stderr; silent recovery fallbacks print fixed diagnostics; real-sshd tests (#719) (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T07:01:40Z] Codex process observer retains bounded per-phase evidence (inventory/file-listing timing, method, lsof status, refusal reason) and the identity test prints it on failure; lsof observer path now qualified on Linux (#714) (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T14:22:06Z] macOS/non-Linux Unix: explicit DELETE of a local tmux terminal is refused while attached or while its webmux-<id> tmux session may be live; removal only after tmux confirms absence; replacement during probe conflicts (#1563) (task:01a27d96, by:Software Engineer/software_engineer)
- [2026-12-21T07:18:00Z] Sync the merged Windows packaging stall incident and corrected capture runbook to the vteam branch (#1609) (task:01a29035, by:Software Engineer/software_engineer)
- [2026-12-21T19:07:24Z] Bump @typescript-eslint/eslint-plugin from 8.72.2 to 8.76.0 (PR #1619) and sync the patched semver 7.8.6 pin from main (task:01a2996b, by:Software Engineer/software_engineer)
- [2026-12-21T20:50:23Z] Bump the server dependency golang.org/x/crypto from 0.60.0 to 0.62.0 (PR #1618) (task:01a2996b, by:Software Engineer/software_engineer)
- [2026-12-22T06:29:06Z] Bump @types/react from 19.3.0 to 19.3.4 (PR #1614) (task:01a2996b, by:Software Engineer/software_engineer)
- [2026-12-22T06:54:42Z] Bump the server MCP Go SDK from 1.9.0 to 1.9.1 to restore exact-integer tool arguments in decimal and scientific notation (PR #1621) (task:01a2996b, by:Software Engineer/software_engineer)
- [2026-12-22T06:57:57Z] Bump the server Chromium DevTools Protocol dependency github.com/chromedp/cdproto from 0.161.4 to 0.162.2 (PR #1620) (task:01a2996b, by:Software Engineer/software_engineer)
- [2026-12-22T07:02:14Z] Bump the frontend test dependency jsdom from 31.2.0 to 31.3.0 (PR #1616) (task:01a2996b, by:Software Engineer/software_engineer)
- [2026-12-22T09:35:10Z] Bump frontend ESLint from 10.16.0 to 10.17.0 (PR #1613) (task:01a2996b, by:Software Engineer/software_engineer)
- [2026-12-22T11:11:08Z] Bump Playwright Test from 1.65.2 to 1.66.1 (PR #1612) (task:01a2996b, by:Software Engineer/software_engineer)
- [2026-12-20T04:12:37Z] Document Windows MSI packaging stall evidence and capture steps for timeout and cancellation triage (#1609) (task:01a29035, by:Software Engineer/software_engineer)
- [2026-12-21T05:59:38Z] Make the Windows packaging stall capture compatible with GitHub CLI 2.46.0 and collect MSI failure bundles (#1609) (task:01a29035, by:Software Engineer/software_engineer)
- [2026-12-22T13:10:08Z] Wait for both terminal search highlights to paint before visual snapshots (#1623) (task:01a29d9a, by:Software Engineer/software_engineer)
- [2026-12-22T14:32:21Z] Refresh open terminal search results and highlights after pane reflow (#1625) (task:01a29e08, by:Software Engineer/software_engineer)
- [2026-12-22T16:08:47Z] Refresh open terminal search counts and highlights after a resize-triggered PTY redraw (#1625) (task:01a29e08, by:Software Engineer/software_engineer)
- [2026-12-22T19:30:17Z] Fit the narrow terminal visual fixture to the viewport so search screenshots show both highlights (#1625) (task:01a29e08, by:Software Engineer/software_engineer)
- [2026-12-25T06:16:50Z] Reconcile the work branch with main, retain protected-session CLI coverage, and isolate the Linux handoff test fixture (task:01a2abd6, by:Software Engineer/software_engineer)
- [2026-12-25T06:46:24Z] Reconcile main with the vteam work branch and require Linux and Windows CLI termination to preserve protected local sessions (task:01a2abd6, by:Software Engineer/software_engineer)
- [2026-12-26T23:33:28Z] Verify systemd ExecStart and the running WebMux build during source installation (#1635) (task:01a2b4ae, by:Software Engineer/software_engineer)
- [2026-12-26T23:43:03Z] Match the recovery rejection test fixture to the API error response (#1635) (task:01a2b4ae, by:Software Engineer/software_engineer)
- [2026-12-28T17:41:45Z] Bump js-yaml from 5.6.0 to 5.6.1 in /webmux (PR #1638) (task:01a2bdb8, by:Software Engineer/software_engineer)
- [2026-12-28T17:39:42Z] Bump frontend Vite from 8.4.0 to 8.4.6 (#1640) (task:01a2bdb8, by:Software Engineer/software_engineer)
- [2026-12-28T18:39:14Z] Resolve Guacamole declarations in frontend tests when Git symlinks are disabled (task:01a2bdf1, by:Software Engineer/software_engineer)
- [2026-12-29T01:18:03Z] Hide terminal windows after successful exits while preserving session registrations and recovery evidence (#1648) (task:01a2bf5f, by:Software Engineer/software_engineer)
- [2026-12-29T01:19:02Z] Close shell windows after verified successful exits, including when a viewer reconnects (#1648) (task:01a2bf5f, by:Software Engineer/software_engineer)
- [2026-12-29T01:25:35Z] Replay saved shell window visibility to late viewers and stabilize closure checks at both viewport widths (#1648) (task:01a2bf5f, by:Software Engineer/software_engineer)
- [2026-12-29T01:35:28Z] Verify the managed shell exit status before closing a tmux-backed window (#1648) (task:01a2bf5f, by:Software Engineer/software_engineer)
- [2026-12-17T13:22:03Z] Publish verified OpenCode continuation qualification commits (#1225/#1231/#1233/#1538) to draft PR #1229 (task:01a27d98, by:Software Engineer/software_engineer)
- [2026-12-17T06:18:34Z] Windows cancellation control (#715) now records Node fixture admission counters (TCP accepts, parsed requests by path, hit-line write/flush) before navigation and at hit-wait end, classifying a missing fixture hit as no_browser_connection / connection_without_request / hit_not_flushed / hit_flushed_not_scanned; assertions and deadlines unchanged (task:01a27d97, by:Software Engineer/software_engineer)
- [2026-12-17T15:46:09Z] Attribute Windows AMD64 repository witness timeouts to launch, job reads, or live members in the coordination refusal trace; fixture assertions, timeouts and retries unchanged (#1528) (task:01a27d96, by:Software Engineer/software_engineer)
- [2026-12-17T15:10:00Z] Trace client and server sides of the positive CLI wait in TestRealServerListInspectWaitEvents to attribute Windows ARM64 'last state: unknown' timeouts; wait path and 5s deadline unchanged (#1524) (task:01a27d96, by:Software Engineer/software_engineer)
- [2026-12-17T17:01:34Z] Capture bounded native exit state, late-wait timing and stderr tail when the canonical builder fixture server does not reap, without relaxing the 5s deadline (#1523) (task:01a27d96, by:Software Engineer/software_engineer)
- [2026-12-17T17:14:35Z] Label every Windows Codex journal ownership refusal with an operation and Win32/NTSTATUS code in the opt-in trace for the AMD64 boot-checkpoint diagnosis (#1513) (task:01a27d96, by:Software Engineer/software_engineer)
- [2026-12-17T17:35:22Z] Reopen a registered managed Codex pane for review after its supervisor and app-server are lost on the same boot, gated by VerifyLostWorker (refs #1510) (task:01a27d96, by:Software Engineer/software_engineer)
- [2026-12-18T01:26:55Z] Assert HTTP 400 and the missing launch-command diagnostic in the exec reconnect contract on all platforms (#1577) (task:01a2825a, by:Software Engineer/software_engineer)
- [2026-12-18T04:17:03Z] Allow one explicit managed Codex review Recover after a verified unpublished worker discard without replaying the original admission (#1599) (task:01a28754, by:Software Engineer/software_engineer)
- [2026-12-18T03:41:29Z] Add a branch-only Windows race diagnostic for the exact #1598 head and baseline without changing tests or deadlines (task:01a2871c, by:Software Engineer/software_engineer)
- [2026-12-29T23:02:39Z] Install Linux source builds into a durable per-user runtime and preserve unrelated systemd overrides during upgrades (#1652) (task:01a2c409, by:Software Engineer/software_engineer)
- [2026-12-29T23:03:52Z] Install Linux source builds into a versioned runtime before registering systemd and verify migration and uninstall preservation (#1652) (task:01a2c409, by:Software Engineer/software_engineer)
- [2026-12-29T23:12:29Z] Keep the installed Linux runtime root when legacy systemd environment files set WEBMUX_ROOT (#1652) (task:01a2c409, by:Software Engineer/software_engineer)
- [2027-01-01T06:35:04Z] Keep New Terminal and Settings visible when the toolbar wraps (#1663) (task:01a2cff2, by:Software Engineer/software_engineer)
- [2027-01-01T06:45:14Z] Preserve terminal layouts after repeated extension moves and reveal new toolbar terminals from zoom (#1663) (task:01a2cff2, by:Software Engineer/software_engineer)
- [2027-01-01T06:49:44Z] Keep terminal extension drops in their previewed positions, restore repeated moves after reload, and reveal new terminals from zoom (#1663) (task:01a2cff2, by:Software Engineer/software_engineer)
- [2027-01-01T06:55:46Z] Reconcile terminal workspace slot geometry and regression coverage with the integration branch (#1663) (task:01a2cff2, by:Software Engineer/software_engineer)
- [2027-01-01T07:39:08Z] Share clipboard decoding and sequential file transfers across terminal renderers and cancel stale work on session changes (#1666) (task:01a2d02a, by:Software Engineer/software_engineer)
- [2027-01-01T07:41:26Z] Retire the unused VNC workspace and cover the shipped VNC/RDP desktop workspace (#1667) (task:01a2d02a, by:Software Engineer/software_engineer)
- [2027-01-01T07:51:43Z] Guard terminal file pastes against replacement panes and preserve focus after switching terminals (#1666) (task:01a2d02a, by:Software Engineer/software_engineer)
- [2027-01-01T07:43:14Z] Keep CLI cancellation tests pending until the client returns (#1669, #1673) (task:01a2d02a, by:Software Engineer/software_engineer)
- [2027-01-01T08:01:41Z] Preserve terminal focus when toolbar image decoding finishes after a terminal switch (#1666) (task:01a2d02a, by:Software Engineer/software_engineer)
- [2027-01-01T07:37:44Z] Retire the unused VNC workspace and test desktop lifecycle, browser-held VNC passwords, and layout recovery in GraphicsWorkspace (#1667) (task:01a2d02a, by:Software Engineer/software_engineer)
- [2027-01-01T07:46:11Z] Fix strict TypeScript compatibility in the desktop workspace tests (#1667) (task:01a2d02a, by:Software Engineer/software_engineer)
- [2027-01-01T08:38:30Z] Wait for the tmux client before testing detach and report command failures on the active subtest (#1677) (task:01a2d064, by:Software Engineer/software_engineer)
- [2027-01-01T09:41:20Z] Retain protected local terminal fixtures outside the shared browser workspace (#1689) (task:01a2d09d, by:Software Engineer/software_engineer)
- [2027-01-01T09:40:45Z] Reconcile current main and preserve the reviewed release notes, desktop and HTTP tests, and session recovery fixes (#1684) (task:01a2d09d, by:Software Engineer/software_engineer)
