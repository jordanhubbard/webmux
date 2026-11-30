# Native ARM64 repository witness refusals (#855)

The original failed native ARM64 server inventory is
[job 141650839888](https://github.com/jordanhubbard/webmux/actions/runs/46359378604/job/141650839888)
at cleanup candidate `a04db9c7087c31e9e62a012c0aa5b742daf2f623`.
`TestRepositoryIdentityUsesMetadataAndRootsAcrossWorktrees` and
`TestSourceUsesActualRepositoryAndAccount` returned the original verified-Git
identity refusal before their intended assertions. The same job separately
retains the ordinary-child response-header failure tracked by #844.

The repository tests used untraced contexts, and native ARM64 qualification did
not enable the source timing switch used by standard CI. Enclosing test duration
alone does not establish that the shared two-second witness budget expired.

This diagnostic change routes those repository fixtures through the existing
value-free Git observer and enables `WEBMUX_SOURCE_TIMINGS=1` for native ARM64
server qualification. Events contain fixed command-phase labels, resolution and
process timing, remaining budget, outcome and numeric exit code. They contain
no arguments, output, paths, remote URLs, credentials or raw errors. Production
code, all commands/witnesses, assertions, refusal controls and deadlines are
unchanged. Normal successful `go test` output remains quiet; native JSON retains
the events needed to attribute a failed witness.

Focused repository/source race tests, the full Linux unit suite and lint pass.
The coordination tests cross-compile for Windows ARM64; workflow YAML and the
native trace setting validate. Native changed-source qualification is required
before attributing or repairing #855. No original failure is dismissed, rerun
unchanged as a repair, replaced by an explicit identity map or given more time.

The dedicated source-observation workflow now covers native ARM64 as well as
AMD64/race. It runs the complete original Go server inventory in one invocation,
with unchanged package concurrency and one or two explicitly selected samples.
Any failed sample fails the qualification; there is no retry after failure.
The receipt verifies the exact head and native Go/Node/OS architecture, records
production/test hashes, and requires witness phases and exact pass counts for
both original failed tests plus the retained source-observation controls.
The original 30-minute job and all production/test deadlines remain unchanged.
These receipts can attribute a future failure; passing samples alone do not
repair or close the historical refusal.
