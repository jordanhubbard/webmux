# Reservation reply phase evidence (#834)

Original Windows run46322045848, job141532152017, source1b5d15b4 fails
`TestCoordinationSharedReservationRevocationDuringRecovery/new-grant` at its
unchanged three-second held-reply barrier. The original fixture/production Go
source was unchanged by the unrelated Linux keyring candidate. The
[original excerpt](original-windows-excerpt.log) is retained; nearby TLS
negative-control output does not establish this failure's cause.

The diagnostic change adds only atomic phase/call counters and failure-only
observation of an already-completed local response. It records remote status
and admit call counts, entry/return of the held handler, early HTTP code and an
allowlisted result-status label. It never logs capabilities, request/response
bodies, configuration or account material. The original timer, failure
assertion, remote admission, revocation, durable uncertainty and stale-grant
refusal controls remain unchanged.

All three original Linux race subcases pass and vet passes. A private Go overlay
removes only the held-reply notification: the original three-second barrier
fails and records one admission, entered/returned remote handling and no early
local response. This verifies that the new failure evidence distinguishes that
phase; it does not reproduce or attribute the Windows failure. No deadline is
extended, no error is suppressed, and the failed original run is not retried
unchanged. [Source/control identities](candidate.json) retain the boundary.
Native Windows qualification and causal diagnosis remain open; this diagnostic
PR must not close #834 or the parent #816.
