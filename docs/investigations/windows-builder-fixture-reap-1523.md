# Windows ARM64 canonical builder fixture reap failure (#1523)

## Observation

The archive-only candidate #1516 at head
`178b8d9f855e841d8fdfc9bf4d016d4aae72cf88` failed one Windows ARM64 server and
ConPTY job
([job 152269578668](https://github.com/jordanhubbard/webmux/actions/runs/49464525733/job/152269578668)):

```text
TestCanonicalBuilderLinksMetadataIntoRunningServer (21.40s)
main_test.go:153: owned fixture server did not reap
```

The candidate changed only archive documentation and Git recovery data. The
job was retried once at the same head. This note does not treat one native
observation as a confirmed cause.

## What that head could and could not distinguish

At `178b8d9f` the fixture read the server's stderr through
`exec.Cmd.StderrPipe`, with a scanner goroutine running alongside `Wait`. The
cleanup ignored `Process.Kill`'s result and reported only the generic
"did not reap" message after 5 seconds. From that output we cannot tell these
cases apart:

1. `Kill` (`TerminateProcess`) failed, so the server kept running.
2. `Kill` succeeded but the process had not exited 5 s later. Windows
   termination is asynchronous.
3. The process exited, but `Wait` had not yet returned.
4. `Wait` returned shortly after the 5 s deadline. A slow reap and a server
   that never exits looked the same.

## Changes already on main

Commit `67aa5baa` (PR #1525, merged after `178b8d9f`) replaced the stderr pipe
with a regular file and reports `Kill`'s error. With no copy goroutines,
`Wait` now blocks only until the process exits, so a pipe or output handle
held by a child process can no longer delay it.

## This change: bounded exit and wait evidence

The cleanup is now `reapOwnedFixture` (`webmux/server/cmd/build/fixture_reap_test.go`):

- It keeps the original **5 s** reap deadline. Any outcome other than a reap
  within that deadline is still `t.Errorf`, so a late reap counts as a failure.
- When the deadline expires, it probes the native process state:
  - On Windows it calls `OpenProcess(QUERY_LIMITED|SYNCHRONIZE)`,
    `WaitForSingleObject(0)` and `GetExitCodeProcess`, giving
    `running`, `exited(code=N)`, `absent` or `probe-error(open win32=N)`.
  - On Unix it uses `kill(pid, 0)`, giving `present` or `absent`.
- It then watches `Wait` for at most **10 s** more. It reports either
  `wait=returned-late after=<elapsed> waitErr=<err>` or `wait=pending`, then
  probes the state again.
- The failure message also includes `kill=<err>` and the last 2 KiB of the
  server stderr log. The log is in the test's temp directory and contains only
  the fixture server's own startup lines.

How to read a recurrence:

| Evidence | Attribution |
|----------|-------------|
| `kill=<non-nil>` and `stateAtDeadline=running` | `TerminateProcess` was refused. |
| `kill=<nil>` and `stateAtDeadline=running`, `stateAfterGrace=running` | The server did not exit. Real shutdown or termination regression. |
| `stateAtDeadline=running` and `wait=returned-late` | Termination was slow. Compare `after=` with the 5 s deadline. |
| `stateAtDeadline=exited(...)` and `wait=pending` | The process exited but `Wait` was blocked. Runtime or handle issue, not a server issue. |

The server assertions, readiness deadline (15 s), HTTP checks and the 5 s
cleanup deadline are unchanged.

## Verification

- `TestReapOwnedFixtureClassifiesOutcomesWithoutMasking` covers these cases:
  a prompt reap and an already-exited process pass; a `Kill` error, a server
  that never exits and a late reap each fail with the matching evidence.
- `TestReapOwnedFixtureStopsRealChild` kills a real child process and checks
  that it is reaped inside the deadline, with the native state `running` or
  `present` before the kill and `absent` or `exited` afterwards.
- `GOOS={linux,darwin,windows} GOARCH=arm64 go vet ./cmd/build` passes, and
  `GOOS=windows GOARCH=arm64 go test -c ./cmd/build` compiles.
- `go test -race -count=3 ./cmd/build` passes on Linux.

A native Windows ARM64 recurrence will now report one of the rows above
instead of the bare "did not reap" message.
