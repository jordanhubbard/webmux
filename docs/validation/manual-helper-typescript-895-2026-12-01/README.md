# Strict TypeScript coverage for the native browser qualifier

CI run 46602811965 on `6a575108` rejected the new maintained `.mjs` helper in
both Ubuntu frontend/tooling and Windows Tests and Build. Both original logs
are retained privately; their hashes and exact shared cause are recorded in
`original-ci-failures.json`. The same source-policy failure reproduces locally.
This was a missed repository requirement in the qualification change.

`d049bd0e` renames the helper to `.mts`, types its Playwright import and observed
request objects, and updates the Python caller. All five strict TypeScript
projects pass, and the compiler inventory covers the renamed helper. The
source gate, project configurations, inventories and deadlines are unchanged;
no ignore or coverage exception was introduced. Python compilation, five recall
validator tests and native Node syntax checks pass.

The complete helper suite passes: 118 cases, 116 passes and two existing skips.
A separate local invocation initially omitted Go from PATH and failed eight
installer/Make fixture cases with `spawnSync go ENOENT`. That log is retained.
Using the repository-pinned Node and Go PATH fixes the runner input; no helper
test or product code changes were needed for those eight cases.

## Actual browser regression after conversion

The ordinary-turn/planned-cache-loss and persistent-goal/crash-cache-loss
profiles pass again through the `.mts` entry point on unchanged production
`050db1e8`. They retain actual continuation, preserved effects and native
identity, surviving-provider and later unclean continuation, and both pre- and
post-manual tool-free recall. The real completed-task Recover dialog stays idle
until the explicit Resume click, then consumes one bound native intent without
sharing terminal context or starting a model turn. Four completed-work startups
make zero native executions. Browser/helper/controller cleanup and independent
recorded native-survivor checks pass. All assertions and deadlines remain intact.

The [previous manual qualification](../native-manual-recovery-895-2026-12-01/README.md)
retains its first early-preview failure and readiness correction. Production,
frontend/dependency sources and the original full Make/race/vet evidence for
`050db1e8` remain unchanged; this batch corrects qualifier source coverage.
Current-head native/hosted checks must still finish before merge. All 124 indexed
sources and 16 ordered gates remain open, including full manual/provider/OS,
shared-daemon/native-fork/account/policy, reboot/upgrade/persistence/concurrency,
authority/fleet/cluster and release acceptance. Raw native/account/browser state
and logs remain private. No issue or gate is closed by these scoped controls.
