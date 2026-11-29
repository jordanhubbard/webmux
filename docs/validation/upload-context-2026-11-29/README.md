# Separate upload acquisition and closed-service requests (#813)

The original native Windows failure was `upload_test.go:88`, the final assertion
that a closed service returns `os.ErrClosed`. The preceding bounded upload and
`Close` had succeeded. That final request reused the upload's one-second context.
`Store` checks request cancellation before service state, so an expired context
correctly returns `context.DeadlineExceeded` there. File synchronization, closure
and scheduling occur after the successful upload's final context check. Their
individual Windows timings were not measured; the failure locates the expired
request, not a proven gate leak or failed cleanup.

The repair gives the independent closed-service assertion a fresh request.
The original cancellation, cleanup, one-second successful acquisition and exact
closed-service assertions remain. A new deterministic regression verifies that
an already-expired request to a closed service still returns DeadlineExceeded,
and the next live request returns os.ErrClosed: neither cancellation nor closure
may be weakened to hide the timeout.

The retained controls insert only `<-live.Done()` immediately before the final
closed-service request, allowing the original one-second context to expire at
that boundary. The original test fails with the same error; the corrected test
passes. The original deadline is not extended. Package race tests pass ten
repetitions and vet passes. Windows AMD64 tests cross-compile; hosted native
Windows qualification remains required before merge. No production source changes.

See [receipt.json](receipt.json), the exact original Windows excerpt and both
controlled source patches/results. Full original job output remains private in
`.build/813/original-windows-job.log`; its SHA256 and canonical job URL are retained.
