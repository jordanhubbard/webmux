# Worker-host MAC connection qualification

Refs #848 and #847. Base: `df3c9d8174ade78f71f0998707251ea90300f825`.
The adjacent JSON pins the changed source files; no fleet topology or credential
is included here.

A worker-only host now has an explicit server-owned read connection independent
of local hub discovery. A dedicated read credential and an operator-selected
worker/machine pair are required. Rejected, unregistered, mismatched, stale and
unreachable observations replace earlier success. No administrator/worker token
is borrowed, no write is performed and no terminal lifecycle is granted.

## Verified

- Linux x64: full `npm run lint`, strict five-project TypeScript coverage,
  `npm test` (all server/third-party Go tests, 417 frontend tests and 111 helper
  tests passed; two existing helper skips), frontend production build.
- Linux x64: complete server `go test -race ./...`, including new worker reader,
  private file custody, API polling and session fixture controls. The inherited
  `WEBMUX_COORDINATION_EXPECTED_SESSION` was deliberately a foreign fixture ID.
- macOS ARM64: native execution of the compiled macbridge package tests from
  the package directory. This preserves the original source-reading control.
- Windows ARM64: macbridge package/tests cross-compile, including refusal of
  unsupported native credential custody. This is **not native Windows execution**.
- A real Linux x64 fleet worker read its real macOS hub through a temporary
  host-key-verified SSH loopback transport. A newly enrolled client had exactly
  `read` scope. The projected canonical worker/machine observation succeeded.
  Immediate revocation changed the next observation to authentication failure.
  Both production service PIDs were preserved. The temporary credential was
  revoked, configuration removed, and tunnel terminated afterward.

The first native macOS binary invocation used the operator's working directory
and failed the existing `open bridge.go` source fixture. Running from the package
directory passed without changing that assertion. The first Linux attempt met a
root-owned shared Go module cache; a separate task-owned cache fixed the runner
setup without changing shared permissions. Existing split workspace dependencies
were linked for frontend tooling; no shared dependency tree was reinstalled.

## Remaining acceptance

This is a read projection, not caller identity attestation, project registration,
shared task admission, dispatch, a lease or a verified Hermes session. Hermes
controls remain disabled. Full #664/#675/#678 authority and lifecycle acceptance
is still required. #848 remains open for installation of the admitted source and
persistent connection on the reported worker, plus real browser acceptance.
The private native reader test did not replace the production WebMux service.
Other platform, package signing and native-fork roadmap issues are not closed by
these component tests. The separate retired-coordinator cleanup remains #846.
