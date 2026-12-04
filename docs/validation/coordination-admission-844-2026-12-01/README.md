# Coordination admission timing for #844

The retained Windows failure on `dee6c648` spent 3,391 ms in repository refresh
and 1,688 ms in the existing admission interval, returning after 5,201 ms. Those
intervals do not identify which internal wait caused the ordinary child to miss
its original five-second response-header deadline. The original failure, native
target and full acceptance remain required in #844/#816.

This candidate records fixed, value-free debug timing for broker lock/snapshot
acquisition, account/binding input projection, authority work and lock release.
The broker interval includes snapshot cloning; the authority interval includes
its own locks and database transaction. Neither directly attributes an inner
lock or filesystem cause. No node/account/session/project identifiers, request
payload, capability, repository path or error text is added. Correlation uses
the existing request timestamp. Info-level operation creates no timing marks.

Admission still runs under the original broker lock with the same inputs and
authority callback. Log I/O occurs after the callback and lock release. There
are no deadline, authorization, concurrency, retry or admission-result changes.

Local race controls require an independent real broker snapshot to complete
while the diagnostic log sink is deliberately blocked. Moving that same log
flush under the broker lock makes the control fail. Cancellation observation
does not suppress the authority callback; callback error identity is preserved,
and the log field whitelist contains only the fixed diagnostic metadata. The
info-level control preserves callback/error behavior without writing a timing
record. Focused original coordination/session/HTTP race suites and vet pass.

The native Windows repetition workflow retains all eleven existing cases and
adds the original lost-HTTPS-reply case that exposed a later #844 setup failure.
Each case still requires ten actual passes, with the same fail-fast behavior,
concurrency and job deadline. Original five-second child and twelve-second
fixture deadlines and all original assertions remain unchanged. Hosted native
results and complete current-source checks are pending. A diagnostic or later
passing run does not repair or close the original failure.
