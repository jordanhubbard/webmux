# Windows ordinary-child response-header timeout (#844)

The original five-second child view timeout remains unexplained. It occurs
during ordinary coordination child setup, before the parent test's feature
assertions. Preserve the failed first attempts and the complete original native
suite. Neither a later pass nor the diagnostics below constitutes a repair.

The client's `awaiting-response-headers` stage follows a successful
`httptrace.WroteRequest` callback and precedes `GotFirstResponseByte`. It does
not describe connection acquisition or request writing. Existing server phase
logs identify requests with a timestamp generated on server entry; their
completed requests cannot be attributed to a particular failed child.

Each new client request therefore supplies an independent random 128-bit nonce
as 32 lowercase hexadecimal characters in `X-Webmux-Coordination-Trace`.
Transport errors print that nonce alongside the existing stage. The server
adds a validated nonce to its existing debug phase records. Invalid or absent
values produce an empty diagnostic field and do not change admission. The
nonce is diagnostic input, not evidence of identity or authority; it is never
used for capability validation, routing, leases, operation deduplication, or
retry decisions. It contains no endpoint, socket path, capability, account,
session, project path, or operation payload.

For an instrumented native failure, match the child error's exact nonce to
server records. Inspect the last observed phase and whether entry, return, or
response completion is absent. A returned handler alone does not prove bytes
were flushed to the client. An unmatched nonce is evidence of a missing server
observation, not proof of a particular listener or scheduling failure.

The original five-second ordinary client deadline, twelve-second reservation
deadline, twelve-second fixture readiness budget, assertions, suite selectors,
and retry policy are unchanged. No additional request or retry is introduced.
The remaining acceptance requires native causal attribution, a demonstrated
repair, and the complete original native target.
