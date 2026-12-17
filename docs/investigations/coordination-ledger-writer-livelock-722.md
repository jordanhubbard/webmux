# Coordination ledger-writer wait livelock (#722)

## Observation

Native Windows run 45382215687 (job 138403865349) failed
`TestCoordinationLateSnapshotCannotResurrectRefusedScope`. The first peer
snapshot was not admitted within the three-second gate. That log cannot
attribute the stall.

## Local reproduction under comparable concurrency

Four concurrent `-race` test processes ran
`TestCoordinationLateSnapshotCannotResurrect*` with `-test.count=15 -test.cpu=1,2`.
7 of 12 processes failed. Every failure was in `peerPairHook` setup:
"automatically provisioned child did not reach the scoped API", with the
child's view timing out at `awaiting-response-headers`.

Phase records show three concurrent child `GET` views. They all reached
`admission-begin` at about 28 ms and left at about 5.2 s, canceled. Each one's
own admission work took about 1.6 ms. Temporary instrumentation showed:

- No ledger transaction held the writer for more than 1 s.
- Each stalled view looped about 3,600–4,100 times. It spent about 3.9 s in
  `WaitForLedgerWriter` and about 1.3 s retrying admission.

## Cause

`WaitForLedgerWriter` waited by briefly reserving the writer
(`writer <- struct{}{}; <-writer`). With several waiters, each probe made the
others' nonblocking `tryUpdate` see "busy". When a transaction released the
writer, Go handed the slot straight to a blocked waiter, so the next
`tryUpdate` failed even though no transaction was active. Concurrent scoped
views starved each other until their 5 s client deadlines expired.

## Correction

`ledgerDB` now closes and replaces a `released` channel each time the writer is
released. `WaitForLedgerWriter` waits on that channel and never occupies the
writer. No deadlines, budgets, TLS/account policy, or test assertions changed.

`internal/coordination/ledger_writer_wait_test.go` fails 3/3 on the previous
code and passes with the fix. The same concurrent stress then passed 720/720.

## Open

This livelock is the reproduced cause of the local setup stall. It is not yet
shown to be the cause of the native three-second snapshot gate miss. That needs
a native Windows run with this change. Keep #722 open until then.
