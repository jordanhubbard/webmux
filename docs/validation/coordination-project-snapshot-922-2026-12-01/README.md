# Native unrelated-project snapshot assertion (#922)

The original `ebf3f598` Windows AMD64 full-package concurrency/race invocation
with source timing enabled fails the unrelated-project TLS snapshot assertion.
The original message does not distinguish the fixed reply outcome from member
or claim counts, or report whether its three-second context expired. It does
not establish a data leak, timeout or underlying cause. The exact run/job,
toolchain, source and complete private-log digest are retained in the admission.

The assertion now reports only the fixed outcome, member/claim counts and a
context-canceled boolean on failure. It includes no identity, path, payload,
credential or raw error. The original predicate, three-second deadline, TLS
pinning, same-connection proof-before-credential, account/project isolation,
forbidden fields, package concurrency and complete native inventory are
unchanged. The original assertion passes once locally under race detection
with timing enabled. This is a diagnostic, without native attribution or repair.

At diagnostic source `0b9112b1`, non-test runtime source, Make and workflow bytes
equal `19887c4c`; the only runtime-tree difference is this failure message in
the test file. Later checked-main integration retains that source boundary.
Fresh current-source native diagnosis and complete acceptance remain required.
Original #844, #834, #913 and #921 findings remain distinct; all #816 gates stay
open. Raw native logs/artifacts remain private.
