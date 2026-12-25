# WebMux active roadmap

Current backlog: [v1.9.1 disposition inventory](backlog-2026-12-08.md).
The Codex-fork qualification campaign and #816 are retired. Historical notes
below retain their evidence; their former blanket gates are superseded by
[release-gates.md](release-gates.md).

Feature backlog is not a blanket release checklist. Current publication admission
and the disposition of historical gates are in [release-gates.md](release-gates.md).
Official coding CLI binaries are the integration targets; a Codex fork is not
a release prerequisite.

Reviewed 2026-11-19 against the implementation, qualification receipts and GitHub
issue states. GitHub issues track implementation and remaining acceptance work.
The #318 and #630 tracker dispositions below were reconciled on 2026-11-23;
historical qualification dates and limits remain attached to their own evidence.
The programmability/observability review (events, CLI, program status, API
discovery) is recorded in [architecture-review-2026-12.md](architecture-review-2026-12.md).



## Trackpad scrolling

- [ ] **Scroll the selected window with two fingers** under
  [#661](https://github.com/jordanhubbard/webmux/issues/661). On a gesture-capable
  trackpad, two-finger scrolling with no modifiers applies to the selected
  window. Holding **Shift** while two-finger scrolling pans the entire 2D grid.
  A gesture must scroll its intended target without also scrolling the other.

The [terminal and desktop implementation checkpoint](validation/trackpad-scroll-2026-11-22/README.md)
passes automated browser wheel, mouse, tmux and keyboard-broadcast isolation
controls, plus selected VNC/RDP protocol-input isolation and Shift grid panning. Physical trackpad and remaining platform/surface acceptance are still
open. The [browser pane follow-up](validation/browser-wheel-2026-11-23/README.md)
qualifies Shift ownership across the browser portal and ordinary vertical and
horizontal scrolling through native Chromium. A
[published v1.9.16 macOS test](https://github.com/jordanhubbard/webmux/issues/661#issuecomment-7666651498)
verified that browser-generated wheel input scrolled a live Claude terminal's
output without sending command-history keys or moving the adjacent pane. Shift
input panned the grid on both axes and left both panes fixed.

## Automatic session coordination and network discovery

Owner requirement added 2026-11-21. These are planned capabilities; the current
inventory, terminal messaging and optional integrations do not establish them.
Every session running under WebMux should participate in coordination without
per-session opt-in, including agents independently started on different WebMux
nodes. WebMux should discover other WebMux nodes on the local network through
mDNS/DNS-SD rather than requiring their addresses to be entered individually.



Ordered implementation and acceptance:

- [ ] **Converge project coordination with MAC** under
  [#664](https://github.com/jordanhubbard/webmux/issues/664). Bind source roadmap
  items and revisions to canonical MAC projects, tasks, attempts, leases and
  WebMux sessions. Show local and remote activity, duplicate/conflicting scopes
  and priority/dependency reasons through the same authority. Deliver read-only
  visibility, interactive participant admission, authority-side scope/priority
  gates and project-native review/publication integration in that order. Qualify
  real agents and a human view across three hosts, including stale/offline
  participants and lost-lease publication refusal. Preserve conversations and
  lifecycle owners; do not create another independently editable backlog.
- [ ] **Discover network nodes** under
  [#631](https://github.com/jordanhubbard/webmux/issues/631). Advertise and browse
  WebMux services through mDNS/DNS-SD, reconcile discovered and configured peers
  by verified node identity, and handle address changes, multiple interfaces,
  duplicate names and departing nodes. Provide server-wide policy controls and
  a manual-peer fallback when multicast is unavailable. Discovering a node does
  not authorize it: retain authenticated enrollment and expose no credentials
  in advertisements. This is separate from known `.local` hostname resolution
  completed under #208.
- [ ] **Coordinate sessions automatically** under
  [#664](https://github.com/jordanhubbard/webmux/issues/664), retaining the
  historical requirements from closed [#630](https://github.com/jordanhubbard/webmux/issues/630). Provision agent
  awareness and an agent-facing coordination interface for ordinary and managed
  sessions across authorized nodes, without special launch forms or manual
  session setup. Support project/peer discovery, task/branch/file ownership,
  overlap notifications, acknowledged handoffs and shared heavy-worker
  reservations. Preserve server/account/session identity and use verified
  repository identity or explicit mappings across worktrees and hosts. Keep
  coordination active without an open browser, retain state through reconnects
  and restart, and distinguish message admission, delivery, acknowledgment and
  completion. Do not inject unsolicited text into arbitrary terminal prompts.
- [ ] **Qualify the complete workflow** under #664/#631 with independently
  started real agents on two real WebMux hosts: discover nodes, authenticate
  enrollment, discover project peers without per-session opt-in, detect an
  overlapping claim, acknowledge a handoff and honor a shared worker reservation.
  Cover ordinary and managed sessions, restart/reconnect, stale identities,
  unrelated projects, foreign accounts, untrusted advertisements, unavailable
  multicast/peers and duplicate or uncertain delivery. Publish supported
  boundaries and evidence before marking either requirement complete.

The [architecture decision](coordination-architecture.md) includes source-bound
native provider-interface comparison and lifecycle-preservation rules. Architecture
comparison is complete within its original scope; MAC convergence,
managed/existing-agent onboarding and full workflow acceptance remain open. The
[node discovery implementation checkpoint](network-discovery.md) adds a server-owned DNS-SD candidate browser and server-management visibility. It keeps
announcements untrusted and retains manual enrollment. Authenticated HTTPS node/
account identity and address migration now have a native macOS/Linux component
result; complete discovered two-host acceptance and automatic coordination remain
open; this checkpoint does not complete any of the requirements above. A
[native Linux x86_64/ARM64 application follow-up](validation/discovery-linux-x64-arm64-2026-11-27/README.md)
now passes protected browser enrollment, port migration, controller restart,
departure/rejoin, disabled-discovery fallback and changed-node refusal within its
recorded IPv4 fixture scope. The
[explicit IPv6 endpoint follow-up](validation/discovery-ipv6-linux-2026-11-28/README.md)
fixes advertisements for concrete Linux listener bindings and passes the same
protected application lifecycle and changed-identity refusal for native IPv6
endpoints on a dual-stack LAN, with default IPv4 regression coverage. Later
native tests covered IPv6-only Linux discovery and enrollment, duplicate
link-local addresses on isolated interfaces, and installed Windows AMD64 viewer
reconnect over IPv4 and IPv6. The [current discovery evidence](network-discovery.md#validation-and-remaining-acceptance)
adds IPv6 enrollment and port migration with the installed Developer ID-signed
macOS app and the public Windows AMD64 and ARM64 MSIs on separate LAN hosts.
The [Windows ARM64 installed-service test](https://github.com/jordanhubbard/webmux/issues/631#issuecomment-7681064951)
verified discovery, pinned enrollment, and authenticated inventory after
a service restart moved the HTTPS port. Managed-agent qualification remains open. A
[manual-peer fallback follow-up](validation/manual-discovery-fallback-2026-11-28/README.md)
passes explicit HTTPS configuration and retained identity through both controller
and receiver restarts with native IPv4/IPv6 discovery initialization failures,
including independent zero-UDP-socket checks. This is an absent-interface failure
on a working LAN; isolated-network and complete workflow acceptance remain open. The
[duplicate-host follow-up](validation/duplicate-host-discovery-2026-11-28/README.md)
qualifies distinct untrusted receiver instances sharing one hostname, explicit
primary-only enrollment and independent stale-duplicate expiry on native Linux
IPv4/IPv6. A later [forged-announcement control](validation/discovery-spoofed-announcement-631-2026-12-05/)
verified that a discovered endpoint claiming an enrolled identity received no
credentials when its TLS key failed verification. The
[built-in coordination checkpoint](session-coordination.md) adds a durable
node-local ledger and scoped ordinary-session CLI. Real-agent onboarding,
managed/SSH interfaces and cross-node coordination still require implementation
and acceptance. The native MCP extension now attaches startup guidance through
qualified ordinary Codex/Claude aliases; [single-host native startup evidence](validation/agent-coordination-2026-11-21/README.md)
does not complete the cross-host or managed-agent workflow. The
[authorized peer-context extension](session-coordination.md#authorized-peer-discovery)
now has native macOS/Linux background project-discovery and revocation evidence.
The [durable inbox and claim extensions](session-coordination.md#durable-messages-across-nodes)
add separate message permissions, explicit receipts, cross-node advisory conflicts
and stable overlap events, with ordinary PTY protocol qualification. The [shared reservation extension](session-coordination.md#shared-heavy-worker-reservations)
adds single-node authority and explicit remote permissions. A
[two-host native Claude workflow](validation/coordination-native-pair-2026-11-22/README.md)
now proves discovery, overlap/busy behavior, acknowledged handoff and an actual
guarded fixture job on configured macOS/Linux nodes with explicit scoped-tool
permissions. A [later physical macOS/Linux pair](https://github.com/jordanhubbard/webmux/pull/1176#issuecomment-7567323942)
used mutual DNS-SD discovery and authenticated enrollment to qualify that
ordinary-agent workflow with stock Claude Code. The
[Claude Code 2.1.341 follow-up](https://github.com/jordanhubbard/webmux/pull/1416#issuecomment-7666528823)
also verified completed handoff receipts and an active reservation across a
controlled controller restart. In a
[separate abrupt receiver restart](https://github.com/jordanhubbard/webmux/issues/664#issuecomment-7666869534),
the same live reviewer renewed the recovered reservation after a verified
project session reconnected to the receiver. Renewal was refused while that
project session was unavailable. A request naming the exited verifier returned
`peer-unavailable` after the sender refreshed membership. Managed and existing-agent
onboarding, native agent loss during active work, and MAC authority acceptance
remain open.

The [SSH project-context extension](validation/coordination-ssh-project-2026-11-22/README.md)
now verifies ordinary SSH/mosh repository context through the authenticated
execution-host RPC, with destination/run revalidation and expiring observations.
Native macOS-to-Linux production RPC qualification passes. Remote agent access
and managed-provider onboarding remain open; verified project context does not
establish those capabilities.

MAC convergence retains its own ordered prerequisites:
[#673](https://github.com/jordanhubbard/webmux/issues/673) authority/identity
boundary → [#674](https://github.com/jordanhubbard/webmux/issues/674) shared
human/agent observation → [#675](https://github.com/jordanhubbard/webmux/issues/675)
interactive participation → [#676](https://github.com/jordanhubbard/webmux/issues/676)
scope/roadmap admission → [#677](https://github.com/jordanhubbard/webmux/issues/677)
review/publication → [#678](https://github.com/jordanhubbard/webmux/issues/678)
three-host acceptance. These issues remain open; this sequence does not dispatch
parallel fleet work.

The [MAC observation checkpoint](mac-project-view.md) adds account/repository
scoping, shared browser/MCP reads, retained session incarnations and explicit
committed source-roadmap snapshots. Native reads through both consumers have
been qualified against a private, explicitly selected fleet-root test context.
That context is not live WebMux project enrollment. Positive native worker/session
links, canonical local/remote machine classification, source-item/task mappings,
authoritative conflict/order outcomes and three-host participation remain
unverified. Task inventory and source text grant no execution or publication
authority. The corresponding [source-bound receipts](validation/mac-project-view-2026-11-22/README.md)
retain controlled tests separately from native evidence.
The [canonical MAC registration reader](validation/mac-registration-2026-11-27/README.md)
adds the supported project-record boundary for #673, with controlled refusal
checks and actual loopback reads on Darwin ARM64, including read/generic-write
refusal and revocation controls with a temporary read-only client. It does not
enroll WebMux, verify the repository relation or complete a least-privilege audit,
shared human/agent observation or the later authority stages.

The [private SSH channel checkpoint](validation/coordination-ssh-channel-2026-11-22/README.md)
adds automatic scoped startup through an authenticated private socket forward.
Native ordinary SSH shell/CLI startup, first-use trust, same-provider reconnect,
refused forwarding and owned-master shutdown pass between macOS and Linux.
The [native SSH agent checkpoint](validation/coordination-ssh-agent-2026-11-22/README.md)
adds independently audited real Claude view/work calls through the ordinary SSH
alias under an explicit two-tool native approval profile. A
[persistent native SSH reconnect](validation/coordination-ssh-native-reconnect-2026-11-22/README.md)
now preserves the actual Claude/MCP processes and conversation across planned
reconnect, stops the old master and verifies new scoped calls. The
[corrected-stack reconnect result](validation/coordination-ssh-reconnect-integration-2026-11-22/README.md)
adds completed-turn process evidence and stale project-cache regression controls. A
[production controller restart](validation/coordination-controller-restart-2026-11-22/README.md)
also retains the same native processes, task, claim ID/expiry and history epoch;
the native agent releases its retained claim after startup restore. The
[corrected-stack restart result](validation/coordination-controller-restart-integration-2026-11-22/README.md)
extends that evidence through completion of the post-restart turn. Broader coding-agent
adoption, managed/password/Mosh/Windows paths and the complete
restart/durable-work lifecycle remain open under #664 (historical #630); this does not complete a
roadmap checkbox.

## Current reliability work

The [Make workflow acceptance reconciliation](validation/make-target-acceptance-2026-11-28/README.md)
completes the scoped #762 configuration/delegation audit with current controls and
retained native evidence. Platform, installed-service and broader roadmap
requirements remain open at their recorded boundaries.

The [2026-11-26 Make target and roadmap audit](validation/make-target-audit-2026-11-26.md)
tracks #762's source build/install/lifecycle qualification and #763's browser
storage correction. At source `2cc3a26d`, private native macOS service and
combined installer checks pass, as do saved-cookie restart and the complete
unmodified GUI `make test`: 500 frontend, 297 helpers and 1,418 E2E passes, with
22 existing opt-in/platform skips. #769 fixes screenshot-resize input mapping;
#770 diagnoses and corrects the private GUI qualifier's launchd resource role,
with original tests and deadlines unchanged. Source prevention entered main through
PR #766 and the published v1.4.6 release. At `169dc3da`, native Linux ARM64 strict Snap storage/shutdown
qualification also passes the browser race package and ten original UI tests;
#771 adds verified process exit waits before removing temporary files. #764's
macOS cookie investigation and #765's frontend timing qualification are complete.
Other native-platform acceptance and the recovery/coordination requirements
below remain open. These checks do not complete the roadmap or release.
Release-control follow-ups #767/#768 add retained preparation failure state and
exact-main CI admission before tagging. Their isolated controls are now backed by
[published v1.4.6](https://github.com/jordanhubbard/webmux/releases/tag/v1.4.6):
release main `7f51cea9` passed exact-source CI, packaging and native Windows ARM64
before publication; all 28 asset files and 14 payload checksums were verified.
Homebrew #777 and its final main `15d035a0` also passed their applicable gates.
This release does not complete the open roadmap requirements.

The [native creation toolchain qualification](validation/native-create-toolchain-2026-11-27/README.md)
under #780 reproduces the unsupported Node-major refusal on Linux x64/ARM64 and
passes the unchanged owner/dependency fixture with qualified Node 24. Both native
package race/vet checks pass. Direct Go commands need Make's qualified runtime
and writable cache selection; this does not complete authenticated recovery
or native-creation acceptance under #438/#523.

The [Linux native owner configuration investigation](validation/linux-native-owner-config-2026-11-27/README.md)
adds an authenticated native Codex 0.169.0 headless exact-conversation baseline.
It also reproduces #787: the qualified native manager changes a disposable owner
configuration before its custom launch wrapper, including with an empty profile
and disabled hooks. Its default preservation control fails. A supported owner
configuration boundary remains required before authenticated manager-owned
creation/helper-loss/recovery acceptance under #523/#438; neither the headless
baseline nor successful defect reproduction completes that requirement.

**Retained recovery priority: the original [#318](https://github.com/jordanhubbard/webmux/issues/318)
requirements and the remaining acceptance below.** The tracker records #318 as
closed on 2026-11-20. Its earlier [#322](https://github.com/jordanhubbard/webmux/pull/322)
integration was an owner-approved fix-forward handoff; neither that merge nor
tracker closure supplies the missing native acceptance evidence. Do not treat
the closed issue as dispatchable work or reopen it from this document alone.
Continue its explicit remaining requirements through the active scoped
follow-ups, including [#438](https://github.com/jordanhubbard/webmux/issues/438),
[#523](https://github.com/jordanhubbard/webmux/issues/523),
[#538](https://github.com/jordanhubbard/webmux/issues/538) and
[#603](https://github.com/jordanhubbard/webmux/issues/603), retaining their
individual lifecycle/platform/policy limits. Recovery acceptance was recorded
as the first reliability priority; the closed tracker state does not establish
that the remaining requirements have passed or remove them from this roadmap.

### Integrated implementation and remaining qualification



Each later main revision still needs its own applicable checks and package
reconciliation. [#429](https://github.com/jordanhubbard/webmux/issues/429) retains
the bounded runtime/build-input review and final-source reconciliation; its
generic matcher limitations remain. The [source bindings and scope](validation/roadmap-integration-2026-11-17/README.md)
preserve the separate #318, #438 and #246 acceptance gaps. Integration does not
complete those items or the overall roadmap and does not cut a release.

The integrated fixture follow-ups #535, #524 and #525 and USB follow-ups #505
and #459 have completed their scoped acceptance audits and are closed. Their
[acceptance reconciliation](validation/scoped-acceptance-2026-11-19/README.md)
binds the original failures, controls and native results to the relevant current
sources. This does not qualify the whole current main revision or the release;
the changed-source private Windows VT timeout under #536 remains unresolved. A
separate [scheduler-trace diagnostic](validation/vt-scheduler-clock-2026-11-19/README.md)
retains the failure and exposes a decoded-trace clock discrepancy against its
embedded monotonic/wall snapshots. Clock interpretation and the deadline cause
remain open; no runtime or test-budget workaround is applied.

The [native-platform follow-up audit](validation/native-platform-acceptance-2026-11-19/README.md)
also completes #543's Windows connected-shell fixture, #466's regular-file
inventory admission and #517's frozen Ubuntu qualification-image libc minimum.
Their broader recovery, vulnerability/license and deployment boundaries remain.

The [relay provisioning audit](validation/relay-provisioning-acceptance-2026-11-19/README.md)
reconciles #545/#546 timeout evidence and #549 signed HTTPS fixture provisioning
with the retained full native relay and Linux APT controls. #550's changed cache
helper now has complete guest qualification, including all 20 direct cycles and
WebMux-over-SSH. The [held-counter correction](validation/usb-held-counter-2026-11-19/README.md)
under #615 independently reproduces and repairs a counter gap for native replies
queued before the test hold. The complete six-control candidate succeeds, with
the legacy counter failing its specific causal control and the corrected count
matching the actual queue. All source pins, original I/O/admissions/deadlines
remain intact. The earlier uninstrumented timeout retains its failed outcome;
its exact interleaving was not recorded. Local guest execution uses no hosted
identity. Broader physical-device and release acceptance remain separate.

The [Mosh control-channel audit](validation/mosh-acceptance-2026-11-19/README.md)
completes #468 automatic launch/acknowledgement and #561 provisioning-evidence
acceptance. Twenty source-bound native samples and current protocol/ownership
controls pass. Historical provisioning and cleanup failures retain their original
outcomes; broader external-provider and physical-device #110 acceptance stays open.

The [current small-screen native audit](validation/browser-mobile-current-2026-11-19/README.md)
completes #454 with all four original browser regressions plus page-text typing
and pane-layout controls. Portrait, landscape and reduced-height views pass on
native macOS/Chrome; physical mobile keyboard, Safari, assistive and external
provider/device #110 qualification remain open.

Windows private browser cleanup #473 also has completed
[native acceptance](validation/browser-process-exit-2026-11-18/README.md#integrated-acceptance--2026-11-19):
verified owned-child exit precedes one-shot private-file removal. Original
cleanup and trace-helper failures remain retained; broader navigation #282 and
recovery/release acceptance remain open.

Federated renderer capability forwarding #484 has completed its
[native acceptance audit](validation/federation-profile-acceptance-2026-11-19/README.md),
including credential/query isolation and a profile-requiring original ConPTY
owner. The separate #478 qualification follow-up is now closed after the
[native visibility-oracle audit](validation/federation-lifecycle-2026-11-18/README.md#integrated-acceptance--2026-11-19).
That audit preserves uncertainty about the geometry-free historical occurrence;
broader recovery and release acceptance remain open.





The separate [native controller-reconstruction qualification](validation/native-recovery-controller-crash-2026-11-19/README.md)
completes #617: actual SIGKILL after the original request is banked but before
native dispatch, after environment handoff but before confirmation, and after
consumption. Both loss cycles recover the same original conversation/request and
retained log; pending duplicates stay pending and consumed replay stays read-only.
This scoped macOS acceptance does not complete #318/#438 or release qualification.

The [observer integration audit](validation/observer-acceptance-2026-11-19/README.md)
verifies integrated bounded diagnostics and reproduced signal-I/O/notification
repairs. Both retained native architectures and fresh local ARM64 controls pass.
#533 remains open because the exact original stderr-less exit cause is unproven;
authenticated Linux coding/recovery remains open under #523.

### Recover active work after interruption

[#318](https://github.com/jordanhubbard/webmux/issues/318) adds session-state
recovery to the active reliability scope. After a host reboot, server update,
restart or crash, WebMux should help the user continue the work they were doing,
beyond reopening windows at their last SSH/mosh or managed-agent connection.

With session logging enabled, retain the pre-interruption transcript and record
reliable last-command, execution-host, working-directory and agent-session
metadata. Reattach surviving processes first. For lost coding CLI processes
(Codex, Claude Code, OpenCode, Cursor `agent` and other popular tools), use
version-qualified native resume mechanisms and their original session IDs/state.
Where supported, offer the previous WebMux log as additional recovery context;
a terminal transcript is not a replacement for a CLI's native session format.

Show the proposed recovery and its evidence, preserve ownership and lifecycle
boundaries, avoid duplicate jobs, and require deliberate approval for arbitrary
command replay or external transcript handoff. Handle disabled, missing, rotated
or partial logs and unavailable hosts with clear fallback choices. Acceptance
requires real restart/update/crash and host-reboot recovery, plus native coding
CLI resume evidence; reopening a window or replaying its scrollback is not
proof of restored agent state. The implementation is available for fix-forward;
full qualification remains open.

Current evidence and limits:

| Area | Progress |
| --- | --- |
| Recovery metadata and controls | Implemented: owner-scoped durable activity/native-session evidence, retained history, recovery previews, explicit replay/context consent, survivor checks and durable duplicate/uncertain-request handling. |
| Named native CLIs | Real exact-conversation continuation passed for qualified Codex, Claude Code, Cursor agent and OpenCode versions, with fresh remembered-marker responses and original project/configuration checks. In-process conversation switches are followed for Codex (direct process), Claude (scoped hooks) and Cursor (open chat store); OpenCode 1.19.5 exposes no selection to observe, so its recovery stays an explicit choice ([anomalyco/opencode#54329](https://github.com/anomalyco/opencode/issues/54329)). This does not qualify every invocation or platform. |
| Ordinary local/SSH/mosh lifecycle | Real controller restart/update/SIGKILL and disposable guest reboot checks passed, including retained history and no duplicate execution. |
| Native Windows Codex executable upgrade | Private user-run AMD64/Codex 0.153.0 active tool survives main8f-to-5fad controller replacement with unchanged process identities; public original-conversation Resume after provider loss, fresh filesystem restrictions, retained prefixes and durable duplicate/sibling controls pass ([qualification](validation/windows-functional-upgrade-2026-11-18/README.md)). Local Stop/hide now passes scoped [native application qualification](validation/windows-local-stop-2026-11-18/README.md) and is integrated through #568; #541 retains its remaining acceptance audit. Legacy default-shell/network limitations (#538), installed-package upgrades and authenticated ARM64 remain open. |
| Linux native Codex startup inspection | AMD64/ARM64 kernel controls and twelve disposable native startup cases pass with the #533 signal-pair repair: no panic/forced cleanup, unchanged policy snapshots and retained network/process denials ([qualification](validation/codex-observer-signal-2026-11-18/README.md)). This does not qualify authenticated Linux coding/conversation recovery under #523. The startup inspection implementation is integrated through #568. |
| Native Codex project trust | Implemented and qualified through actual Go/Chrome/native Codex: typed pre-launch refusal, durable owner-scoped selection, manual native trust review with unchanged intended policy, deliberate frozen retry, and uncertainty after a discarded public retry response. Ordinary duplicates/status refresh do not re-observe the account or launch automatically; changed selections fail before topology allocation ([qualification](validation/codex-project-trust-2026-11-18/README.md)). #529 implementation is integrated through #568. Initial creation-response loss has separate [native qualification](validation/codex-initial-response-loss-2026-11-18/README.md): never-received request, lost actual native/public response, frozen original continuation, no-observer/no-POST duplicates, controller reconstruction and subsequent exact-conversation recovery. #530 implementation is integrated through #568. |



Retained recovery acceptance from #318, in order (tracker issue closed):



[#320](https://github.com/jordanhubbard/webmux/issues/320) is closed through
[#381](https://github.com/jordanhubbard/webmux/pull/381). Real Linux ARM64 and
hosted AMD64 controls reproduce the legacy guacd initial-size registration race;
the verified guacd 1.6.0 build passes the same ordering control, ordinary and
stalled-previous-viewer reconnects, real pixels and keyboard delivery. Bounded
connection/frame/process receipts retain raw pixels and codec evidence. The
Windows resize observer also passed twenty repeated real measurement controls,
including a negative case that cannot invent the requested size. All seventeen
expected PR-head outcomes passed; exact-main CI and Packaging passed at
`232dbdce8b18698e0363a3fd288896e1fd33b8a1` before subsequent work.
The USB-forwarding CLI's real SSH delayed/hung/failed cleanup controls and
[#338](https://github.com/jordanhubbard/webmux/pull/338)'s peer-policy separation
remain separate evidence. These reproduced fixes do not establish the cause of
every historical disconnect. See [RDP scope and setup](rdp-proxy.md).

[#324](https://github.com/jordanhubbard/webmux/issues/324) separates fake-manager
preparation from the production service-query deadline. A shared executable
keeps private state for each case and must complete its readiness invocation
before the checker runs. Controls retain the stable-PID/exited-job assertions
and prove that slow or failed manager queries still fail. Production launchd
commands and deadlines are unchanged; real private launchd replacement remains
part of qualification.

The shared Node fake's per-query interpreter startup reached the unchanged
one-second query deadline in hosted CI, reopening #324. The prepared native fake
passed all seventeen affected controls and all 253 helper tests at default
concurrency on the Mac qualifier. Hosted helper checks subsequently passed, and
the fix entered main through #568. #324 is closed; blocked-Node, cold-start,
failed-query and hung-query controls retain the production boundaries
([qualification](validation/launchd-native-fixture-2026-11-18/README.md)).
The Linux hosted suite explicitly skips its separate native macOS launchd service
case; a fixture pass does not establish native service or #318 acceptance.

### Windows packaging reliability

[#236](https://github.com/jordanhubbard/webmux/issues/236) and
[#274](https://github.com/jordanhubbard/webmux/issues/274) are addressed by
[#336](https://github.com/jordanhubbard/webmux/pull/336): bounded MSI/download
processes, complete-smoke deadlines, stalled-process-tree controls and retained
phase/installer/service diagnostics. See [packaging](packaging.md#windows-msi-smoke-deadlines-and-diagnostics).
The observed stalls are not established product regressions. Native Windows
coding-session recovery in #318 remains separate and unqualified.

### Windows screen restoration

[#355](https://github.com/jordanhubbard/webmux/issues/355) and
[#427](https://github.com/jordanhubbard/webmux/issues/427) meet the scoped screen
mirror and independent underline/extended-state requirements. The bounded
mirror preserves visible and future terminal state independently of the output
tail. Explicit v1/v2 capability negotiation and one-use snapshot metadata refuse
unsupported states or older incompatible viewers while the same job continues.

The [historical acceptance record](validation/windows-screen-acceptance-2026-11-19/README.md)
verifies original source005 AMD64 and ARM64 native uploads: 28 actual ConPTY
captures and 1,381 initial/continued/recaptured comparisons per architecture.
Each upload has 259 bare-xterm comparisons and 1,122 production-hyperlink-reference
comparisons; neither reference uses the snapshot adapter. ARM64 capture is
native, but its browser is AMD64 under emulation. Ordinary server tests' native
lifecycle skips remain separate from dedicated capture passes.

The screen, filter, owner, retained VT/ultraviolet, renderer and dependency sources
are unchanged at audited main9c6a549. Current component race and provenance gates
pass. The original source005's ten hosted workflows passed; this audit did not
dispatch hosted jobs or qualify the entire current application on Windows.

[#458](https://github.com/jordanhubbard/webmux/issues/458) also meets its scoped
aggregate-budget requirement: all ten full non-race VT repetitions and original
assertions remain intact, with per-test JSON and always-retained artifacts.
The final native suite took 291.4 seconds within the ten-minute allowance.
Both original four-minute failures remain retained as failures. The earlier
runtime corruption (#450) and private Ice Lake timeout (#536) remain unresolved.

Historical milestones remain in the [no-wrap](validation/xterm-nowrap-2026-11-17/README.md),
[hyperlink](validation/screen-links-2026-11-17/README.md), and
[underline](validation/xterm-underline-2026-11-17/README.md) records. The specific
dependency advisory under #429 is closed. Broader native coding-session recovery
and release acceptance remain under #318 and their existing follow-up issues.
Unsupported display features remain explicit attachment refusals.

## Runtime compatibility implementation

[#277](https://github.com/jordanhubbard/webmux/issues/277) is closed: bounded
[server compatibility and self-reported build metadata](server-info.md),
preserving existing authentication, federation and provider boundaries, has
been implemented.

## Connected WebMux servers: v1.4.0

[#238](https://github.com/jordanhubbard/webmux/issues/238) tracks the owner-approved
multi-host architecture through release and distribution. The implementation
merged in [#239](https://github.com/jordanhubbard/webmux/pull/239), and
[v1.4.0](https://github.com/jordanhubbard/webmux/releases/tag/v1.4.0) is published
from `98b92e84c29d8ba85674026ef5b50f7c5c5927a4`. Exact-source
[CI](https://github.com/jordanhubbard/webmux/actions/runs/41245370881) and
[packaging](https://github.com/jordanhubbard/webmux/actions/runs/41245370869)
passed before publication. The issue retains the final publication, artifact
and Homebrew verification record.

Each host runs WebMux and owns its local terminals. A configured, authenticated
server directory supplies a local view, a selected-server view and an all-server
view, plus session-targeted agent messages. WebMux supplies built-in
coordination. See [the server contract and setup](server-federation.md).

Implementation and acceptance:

- Peer origins and per-owner incoming grants, with server-held credentials and
  revocation checks.
- Compact server selection, labeled remote terminals, viewer-only hide/reconnect,
  explicit provider restart and independent unavailable-server warnings.
- Cross-host terminal messages with queue-admission semantics and source audit
  records; no claim of agent processing or task completion.
- Native two-server and real browser coverage, ownership/security checks,
  regression gates and a reviewed implementation PR.
- Consistent v1.4.0 release metadata, exact-commit CI and all four native
  packaging targets, followed by publication of 28 artifact/checksum files.
  GitHub-stored digests matched the qualified artifacts at publication.

[#240](https://github.com/jordanhubbard/webmux/issues/240) resolved the newly
published lint-dependency advisory through compatible minimatch/brace-expansion
updates. The dependency-audit gate remains enabled and passed for this release.

## Integration and feature follow-ups




- [#264](https://github.com/jordanhubbard/webmux/issues/264): the [strict source
  coverage gate](typescript.md) and builds now use native TypeScript7 while ESLint
  uses its supported TypeScript6 compatibility API. The [completed compiler
  qualification](validation/typescript-native-948-2026-12-04/completed-admission.json)
  binds strict source/refusal controls, all five native compiler artifacts,
  complete Make and exact-main hosted checks. Broader component/license/deployment
  provenance under #91/#948 and full release acceptance under #816 remain open.

- [#275](https://github.com/jordanhubbard/webmux/issues/275): source-backed
  [native bridge integration research](native-bridge-integration.md) for Codex iOS
  is complete and the research issue is closed. Connector implementation, scoped
  authorization choices and physical cross-project acceptance remain separate,
  unqualified work.

- [#110](https://github.com/jordanhubbard/webmux/issues/110): browser companion
  mobile/accessibility work and real-provider/SSH-terminal
  authentication qualification remain open. Opt-in saved profiles and exclusive
  viewer control are implemented in [#401](https://github.com/jordanhubbard/webmux/pull/401);
  see the [profile and lease scope](browser-companion.md). File controls are implemented.
  An on-demand [remote-page text view](browser-companion.md#read-remote-page-text)
  exposes Chromium accessibility names and roles. Explicit Focus/Activate
  controls now support bounded DOM interaction with native stale-reference,
  identity and once-only dispatch controls under [#419](https://github.com/jordanhubbard/webmux/issues/419).
  Broader DOM/iframe, mobile and assistive-technology acceptance remain open.
  Linux E2E startup now preflights the separately selected companion with its
  sandbox enabled before fixture allocation ([#784](https://github.com/jordanhubbard/webmux/issues/784));
  [native A/B controls](validation/browser-preflight-2026-11-27/README.md) distinguish
  host sandbox refusal from driver readiness. Full application assertions and
  the broader native/mobile qualification scope remain unchanged.
  Automatic launch for new Mosh shells is implemented under
  [#468](https://github.com/jordanhubbard/webmux/issues/468), using the existing
  authenticated host control channel with sealed, expiring requests and durable
  acknowledgement. Real macOS loopback SSH/Mosh/PTY/browser callback controls
  pass with logging off; Linux hosted qualification remains required. See the
  [qualified source and scope](validation/mosh-browser-2026-11-18/README.md).
  Packaged Chromium file visibility and a real SSH worker transfer have separate
  [qualification evidence](browser-companion.md#packaged-chromium-file-visibility-2026-11-16).
- [#120](https://github.com/jordanhubbard/webmux/issues/120): opt-in USB forwarding
  for general USB devices, including robots and USB security keys. A simple
  simulated device is sufficient for device acceptance; the existing Linux
  USB/IP mass-storage gadget exercises enumeration, exact reads/writes, detach,
  interruption and cleanup. Physical hardware, iPhone and Xcode are not required.
  Owner-scoped browser lease status and Stop controls are implemented under
  [#485](https://github.com/jordanhubbard/webmux/issues/485), with one-use helper
  pairing, durable stop requests and separate confirmed/uncertain cleanup states.
  [#120 is closed](https://github.com/jordanhubbard/webmux/issues/120#issuecomment-7020339498):
  main `84a331a8aa0848a247543b6c3abb7b8b23c1a871` completed the simulated-device,
  actual CLI/SSH stream-isolation and browser status/control acceptance with
  successful post-merge CI, packaging and Windows ARM64 qualification. This is
  evidence for that source and scope; later candidates retain their own
  regression and release gates, and other peripherals/backends/OS pairs require
  separate qualification.

## External distribution and qualification

- [#91](https://github.com/jordanhubbard/webmux/issues/91): WiX migration review,
  deployment-specific component inventories. A [read-only collector](native-components.md)
  records native tool identities and a selected Linux guacd process's loaded
  plugins/libraries, with exact Debian package versions and copyright evidence.
  It is qualified separately on macOS tools and a private Linux ARM64 proxy;
  deployment-specific security/license review remains open. The browser library now uses a
  reproducible local package from verified Apache Guacamole 1.6.0 sources, with
  license/notices and source/package digests retained in native bundles
  ([provenance](../webmux/vendor/guacamole-common-js/README.md)).
- [#63](https://github.com/jordanhubbard/webmux/issues/63),
  [#65](https://github.com/jordanhubbard/webmux/issues/65), and
  [#152](https://github.com/jordanhubbard/webmux/issues/152): Windows signing,
  WinGet publication and macOS Developer ID notarization. The [WinGet
  submission workflow](winget.md) binds inspected MSI identities to release
  digests; upstream acceptance remains separate.
- [#186](https://github.com/jordanhubbard/webmux/issues/186) is closed: its five
  named hosted runs were verified completed successfully on 2026-11-12, covering
  exact-v1.3.23 CI/packaging/publication and formula-update CI/packaging. The
  [issue evidence](https://github.com/jordanhubbard/webmux/issues/186#issuecomment-6841784248)
  records the commits and runs; it does not qualify current source or #318.

External credentials, hardware and native-target evidence remain distinct from
local implementation tests. Existing dependency/contributor PRs need their own
review and checks; they are not folded into #238 automatically.

## Built-in coordination default

WebMux is the sole coordination provider. Its built-in ledger and scoped agent
interfaces are described in [session coordination](session-coordination.md).
Saved unsupported preferences migrate to WebMux; they cannot enable an external
coordinator through settings. Historical integration notes and exact source
receipts remain in Git tag `archive/pre-coordinator-removal-20261130`.

## Historical v1.4.1 distribution

[v1.4.1](https://github.com/jordanhubbard/webmux/releases/tag/v1.4.1) is published
from `0ebdfa0379825873c0be0bf6932879e1d96fc77b`. Exact-source
[CI](https://github.com/jordanhubbard/webmux/actions/runs/41326686398) and
[packaging](https://github.com/jordanhubbard/webmux/actions/runs/41326686382)
passed before publication; all 28 native asset/checksum files were verified.
The stable formula update uses the published source archive and does not move
the release tag to incorporate its necessarily post-publication checksum.

[#251](https://github.com/jordanhubbard/webmux/issues/251), implemented in
[#252](https://github.com/jordanhubbard/webmux/pull/252), permits explicitly
selected temporary fleet runners for trusted release checks. The actual
macOS version is recorded; public pull-request jobs keep hosted runners.
See [temporary runner operation](ci-runners.md).

[#253](https://github.com/jordanhubbard/webmux/issues/253) reproduced duplicate
DECRQM replies from two viewers corrupting tmux 3.8 shell input. Viewers now
consume these queries in the parser, extending the existing query policy without
filtering ordinary input bytes. The actual tmux 3.8 two-viewer browser workflow
passes, as do deterministic split-query/broadcast controls with real PTY
keyboard/paste receipts and existing mouse lifecycle checks. See the
[evidence and scope](browser-companion.md#acceptance); real identity-provider
qualification remains under #110.




Ordinary-local Windows Stop/Hide is composed under #541, including a
[preparation-save error-state repair](validation/windows-local-preparation-save-2026-11-19/README.md).
Native application startup work under
[#543](https://github.com/jordanhubbard/webmux/issues/543) includes bounded
phase/error diagnostics and a mandatory fresh-shell/confirmed-Stop browser gate.
The [original preparation and limits](validation/windows-provider-startup-2026-11-19/README.md)
remain historical; later actual application gates pass on disposable hosted
AMD64 and ARM64 VMs, including both mandatory local-shell/Stop cases under #571.
These use the guarded SYSTEM fixture and do not establish authenticated user
coding recovery, installed-service upgrades or native ARM64 browser execution.
Browser-companion anchors and ConPTY captures remain separate evidence. Full
recovery under #318, applicable current-source checks and release acceptance stay
open.
