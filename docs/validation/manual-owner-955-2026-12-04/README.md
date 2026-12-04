# Manual Make process ownership (#955)

Original main b8b306de public `make stop`, with a private WEBMUX_HOME and explicit
SVC_INSTALLED=false, SIGTERMs an unrelated owned disposable sleep child named by
its numeric PID file and reports success. The live user WebMux PID3595 is
unchanged and active. This proves the owned reproduction, not a historical user
process loss. Full original source/command/log/hash receipts remain private under
816-resume-20261204/manual-owner-probe. Never probe group/negative/multiple PIDs
against the original unsafe recipe.

Make and the server now use an instance-bound control primitive. Its private home record,
fresh challenge/HMAC proofs and same-connection stop request authorize only the
server's own cancellation callback. It never resolves an arbitrary PID into a
signal target. Unit/race controls cover real private loopback transport, wrong or
replayed proofs, bounded input, record replacement and protected file handling.

The server claims both the owner record and PID file exclusively. Make cannot
replace a concurrent winner's PID file. Readiness requires a live authenticated
peer; an empty home cannot report a successful start. The ordinary installed
service-manager path keeps its existing controls.

On Linux AMD64, an actual source-built application completed two private
start/status/HTTP-200/stop cycles, rejected a duplicate start without changing the
current owner's files, and accepted an idempotent final stop. The user's installed
service remained PID3595 before and after. All15 original Make-control tests and
three additional client/refusal controls pass. Original literal runtime values,
zero ports, fresh-log assertions and deadlines are retained. Go race controls and
all five strict TypeScript projects pass; the first strict run's two new Node
socket typing errors and their bounded corrections remain in private evidence.

An alive legacy PID-only instance is refused because its identity cannot be
proved; its record and process are preserved. Stop that instance through its
original terminal or installed service manager before adopting this manual mode.
A dead, strictly valid PID record can be removed only if its captured file remains
unchanged. Malformed, group, multiple-PID and symlink records are refused.

Full current-source quality gates, native macOS application/Make qualification,
legacy migration acceptance and review remain open. All132 retained source
criteria and16 release gates remain required. No user process or service was
stopped, upgraded or installed by these controls.

At source483fb370, macOS ARM64 completed two additional private lifecycle cycles
with HTTP200 and duplicate-start refusal; the installed service remained PID41868.
The first newly transferred executable did not publish readiness inside the
original half-second startup observation. Its failure is retained: it later
became ready and was stopped through its authenticated control connection. A
separate fresh-home timing probe published ownership after75ms. No root cause or
cold-first-execution acceptance is claimed, and no original deadline was raised.

The original483fb370 client also silently skipped its CLI when invoked through a
symlink. An owned negative control reproduced exit0 for absent readiness. The
corrected entry guard resolves the script's real path, and the retained test now
requires refusal through that alias. Shutdown additionally compares the PID
file's captured inode and bytes, preserving a same-content replacement.

An additional controlled executable with unchanged530d9ad9 source and a distinct
linker build ID published ownership after1.30s on its first execution. A proposed
side-effect-free `--manual-control-prepare` mode lets default source Make complete
executable preparation before the existing half-second startup observation. It
opens no home, listener or session. An explicitly overridden SERVER_COMMAND keeps
its existing single-invocation contract and supplies its own preparation. No
startup/query/test/job deadline is increased. Native before/after admission for
this preparation change remains pending.

At executable source d4ffdafa, the corrected default source Make workflow passed
on a newly transferred macOS ARM64 executable's first run, followed by the second
start/status/HTTP200/stop cycle and unchanged duplicate-start/idempotent-stop
controls. The original first-execution failures remain retained. The same default
workflow passed on Linux AMD64. Installed service PIDs remained41868 and3595.
These controls use private homes and read-only existing frontend/default assets;
they do not establish composed build/install/upgrade or release acceptance.

The first Linux default-workflow fixture precreated its home as0775 through an
inherited ACL. Preflight correctly refused it before executable preparation.
Changing only that owned fixture home to0700 let the unchanged assertions pass;
the original refusal remains retained. Make also explicitly creates fresh homes
and log directories as0700, including under a permissive umask, while leaving
existing directory permissions untouched. Four focused client/preparation tests
and all15 original Make-control tests pass. Native macOS client/preparation
controls are recorded separately from the non-race native Go protocol suite.

The first full Make test/lint invocation passed1419 browser cases with13 existing
skips,466 frontend cases,143 helper cases with2 existing skips, all Go stages and
strict compiler/lint gates. Source changed during that invocation; it is retained
as scoped evidence and is not exact-final-head admission. The final committed
source still requires its own full Make run and hosted checks.

Clean e2f9562773bdc02541b6c11a2c087b1afe525a4e completed the full `make test lint`
with unchanged HEAD and clean source before/after:1419 browser passes/13 existing
skips,466 frontend passes,144 helper passes/2 existing skips, Go race/plain/vet/
build stages and all5 strict compiler projects. Its full log SHA256 is
`d108b3e690f6ecee03e5747734ef2f60ce110043a452ce7561be9ba226e3d6ca`.

That same source also passes actual owned legacy migration on Linux AMD64 and
macOS ARM64. Baseline b8b306de app binaries run without the new protocol and have
only PID files. New Make start/stop refuse while those original processes remain
alive with HTTP200 and unchanged PID files. Only the original Popen launcher
stops its own legacy child. New default Make then clears the unchanged stale PID
and completes authenticated start/status/HTTP200/stop. Installed service PIDs
remain3595/41868. Native macOS client/preparation controls pass all4 cases.

The combined candidate now includes PR953 idle-notification source and PR954
compiler/APT documentation. The sole merge conflict retained all132 source
objects byte-for-byte: all131 objects from953 and the additional955 object, with
unchanged non-issue metadata. The combined candidate requires fresh full Make,
hosted checks, review and integration; the clean e2f receipt is component evidence.

Clean combined d04485fa also completes full Make test/lint with unchanged HEAD
and clean source before/after (full log SHA256
`a01c12c0175b2fa510e86782a5b74a6fe88664ff53e0276e29a1be66fef2a671`).
That passing suite did not detect a later owned cleanup-deadline negative: eight
private slow connections each obeyed the original one-second write deadline,
but Close cancelled the five-second self-exit at entry, allowing8.01s on Linux
and8.07s on macOS before normal exit. Those original failures remain retained.
The correction moves timer cancellation to the end of final cleanup; the same
procedure exits its owned child at5.02s on Linux/race and5.06s on native macOS/
non-race. All earlier protocol/race controls pass with this correction. No
external PID signal or increased operation/test/job deadline is used.

A distinct native Homebrew HEAD frontend build failure in d044 Packaging is now
tracked under [#957](https://github.com/jordanhubbard/webmux/issues/957). Source Make/manual and native service checks pass before
Homebrew fails. Its actual compiler error is missing from the last15 printed
build-log lines; no root cause or combined native admission is claimed.
