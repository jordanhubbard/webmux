# Native Windows coordination failure boundaries

PR #906 source `9ce13e727fc197ea6d2d432ff49e61469a66b500` retains
separate [AMD64 reservation](https://github.com/jordanhubbard/webmux/issues/834#issuecomment-7306377399)
and [ARM64 repository](https://github.com/jordanhubbard/webmux/issues/855#issuecomment-7306377894)
failures. The [original admission](original-failure.json) contains full-log and
artifact hashes, fixed phase/count/timing fields and the original failed tests.
Raw logs, JSON streams and artifacts remain private. No failed job was rerun.

Windows AMD64 run46611564761/job142517841338 fails the original new-grant
revocation control. At its unchanged three-second barrier, both RPC counts are
zero, the held handler has neither entered nor returned, and the local request
has not completed. The critical request records bindings-end196ms,
admission-begin197ms, admission-end1551ms, and resolver completion3314ms.
The combined authority lock/transaction interval is1,348,353,900ns. That does
not distinguish lock wait, database I/O, CPU scheduling or another cause. The
1763ms resolver interval does not yet identify its internal delayed operation.
Adjacent TLS-refusal controls do not establish this failure's cause.

Windows ARM64 run46611564786/job142517840827 records nine HTTP API test
failures, 92 repository-command deadline events and 958 successful repository
command events, then the unchanged480-second package timeout. These command
deadline events are stronger evidence than enclosing test durations, but do not
attribute every failed assertion. The standalone diagnostic baseline fails
before its explicit trace controls, without recording its failed witness.
The original artifact verifies exact source and actual ARM64 Node/Go images;
it does not record Git's PE machine type. Initial memory/disk headroom is not
continuous CPU/load evidence or proof of native Git architecture.

The added resolver observer buffers at most32 fixed stage names and monotonic
timings. It records local intent reads, permission checks, status/admit RPCs,
reply application, repository inspection and attempt mutation separately.
The existing bounded Git observer also records each resolver repository witness,
retaining inherited observers and the same context deadline.
It performs no log-handler I/O while resolving: deferred flush runs after
native/network work, child-context cancellation and broker/authority lock
release. Only numeric request association, fixed stage names, elapsed time,
parent-canceled state and overflow count enter its records. It receives no
credentials, bodies, errors, account/node/project IDs or repository paths.
The standalone baseline now collects the existing value-free Git events and
prints them only if that original inspection fails, after its deadline ends.

The [contract proof](diagnostic-contract.json) restores both production files
byte-for-byte to the original candidate by removing only the observer calls,
request association and deferred flush. The original reservation tests,
including all barriers/assertions, remain byte-identical. Every existing
identity/cancellation/privacy assertion in the baseline test remains
byte-identical. No Git witness, timeout, route, account selection, admission,
transaction, request/reply, current-scope or recovery behavior is changed.

These changes provide diagnostic evidence. They are not a causal repair or
native Windows acceptance. Full corrected original native suites, supported
platform/current-source review and integration, and the full125-source/#816
release gates remain required. #834/#855/#913/#922 stay open; #921 remains the
previously verified component. No native service, owner conversation, provider,
credential, dispatch hold or fleet configuration is changed.

## Post-target Git image inventory

The original `a04db9c7` repository witness already uses the same three commands
and scoped executable lookup as current main. Those optimizations cannot be
claimed as a new repair for this finding. The retained failed ARM64 artifact
does not establish Git's PE machine type; later green runs do not reconstruct it.

`scripts/windows-git-inventory.mts` adds bounded file evidence after **all**
original Windows job steps. Collection cannot warm the original unit/server
repository fixtures or prevent a remaining original test from running. The
original target IDs are used only to run this final collection after either
target success or failure. All original workflow steps, commands, environments,
concurrency and budgets remain structurally identical.

The one-minute collection step records the checked-out source, validated Git
version, native OS architecture, PE machine and SHA256 of the post-target
`where.exe git.exe` launcher and conventional execution-payload locations.
Queries have five-second/16KiB bounds; image preflight refuses files larger than
64MiB and rejects changes observed during inspection. The observer uses an empty
private query directory, removes inherited Git trace/config selectors and makes
no fetch, installation or configuration change. Raw paths, environment values,
child errors and command output are excluded from its receipt and console.
Failures retain a fixed phase rather than an unclassified exception.

The separate artifacts are `windows-amd64-git-inventory` and
`windows-arm64-git-inventory`. A different machine type is recorded, not treated
as proof of performance failure. This is post-target file/header/hash evidence,
not an executed-process image witness, signature verification, historical image
attestation or causal repair. Native receipts for the new observer must still be
read and admitted; portable PE/ordering/privacy tests alone cannot supply them.
All139 original source objects and all16 ordered release gates remain retained.

[Local validation](local-validation.json) records passing targeted race checks,
complete HTTP API/coordination/session race suites, vet and diff checks. Three
new controls verify deferred I/O after cleanup, preserved parent context,
ordered bounded fields, overflow/cancellation evidence and disabled diagnostics.
These are Linux diagnostic checks, not Windows failure repair or acceptance.
