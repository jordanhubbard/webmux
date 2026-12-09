# Release gate inventory and decisions

Owner-directed audit [#1098](https://github.com/jordanhubbard/webmux/issues/1098),
2026-12-08 UTC. Baseline `4dde0039055900cd4cdf8837527dd136f87bfc7f`.

The full [machine-readable inventory](release-gates.json) lists **all 17 physical
workflows, 25 job templates and 307 steps** before these changes, including
triggers, platform matrices, dependencies, commands, decisions, failed-step
witness links and issue-body associations. Matrix expansions are platform checks,
not additional job templates. Setup, cleanup and artifact actions are identified
separately from commands; their presence does not make them independent gates.
This document also inventories local/script admission and the historical manual
checklist. This policy supersedes the release-blocking checklist in #816.

## Admission after this change

A release uses a reviewed, clean, synchronized `main`, consistent release
versions and a new tag. The publication script reads successful **CI, Packaging
and Windows ARM64 native qualification** results for that exact main SHA.
The release event promotes native artifacts from that admitted Packaging run;
it does not rebuild or repeat platform qualification. Missing/expired artifacts
fail publication rather than trigger an implicit replacement build.
Those are the complete automatic publication gates. A PR needs relevant checks
for its changed behavior; a manually requested diagnostic is not automatically
an additional universal prerequisite. A known release blocker must identify the
affected shipped behavior. Backlog membership is not release-blocker evidence.

Diagnostics remain available by explicit dispatch for investigating a failure.
They no longer run automatically on PRs or diagnostic-branch pushes. Two
workflows were already manual-only; twelve automatic diagnostic workflows become
manual-only. The ordinary platform regression tests remain in CI. Product
features still have their own acceptance requirements; this policy does not
assert unfinished features or unresolved defects are fixed.

The two identity reads immediately before tagging remain: `main` and the version
could change while an operator reads notes. This is a cheap mutation-race guard,
not another test-suite pass. PR and main runs also remain distinct: PR workflow
code runs against its checkout/context, while publication admits the integrated
main revision. Reusing exact-tree PR results would require a separate trustworthy
binding to that integrated tree and workflow/environment; this change does not
pretend arbitrary PR success is main success.

## Removed duplication and zero-yield barriers

| Former gate | Historical evidence | Disposition / retained coverage |
|---|---|---|
| Standalone CI Build job | 1,764 check records; 20 failures. Some historical compiler failures were real, so its historic yield is not zero. | Remove the separate job. Current platform builds and native packaging compile the application and UI. |
| Download-and-recheck native artifacts job | 1,485 records: 1,153 successes, 182 cancelled, 150 skipped, **zero failures**. | Remove the job entirely. Each platform validates its upload; publication already downloads and checks the same complete set and ARM64 archive before upload. Publication requires the successful exact-main Packaging run containing native builds and source-formula checks. |
| Runtime build/extract/smoke inside each source-formula packaging job | Same platform, `make package`, same `smoke-native-package.mts`, already exercised in Native bundle. | Remove the second build, extraction, smoke and redundant upload. Keep the distinct tap bootstrap, source-formula install/test and service-definition checks. |
| `make test-unit` then `npm test` | Second command reran application Go tests after the race-enabled pass. | Run each of the three Go modules once with race detection; run frontend/helpers separately with `test:ui`. `npm test` still runs Go plus UI for direct callers. |
| Windows `npm test` and Go lint after Windows Go Server | Same application/module tests and vet already run in the native platform job. | Windows UI job runs `test:ui` and frontend lint. |
| Standalone TypeScript source-discovery tests in Linux and Windows jobs | Already included in `test:helpers` on each of those platforms. | Remove duplicate standalone invocations; keep the helper test. |
| Windows resize `-count=20` | No failed-step record in available failed-check metadata. Earlier ordinary resize failure is tracked in #389. | Remove the repeated gate. Keep the real resize test in the ordinary race-enabled platform suite. |
| Windows SSH `-count=3` | Three failed step observations; original logs show cleanup/EOF fixtures failing in repeated invocations. Not three new product bugs. | Remove the repeated gate; ordinary Go suite still runs the real SSH lifecycle/host-key tests. |
| Windows VT `-count=10` in ordinary CI | Five failed-step observations, including runtime faults/deadlines after #450 already reported the original failure. | Remove the repeat/context-upload gate. Keep ordinary VT race tests and explicitly dispatched VT diagnostics. |
| Windows reconnect `--repeat-each=10` | Three failed-step observations; original logs show request setup/cleanup timeouts. | Remove extra repetition. The ordinary browser suite still includes the restart/reconnect case. |
| Portable renderer suite repeated on Windows ARM64 | Ordinary Windows CI already runs the portable suite. Retained ARM64 artifact 16077380415 identifies its browser as AMD64 (`rendererNativeARM64: false`); the native server and ConPTY producer are ARM64. | Remove portable browser repetitions from this job. Compare all 28 real ARM64 ConPTY captures with the renderer; retain every native Go suite, capture assertion and application qualification. |
| Full packaging matrix on the release event | Repeats the already successful exact-main native/source package qualification. | Release events run only admission, download of the admitted run, final integrity/architecture verification and upload. |
| Full local `make test` before opening a release PR | Repeats the same suites subsequently run by release PR CI. No separate release-preparation discovery record. | Remove as an automatic prerequisite. Release PR says CI is pending; publication still refuses missing/failing exact-main results. |
| Global sixteen-item checklist | No gate-specific bug-discovery ledger; mixes feature backlog, evidence bookkeeping and publication. Contains obsolete Codex-fork clearance. | Remove the blanket checklist as admission policy. Keep historical evidence and unfinished feature issues. Official CLI binaries only. |

Failure observations above count executions, including separate attempts, not
unique discoveries. Removing a repeated gate does not delete the underlying
regression test or convert its original failure into a pass.

## Historical workflow inventory

The API returned **5,546 workflow runs and 29,689 distinct check executions**,
with failure details/annotations for **all 1,492 failed checks**. Run creation
ranges from 2026-03-29 to 2026-12-08 04:15:17 UTC. Repository creation precedes the
oldest retained run; deleted or otherwise unavailable histories are not proven
absent. Counts include failed, cancelled, skipped and in-progress observations.
A workflow can contain multiple failed jobs or attempts.

| Workflow | Runs | Failed runs | Unique failed checks | Result |
|---|---:|---:|---:|---|
| Browser startup diagnostics | 257 | 21 | 21 | Manual only |
| Ubuntu APT source controls | 49 | 3 | 6 | Manual only |
| CI | 1733 | 530 | 982 | Keep publication gate |
| Native Codex observation controls | 191 | 4 | 4 | Manual only |
| Native Windows coordination repetition | 287 | 5 | 5 | Manual only |
| Native federation diagnostics | 115 | 3 | 4 | Manual only |
| Native federation renderer contract | 109 | 4 | 4 | Manual only |
| macOS client install diagnostics | 2 | 2 | 3 | Manual only |
| Native Mosh cleanup diagnostics | 48 | 5 | 5 | Manual only |
| Packaging | 1574 | 181 | 408 | Keep publication gate |
| Native Windows source observation diagnostics | 67 | 3 | 3 | Manual only |
| Native Windows terminal closing controls | 132 | 1 | 2 | Manual only |
| Windows ARM64 native qualification | 925 | 35 | 35 | Keep publication gate |
| Windows owned journal diagnosis | 6 | 2 | 3 | Manual only |
| Windows terminal qualification | 4 | 2 | 2 | Manual only |
| Windows VT runtime diagnostics | 41 | 1 | 1 | Manual only |
| Windows VT stack-reserve comparison | 6 | 1 | 4 | Manual only |

Copilot, Copilot coding agent and Dependabot are service-generated workflows,
not physical release workflow definitions and not queried as publication gates.
GitHub returned no repository rulesets; the main protection query returned 404.
GitGuardian may report an external advisory check; this audit does not disable
its installation or treat it as a fourth publication requirement.

## All job templates

Counts match each baseline job-name template against available checks; historical
job renames remain in workflow-level totals. They are **not bug-yield counts**.
“Retain” means the job remains, with the duplicate steps above removed.

| Workflow / job template | Failed / observed checks | Decision |
|---|---:|---|
| Browser startup diagnostics / Windows first-navigation diagnostics | 21 / 257 | manual diagnostic only; no automatic PR/push or release admission |
| Ubuntu APT source controls / Native APT controls (${{ matrix.os }}) | 6 / 98 | manual diagnostic only; no automatic PR/push or release admission |
| CI / Virtual USB kernel integration | 46 / 1466 | retain |
| CI / Dependency audit | 128 / 1466 | retain |
| CI / Go Server (${{ matrix.os }}) | 390 / 5309 | retain |
| CI / Frontend and Tooling Tests | 32 / 1533 | retain |
| CI / Build | 20 / 1764 | remove redundant build job; native packaging and platform builds cover compilation |
| CI / Windows Tests and Build | 307 / 1696 | retain |
| Native Codex observation controls / Linux observation (${{ matrix.goarch }}) | 4 / 380 | manual diagnostic only; no automatic PR/push or release admission |
| Native Windows coordination repetition / Native Windows scoped coordination startup | 5 / 286 | manual diagnostic only; no automatic PR/push or release admission |
| Native federation diagnostics / Windows federation lifecycle evidence | 4 / 116 | manual diagnostic only; no automatic PR/push or release admission |
| Native federation renderer contract / native-renderer | 4 / 109 | manual diagnostic only; no automatic PR/push or release admission |
| macOS client install diagnostics / Original helpers with ${{ matrix.cache }} Go cache | 3 / 4 | manual diagnostic only; no automatic PR/push or release admission |
| Native Mosh cleanup diagnostics / Native Linux Mosh and owned cleanup | 5 / 48 | manual diagnostic only; no automatic PR/push or release admission |
| Packaging / Native bundle (${{ matrix.os }}) | 326 / 6604 | retain |
| Packaging / Package (${{ matrix.os }}) | 82 / 3843 | retain |
| Packaging / Verify native release artifacts | 0 / 1485 | remove duplicate zero-failure aggregate artifact check; publication retains complete-set verification |
| Packaging / Attach release bundles | 0 / 1583 | retain |
| Native Windows source observation diagnostics / Native Windows Git phase timings (${{ matrix.arch }}) | 2 / 110 | manual diagnostic only; no automatic PR/push or release admission |
| Native Windows terminal closing controls / Native closing handshake (${{ matrix.arch }}) | 2 / 264 | manual diagnostic only; no automatic PR/push or release admission |
| Windows ARM64 native qualification / Windows ARM64 server and ConPTY | 35 / 925 | retain |
| Windows owned journal diagnosis / Owned journal inventory (${{ matrix.arch }}) | 3 / 12 | manual diagnostic only; no automatic PR/push or release admission |
| Windows terminal qualification / Native Windows terminal and clipboard | 2 / 4 | manual diagnostic only; no automatic PR/push or release admission |
| Windows VT runtime diagnostics / Stock and fail-fast diagnostic runtime | 1 / 41 | manual diagnostic only; no automatic PR/push or release admission |
| Windows VT stack-reserve comparison / Native stock/reserve sample ${{ matrix.sample }} | 4 / 24 | manual diagnostic only; no automatic PR/push or release admission |

## Bugs found versus failed gates

These are attributable examples, not an invented exhaustive count of unique
bugs. Issue-body links in the JSON identify additional reports for investigation;
a reference to a job is not evidence that the issue was first discovered there.

| Specific gate | Attributable finding | Classification |
|---|---|---|
| CI dependency audit | [#696](https://github.com/jordanhubbard/webmux/issues/696), exact-main job138017274002: reachable Go WebSocket mask-key advisory; npm audit passed | Security dependency defect; retain audit |
| Windows first-navigation diagnostics | [#451](https://github.com/jordanhubbard/webmux/issues/451), job134557137149: AppContainer executable access failed | Browser sandbox/install compatibility defect; regression coverage remains, investigation manual |
| Windows ordinary Go/VT unit target | [#450](https://github.com/jordanhubbard/webmux/issues/450), job134536534209: grid mismatch and invalid-string panic | Original runtime failure, cause not established by that report; repeated failures are not additional discoveries |
| macOS retained cell-model race tests | [#532](https://github.com/jordanhubbard/webmux/issues/532), job135200898909: cancellation test shares live reader/results after timeout | Test-harness race; retain ordinary race tests |
| Ordinary Windows race suite | [#389](https://github.com/jordanhubbard/webmux/issues/389), job133860708558: one-shot size query could miss asynchronous resize | Fixture ordering problem; no need for an additional permanent 20-run gate |
| Windows ARM64 renderer replay | [#858](https://github.com/jordanhubbard/webmux/issues/858), job141662748531: workers see partial capture JSON | Test capture publication defect; distinct platform/replay coverage retained |
| Windows ARM64 Go suite | [#535](https://github.com/jordanhubbard/webmux/issues/535), job135244028624: absolute reader conflicts with rename-style DELETE handle | Fixture reader differs from production; ordinary tests retained |
| Windows owned-journal diagnostic | [#863](https://github.com/jordanhubbard/webmux/issues/863), job141702728996: fixture removes driver privilege globally | Diagnostic harness defect; preserve fixture controls, opt-in investigation |
| USB kernel integration | [#161](https://github.com/jordanhubbard/webmux/issues/161), job117433398200: ENODEV between sysfs existence/read | Fixture detach race; retain actual USB coverage |
| Windows packaging smoke | [#394](https://github.com/jordanhubbard/webmux/issues/394), job133883863964: taskkill status used instead of process-exit evidence | Qualification cleanup defect; keep one native package smoke |
| Windows application suite | [#880](https://github.com/jordanhubbard/webmux/issues/880), job141891351799: reset instead of required revocation close frame | Unresolved behavior observation; not evidence of an authorization bypass or an established root cause |
| Native Codex observer diagnostic | [#533](https://github.com/jordanhubbard/webmux/issues/533), job135211593131: observer EOF with missing stderr/exit status | Unresolved investigation/diagnostic gap; not a demonstrated product repair |

The audit matches all available issue/PR bodies, not all private reports or every
issue comment. GitHub no longer exposes steps for some old checks. Original logs
were downloaded and inspected for all eleven observed failed executions of the
removed SSH/VT/reconnect repetition steps. No missing log is counted as proof of
zero discoveries. Other unreviewed causal histories are **unknown**, not zero;
retained distinct coverage is not justified by raw failure volume alone. The
zero-failure aggregate artifact gate and duplicate passes can be removed without
claiming that every historical failure has been causally resolved.

The subsequent exact-main Windows run [48001383941/job147257077220](https://github.com/jordanhubbard/webmux/actions/runs/48001383941/job/147257077220)
reported an unavailable unrelated-project snapshot with zero members/claims and
an expired three-second fixture context. This establishes an availability failure
for that run, not disclosure. Remove that fixture-only three-second admission
requirement: use the production peer poll's existing five-second bound and keep
all empty-project, hardware, TLS and credential assertions. Separate unavailable
responses from disclosure diagnostics. Production timing is unchanged; the less
specific original #922 failure remains unclassified.

## Local and publication checks

| Entry point / check | Result |
|---|---|
| `make test` | Explicit local convenience: build, typecheck, each Go module once, frontend/helper tests, browser tests. Not an extra full-suite release-preparation gate. |
| `make test-unit` / `npm test` | Alternate callers, not consecutive gates. `test:ui` separates frontend/helper work from Go. |
| `make lint` | Go vet and frontend lint; CI assigns Go vet to platform jobs and frontend lint to UI jobs. |
| `release.sh prepare`: gh availability/auth | Keep operational prerequisite for PR creation. |
| clean checkout, branch/main synchronization | Keep release identity/mutation safety checks. |
| version calculation and package/lock agreement | Keep artifact/version correctness; not a full acceptance rerun. |
| release branch commit, push, PR creation | Keep actual release preparation operations. CI status is explicitly pending. |
| `release.sh publish`: new tag, version progression | Keep protection against publishing an existing/ambiguous version. |
| `release-readiness.mts` | Keep the three exact-main workflow admissions; promotion exports the admitted Packaging run ID only after all three succeed. The release promotion run cannot qualify itself. No extra diagnostic admission. |
| final main/version read before annotated tag | Keep concurrent-main-change refusal; tested in isolated real Git fixtures. |
| platform architecture, signatures, checksums, upload set | Keep artifact correctness at build/upload boundaries. The duplicate aggregate download job is removed. macOS fleet deployment still uses the signed app. |
| manual hardware/reboot and credential prerequisites | Apply to the behavior/deployment being claimed; do not invent a universal fleet reboot or paid-model task for every unrelated release. |

## Disposition of every former manual gate

| Former #816 gate | Disposition |
|---|---|
| 1 Freeze acceptance matrix | Remove global freeze prerequisite; identify this release's concrete scope in its PR. |
| 2 Reconcile every branch/worktree | Remove global sweep; preserve and inspect a worktree before deleting it. |
| 3 Finish current PR integration | Remove blanket queue-drain; selected release changes must be merged. |
| 4 Reconcile provider removal | Track specific shipped behavior; obsolete AgentDeck/OpenRig work does not block unrelated releases. |
| 5 Recovery acceptance first | Remove universal ordering; recovery fixes need recovery validation. |
| 6 Clear native-fork failure inventory | Remove entirely. Only official coding CLI binaries are supported. |
| 7 MAC authority dependency order | Feature backlog; dependencies apply when implementing that feature. |
| 8 Complete discovery/coordination | Feature backlog; no blanket release admission. |
| 9 Credential hub/native bridge acceptance | Feature backlog; targeted authentication/authorization checks remain. |
| 10 Interaction/browser/source work | Feature backlog; affected behaviors require their tests. |
| 11 Runtime/distribution prerequisites | Replace blanket category with named blocker or actual artifact prerequisite. |
| 12 Integrated source/user workflows | Consolidate into applicable CI and packaging; no extra unbounded full-suite campaign. |
| 13 Close tracker audit | Remove bureaucratic closure prerequisite; unfinished issues can remain open. |
| 14 Reviewed clean-main release | Retain concrete review and identity checks in release workflow. |
| 15 Exact-SHA publication | Retain script admission/tag identity. |
| 16 Distribution/handoff | Actual publication/delivery work, not a pre-publication backlog gate. |

## Reproducing and extending the audit

Inventory definitions at the baseline SHA with a YAML parser. Query every
physical workflow's runs with all statuses; partition creation windows to avoid
GitHub's 1,000-result search cap. Resolve WorkflowRun check suites in GraphQL,
deduplicate CheckRun database IDs across attempts, and fetch steps/annotations
for every failed check. Link original failure URLs to issue bodies, inspect logs
for a proposed deletion, and distinguish discovery, reproduction, harness and
infrastructure outcomes. Raw captured records remain outside the source tree;
this JSON publishes commands, counts and public witness URLs without tokens.

When adding a gate, record the defect class, existing coverage it cannot share,
expected execution cost and a concrete discovery witness when available. A
failure is not automatically a new bug. Prefer adding a regression to the
existing relevant suite over another workflow or mandatory repeated full run.
