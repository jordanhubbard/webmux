# Windows reservation-recovery reply barrier (#834)

The original three-second reply barrier remains required and unexplained. A new
native Windows failure on dependency PR #892 reproduces the same `new-grant`
control before any peer reservation RPC is entered. It does not attribute the
failure to that frontend dependency update or establish the cause of the original
#834 run.

## Preserved native observation

[Windows job141979652509](https://github.com/jordanhubbard/webmux/actions/runs/46456172362/job/141979652509)
runs Go1.27.4 on Windows AMD64. Its actual checkout is merge
`ae505b17f0db6804f01526fc09330a418be80462`, combining dependency head
`e6f12595799f52aaf5dbbb8ee5afc05ac7ef70fa` with main
`edec32312627b0172d652466ad1beffbd5ce5395`. The Go source tree matches that main;
the dependency PR changes the frontend React plugin manifest and lockfile.

`TestCoordinationSharedReservationRevocationDuringRecovery/new-grant` fails its
unchanged three-second barrier with `statusRPCs=0`, `admitRPCs=0`,
`heldEntered=false`, `heldReturned=false`, `earlyHTTP=0`, and
`result=not-completed`. The foreground request, identified by server-generated
request number `1796055508431700000`, finishes initial admission at209ms and
enters `shared-resolution-begin`. No remote reply is being held at the failed
barrier. During fixture teardown the request exits shared resolution at4580ms
with `session coordination is closed`. That cleanup outcome does not explain
which operation delayed the request before the barrier expired.

The complete57,589-byte failed job log is retained privately with SHA256
`fc122be8892de85be7b10c811149bc504c90c8d29970e9da2c285d015433fffe`.
No unchanged job was retried, deadline extended, or assertion weakened.

## Resolution diagnostics

The existing request phase logger now marks begin/end boundaries around durable
intent lookup, saved peer selection, the source snapshot, Git binding refresh,
pre-admission authorization, current peer revalidation, and each actual status
or admission RPC. A failure can therefore distinguish a wait before transport
from a remote response wait. Existing request correlation and validated trace
handling remain unchanged. Phase names are fixed constants; they contain no
capability, account, session, endpoint, project path, or operation payload.

Callbacks execute before or after operations, outside their broker/ledger critical
sections. A new real-peer control acquires a broker snapshot from every callback,
then verifies one actual admission and recovery through one status request with
the same fencing token and record. The original reservation recovery tests and
all original three-/six-/twelve-second budgets remain unchanged. These additions
measure a future failure; they do not repair #834, establish the exact historical
cause, or satisfy complete #803/#816 acceptance.
