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
