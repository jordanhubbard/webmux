# Manual Make process ownership (#955)

Original main b8b306de public `make stop`, with a private WEBMUX_HOME and explicit
SVC_INSTALLED=false, SIGTERMs an unrelated owned disposable sleep child named by
its numeric PID file and reports success. The live user WebMux PID3595 is
unchanged and active. This proves the owned reproduction, not a historical user
process loss. Full original source/command/log/hash receipts remain private under
816-resume-20261204/manual-owner-probe. Never probe group/negative/multiple PIDs
against the original unsafe recipe.

An instance-bound control primitive is under development. Its private home record,
fresh challenge/HMAC proofs and same-connection stop request authorize only the
server's own cancellation callback. It never resolves an arbitrary PID into a
signal target. Unit/race controls cover real private loopback transport, wrong or
replayed proofs, bounded input, record replacement and protected file handling.

This is not yet wired into Make or the server entry point. No product repair,
legacy migration, actual native application/Make, full-current or release
acceptance is claimed. All original valid lifecycle/refusal assertions and
operation budgets, native Linux/macOS qualification and all132 retained source
criteria/16 release gates remain required. No user process or service is stopped.
