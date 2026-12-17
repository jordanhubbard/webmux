# SSH recovery capability fallback (#719)

Refs #703, #710, #719.

## Observation

One isolated real-SSH four-session qualification fell back to an unprotected
shell before any model request. At the source it ran (`1ec19931`),
`prepareRemoteRecovery` ran the three-second capability probe with
`exec.CommandContext(...).Output()` and returned `false` without printing
anything. The only transcript evidence was the generic durability warning, so
timeout, DNS lookup, transport, authentication and server refusal looked the
same. A later probe with the same profile returned `1` in 290 ms.

## Reproduction (Linux, OpenSSH 10.2p1, private unprivileged sshd)

All of this ran against a private `sshd -D` on a free loopback port, with
private host and client keys. No shared daemon, user terminal, control master
or installed service was touched.

| Condition | Probe result |
|-----------|--------------|
| 4 concurrent probes, idle host | all `1` in about 96 ms |
| 4 concurrent probes, 96 busy loops on 24 CPUs | all `1` in 210–335 ms (similar to the observed 290 ms) |
| 30 concurrent probes (above default `MaxStartups 10:30:100`) | 6–8 fail in about 20 ms, exit 255, "Not allowed at this time" |
| About 20 earlier connections that closed without authenticating (keyscans or readiness checks), then 4 probes | **all fail in about 5 ms**, exit 255. sshd logs `penalty: connections without attempting authentication` |

Under heavy CPU oversubscription the probe still finished in a tenth of its
budget. The three-second deadline is not the plausible cause. A fast exit 255
caused by sshd admission control is. Since OpenSSH 9.8, sshd enables
`PerSourcePenalties` by default (`noauth:1`, `min:15`, loopback not exempt);
macOS ships it too. Connections that close before authenticating build up a
penalty, and once it crosses the threshold every new connection from that
source is dropped before the banner until the penalty expires. That fits the
data: one intermittent first-terminal failure followed by a clean probe later.
The original receipt has no phase detail, so it cannot prove this was the cause
of that specific run.

Without `-v`, the OpenSSH client reports this refusal only as
`Connection closed by HOST port N` (or `kex_exchange_identification: ...
Connection reset by peer` under `MaxStartups`).

## Change

* `probeRemoteRecovery` now reads SSH's stderr through a private pipe with the
  same read deadline as stdout, keeping at most 8 KiB. On exit 255 it maps
  that text to a fixed phase: host name lookup, TCP refused or timed out,
  network unreachable, host key verification, authentication refused,
  keepalive timeout, or *server closed the connection before authentication
  (sshd MaxStartups or PerSourcePenalties admission refusal)*. Raw stderr is
  never surfaced. A successful probe does not wait on stderr.
* The two remaining silent fallbacks in `prepareRemoteRecovery` (invalid
  execution-host identity and invalid recovery launch evidence) now print a
  fixed diagnostic.
* Unchanged: the three-second deadline, no retries, the explicit unprotected
  warning, and the ordinary SSH fallback.

## Verification

* `TestRecoveryCapabilityProbeAgainstPrivateSSHD`: real sshd, 4 concurrent
  probes return `1`. An unauthorized key reports `authentication refused`.
* `TestRecoveryCapabilityProbeNamesPerSourcePenaltyRefusal`: real sshd with
  `PerSourcePenalties noauth:20 min:15`. One unauthenticated connection makes
  the next probe report the admission-refusal phase.
* `TestFailedRecoveryCapabilityWarnsBeforeOrdinarySSHLogin`: the phase appears
  before the unchanged warning, and private stderr text is never shown.
* End to end with the real `webmux --browser-connect` against the private sshd:
  a healthy source got the signed provider packet and attached to tmux. A
  penalized source printed
  `SSH recovery capability check: SSH connection or authentication failed (exit
  255): server closed the connection before authentication (...)` followed by
  the unchanged warning and ordinary SSH.

## Operator guidance

If a qualification or user reports the admission-refusal phase, look in the
sshd log for `penalty:` or `MaxStartups`. Remove the readiness checks or key
scans that connect without authenticating, or add the qualification source to
`PerSourcePenaltyExemptList` on a private test sshd. Do not widen the probe
budget or add retries.

## Remaining

Native confirmation needs the next isolated macOS four-session qualification
to retain the new phase line if the fallback recurs.
