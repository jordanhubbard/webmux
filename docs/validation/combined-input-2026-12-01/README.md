# Combined input and fixture qualification

The current input PR source is `1479282f9c7822e58ae1ad15cecc6d7f0330925e`.
Its fixes and the results below remain scoped to their named revisions. All
122 indexed sources and all 16 ordered #816 gates remain required and open.

## Windows service qualification

Source `329befec` routed the legacy WinSW upgrade fixture through the installed
verified downloader, retaining its original version, checksum, rollback and
service assertions. Native AMD64 and ARM64 then exposed an empty `$PSScriptRoot`
while PowerShell 5.1 bound the new optional argument's default. Both original
failures and their log digests are retained here.

Source `41aea2ff` resolves implicit paths in the script body, preserves the
original four positional parameters, and refuses explicitly empty paths.
Actual local PowerShell 7.7 controls exercise the original positional invocation,
default invocation from another directory, and explicit-empty refusal. The
ten original HTTP cases and four installed-loader controls pass. These local
results do not establish Windows PowerShell 5.1 behavior.

The separate complete native Windows AMD64 and ARM64 bundle jobs on `41aea2ff`
both pass, including extracted runtime qualification and installed MSI/service
qualification. Their step admissions are retained here. Neither result admits
later source, Windows signing, the historical #572 cancellation finding, or
complete #915/#816 acceptance.

Both jobs' diagnostic artifact ZIPs were independently CRC checked, and the
original HTTP/loader JSON members were parsed directly. On each architecture,
PowerShell 7 and Windows PowerShell 5.1 each complete all ten HTTP controls and
all four installed-loader controls. Public admissions retain results and member
digests; the raw service artifacts remain private. This establishes actual
native execution of the corrected PowerShell 5.1 path on the named source.

## Linux final query timeout

On `41aea2ff`, Ubuntu job `142410950536` refused the unsafe invalid observation
at 8,009 ms, but the final Python query's `ETIMEDOUT` replaced the previous
`collection-invalid` diagnostic. The last query's timeout can occur just before
the wall-clock deadline check. No unsafe browser callback was admitted.

The additional regression first observes a real owned unlocked encrypted
collection, injects an invalid observation, and advances a controlled clock to
the last millisecond. The actual system Python GIO query then times out with
its remaining one-millisecond budget. Against the original fixture the expected
readiness diagnostic fails; the corrected fixture passes. This clock-controlled
case is explicitly not an eight-second real-time soak.

The correction classifies a timed-out query as startup-budget exhaustion only
when its configured timeout was shortened by the remaining original budget.
An early full-budget transport error retains its original identity. Actual
native service tests pass, including every original readiness mode, unchanged
eight-second startup/two-second query limits, ownership, encryption, privacy,
callback refusal and cleanup assertions. The original native test prefix is
unchanged; two separate regression tests are appended. The complete original
Make target also passes on `1479282f`: 1,416 browser cases, 415 frontend cases
and 118 helpers (116 pass, two existing skips), with 13 existing optional native
integration skips. Its admission retains the complete log digest. Current-source
hosted and integrated release acceptance remain separate gates.

## Dependency and transport failures

The dependency audit on `41aea2ff` identifies vulnerable `cross-spawn` 7.0.6.
The [reviewed advisory](https://github.com/advisories/GHSA-ghv9-86vm-4v8m)
documents Windows batch argument injection and fixes in 7.1.0. Commit `e9336ce5`
updates the existing compatible 7.x lock entry to 7.1.2, retaining the manifest's
dependency ranges. A fresh Node 24 installation verifies all 238 installed
package identities; the unchanged low-threshold audit reports zero
vulnerabilities. Hosted acceptance is tracked against the new source.

The macOS combined-bundle failure on `41aea2ff` is a separate Go module download:
DNS lookup for `storage.googleapis.com` failed while acquiring
`github.com/segmentio/encoding@v0.5.4`. Its original log digest is retained; the
raw signed download URL is excluded. This is an observed transport failure,
without attribution to an underlying DNS cause. No checksum bypass, proxy
change, failure suppression or unchanged failed-job rerun was introduced.

## Other scoped observations

The full original Make target passes on `329befec`: 1,416 browser cases,
415 frontend cases and 118 helper cases (116 pass, two existing skips).
Thirteen existing optional native integration skips remain explicit gaps.
This receipt does not qualify later source.

All five native bundle jobs and final combined artifact verification pass on
`1479282f`. This includes the previously failed macOS bundle module-acquisition
step on the new source, without establishing the underlying historical DNS
cause. The current hosted snapshot retains the still-running application/server
suites explicitly; packaging success does not authorize merging failed or
unfinished required checks.

All three fleet WebMux health endpoints were healthy at the receipt's timestamp;
authenticated MAC worker observations show Bullwinkle and Natasha healthy with
their existing dispatch holds preserved. Service revision fields were absent,
so these are operational prerequisite checks, without exact-source deployment
or complete three-host workflow acceptance. Original native federation and
branch custody admissions remain in their adjacent validation directories.

The additional source scan finds zero tracked text matches for the retired
provider selectors in main and both named PR evidence heads. This does not
qualify running-session or configuration migration. Madmax's active Wayland
display is unlocked, with screen locking and lock-on-suspend disabled; these
settings observations do not establish remote desktop transport acceptance.

Raw native logs, artifact ZIPs, service diagnostics, signed URLs, binaries and
operator configuration stay private. Public receipts contain scoped observations
and digests. No acceptance item is closed by these component results.
