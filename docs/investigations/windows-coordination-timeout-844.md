# Windows ordinary-child response-header timeout (#844)

The original five-second child view timeout remains unexplained. A later native
failure now joins a child timeout to a server request that completes after the
client's budget; its internal contention cause remains unproven. It occurs
during ordinary coordination child setup, before the parent test's feature
assertions. Preserve the failed first attempts and the complete original native
suite. Neither a later pass nor the diagnostics below constitutes a repair.

The client's `awaiting-response-headers` stage follows a successful
`httptrace.WroteRequest` callback and precedes `GotFirstResponseByte`. It does
not describe connection acquisition or request writing. Existing server phase
logs identify requests with a timestamp generated on server entry; that
timestamp alone cannot attribute a completed request to a particular failed child.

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

## Matched native request on `adc3a812`

Native Windows AMD64 [Go Server job141935916006](https://github.com/jordanhubbard/webmux/actions/runs/46443878532/job/141935916006)
fails ordinary-child setup in
`TestCoordinationMessageRevocationDuringStatusPreventsAdmission`, before its
revocation assertion. The child and server both report nonce
`f961a7ead3698ceb23c76c330c853994`.

| Server phase endpoint | Elapsed milliseconds |
| --- | ---: |
| Capability/account resolution | 1,508 |
| Caller launch wait | 3,141 |
| Broker snapshot | 3,141 |
| Repository binding refresh | 4,460 |
| Admission | 5,015, context canceled |
| Response completion / handler return | 5,017, context canceled |

The child reports `awaiting-response-headers` under its original five-second
deadline. This request entered the handler and completed too late; the phase
totals do not identify an internal mutex, disk, process, or scheduler cause.
The complete 52,682-byte raw job log has SHA256
`f4acbefb7d380bfcb373837a5fad0844724dadbc6c74428f1feeb3d3058fb83f`.
The coordination handler, fixtures, broker and ledger source in this observation
are byte-identical to `861fc4ac`; the intervening candidate changes terminal
WebSocket closing. This does not prove the same cause for every historical
timeout, or establish repair from passing native samples.

## Internal wait diagnostics

Resolution now marks node-policy lookup and capability lookup separately.
The launch report separates accumulated broker-lock acquisition time from time
spent awaiting the caller's unpublished provider, with acquisition/wait counts.
It preserves the original loop, ownership checks, errors and cancellation
behavior. An unrelated session's pending launch is not counted as the caller's
publication wait.

Admission reports distinguish acquiring/cloning the broker snapshot, constructing
current configuration/binding inputs, and the ledger operation (including its
transaction and commit). Durations use nanoseconds and the same validated nonce.
Reports contain no capability, account, session, project, path or request payload.
Logging occurs after the launch wait returns and after admission releases the
broker lock; diagnostic output cannot introduce I/O into that critical section.

These are measurements for a future source-bound failure, not a repair. The
tests exercise a controlled unpublished provider, a separate live caller,
cancellation/foreign-owner refusals, and a log writer that acquires a broker
snapshot to prove admission logging is outside its lock. Original native fixtures,
assertions, five-/twelve-second deadlines and runner policies remain unchanged.

The first internal-wait candidate (`d1865674`) exposed an invalid timing
assumption in its new test on both Windows AMD64 and ARM64: the observed
publication-wait count is one and cancellation is delivered, but the measured
duration can be zero within a clock tick. The control now uses its existing
barrier and exact counters to establish that the wait occurred, accepting a
nonnegative measured duration. It adds no sleep or timing allowance. The failed
native logs are retained; no original test or production decision changed.
