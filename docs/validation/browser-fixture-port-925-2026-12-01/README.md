# Default browser fixture endpoint isolation

Original source41bf6a21 passes complete Make unit/build/type/frontend/helper
stages, then all36 per-file browser invocations refuse the occupied default
localhost:18080 endpoint. No browser case runs. The complete original log/hash
and source are retained in the [failure admission](original-failure.json).
The first socket observation after failure finds no listener. The original
actor/address family is not established. A later live listener belongs to a
separate checkout's generated browser fixture; that does not identify the
vanished original listener. No operator/other-fixture process is controlled.

Default application runs now select an OS-assigned port before config discovery
and propagate exactly that value through every child to both browser baseURL and
application listener. Explicit WEBMUX_E2E_PORT values retain their selection and
original Playwright occupied-listener refusal; invalid explicit values refuse
without allocation or printing their contents. Metadata/custom-config and
screen-only invocations do not allocate an application endpoint. Linux companion
preflight still precedes fixture allocation and cannot silently change browsers.

The allocation probe reserves dual stack where available, falling back once to
native IPv4 only for an unavailable IPv6 capability. Other allocation errors
refuse; invalid addresses and close failures cannot publish a usable selection.
The probe closes before Playwright's original availability check. A later bind
race remains a refusal, not a retry or permission to borrow a server. The
[source contract](source-contract.json) retains byte-identical Playwright config,
server startup, all browser test files/assertions and original120-second server
readiness. All36 per-file invocations,1416 original browser cases, original
optional native integrations, private tmux/keyring/home and cleanup remain.

[Controlled real-socket evidence](controlled-conflict.json) retains the original
Playwright refusal on an occupied owned endpoint, the corrected launcher's same
refusal for an explicitly selected occupied endpoint, and a corrected default
launch that passes the original terminal-connect browser case through its own
real Go application. The sentinel is unchanged and stopped afterward; only two
explicit before/after sentinel HTTP reads occur. The control uses a private port
alias because a separate fixture actually holds18080. Its process is untouched.
No original vanished actor is attributed. The control is not the complete Make
workflow or a claim of native model/provider acceptance.

[Local validation](local-validation.json) records eight passing real-socket,
allocation/error/cleanup and custom/metadata controls, all126 helpers (124 pass,
two original skips), strict maintained TypeScript checks and unchanged contract
proof. An initial generated ESM fixture's CommonJS named import failed; it now
uses the repository's existing spec.ts convention. That authoring failure and
the refused attempt to allocate an already-owned18080 sentinel are retained
privately. No existing listener was stopped and no failed full Make was retried
unchanged. Full corrected composed Make, supported current native checks,
review/integration, exact-main and full #925/#816 acceptance remain required.
