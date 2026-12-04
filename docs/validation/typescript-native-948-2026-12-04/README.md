# TypeScript native compiler artifact qualification (#948)

## Completed compiler-component evidence

Merged compiler source `df77fb7703fc79e9c191e23a0d6abb163a25e10b` passes the
complete `make test lint`, all five hosted workflows and22 applicable exact-main
checks (only optional release attachment skips). The final reviewed head and
actual merge have the same tree. All five actual native compiler artifacts
(LinuxAMD64/ARM64, macOSARM64 and WindowsAMD64/ARM64) use Go1.27.4 and pass the
binary scanner. [Completed source/artifact/job evidence](completed-admission.json)
retains their exact hashes, source boundaries and the original failures below.
The native7 CLI plus supported TypeScript6 ESLint API migration is implemented;
strict source inventory, aliases, compiler controls and original budgets remain.
Original broader #91/#948/#816 acceptance stays open; no release, installed
service, signing or fleet acceptance is inferred. The earlier pending statements
below describe their original checkpoints, now supplemented by this evidence.

The published TypeScript 7.0.2 Linux x64 artifact installed at source
`7eb3e554f6705e7dc535c4bf82f2ac866bda2a12` embeds Go 1.26.4 and
`golang.org/x/text` 0.38.0. Its [retained binary scan](published-binary-vuln.txt)
has 26 conservative version/symbol findings. This does not establish that all
26 findings are exploitable through WebMux builds. Vendor backports and
supported-mode exposure were unqualified. Passing npm and application Go
source audits did not cover this executable.

[comparison.json](comparison.json) retains the exact original package integrity,
artifact and report hashes. The original artifact and full local command logs
remain in private validation custody. Stable npm still resolved to 7.0.2 at
this checkpoint; no beta, suppression or peer-dependency bypass was substituted.

The replacement builds unmodified upstream compiler source at
[`2bd066d87f5b`](https://github.com/microsoft/typescript-go/tree/2bd066d87f5bafd315be9f40889d0a60b9e58e0b)
using the checked-in `tools/typescript/go.mod` and `go.sum`. Go 1.27.4 and
`x/text` 0.41.0 replace the affected runtime/dependency; the latter selects
`x/sync` 0.22.0. The result honestly reports `7.0.2+webmux.1`. No upstream
source or package version is rewritten. The source's own standard libraries,
LICENSE and complete NOTICE.txt accompany the noembed executable. npm no
longer installs any native TypeScript platform executable. ESLint retains the
supported TypeScript 6.0 compatibility API under the explicit npm alias.

The initial rebuilt Linux artifact passes the same scanner with no findings;
the actual source-built compiler also passes all five strict projects, the
tracked/untracked source inventory, the real type-error/corrected-source pair,
workspace identity guard and npm audit. The new CI audit scans the actual
compiler binary separately from the application. Original discovery and
strictness refusal controls, native platform checks and their existing
workflow deadlines remain required. Full composed Make and exact-source
hosted native results are pending; issues #948, #264, #91 and #816 remain open.

## Cold build preparation correction

The first source-build head `3b21d149` introduced an unmeasured120-second
subprocess limit for compiler preparation. Ten hosted build/tooling jobs hit
that cutoff during cold Go build preparation. The frontend log records source
downloads followed by active compilation at the cutoff.
The separate native-binary security job completed the build and audit, but
that success does not qualify the failed jobs. Original logs and job IDs are
retained in private validation custody.

Compiler preparation now follows the calling build/workflow's existing budget,
as the normal Go/npm build commands do. The60-second project discovery and
inventory limits, five-minute compiler-control step, original job deadlines,
all test assertions and dependency trust checks are unchanged. The frontend
Go cache now names its actual checksum file; security cache keys include both
application and compiler graphs. Cold current-head native builds must pass;
no failed test is retried for admission and no original test budget is raised.

The native Go-server runner matrix and Windows ARM64 application job also run
`audit-native-typescript.mts`: it records actual OS/architecture, artifact SHA256,
Go build info with module checksums, and a fail-closed binary scan. The original
workflow deadlines remain unchanged. Cross-built scans support diagnosis;
actual native runner artifacts are required for platform admission.

## Windows immutable bundle publication correction

On exact head `90ec5db9`, the original complete
[Windows tooling job](https://github.com/jordanhubbard/webmux/actions/runs/47385402835/job/145224300849)
fails when the individual-file publisher replaces an existing `lib.d.ts`:
Windows returns `EPERM`. The full original log is retained. Go module-cache
library copies retain their read-only attributes; repeated builds must not
replace those files or a compiler that another process may be using.

Preparation now hashes the complete staged executable/library/license contents
and atomically renames the complete directory into an immutable content-named
location under `.build/typescript`. A concurrent or repeated publisher reuses
only a byte-identical complete directory; missing or changed cached data is
refused. Existing files are neither replaced nor made writable. The native
compiler bytes and all compiler/library inputs are unchanged.

Real filesystem controls cover read-only libraries, concurrent Node publishers,
complete executable/library/notice reuse and changed/incomplete cache refusal.
The Windows control additionally reproduces the original `EPERM` from individual
file replacement before accepting the new directory publisher. Local strict,
compiler/refusal/publication and binary-audit controls pass; original complete
corrected Windows tooling and all current native/platform gates remain required.
