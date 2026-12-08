# Existing-work handoff: execution ownership and durable source freeze

This is prerequisite evidence for #1049, not acceptance of cross-host migration.
The destination continuation/controller is not implemented or enabled by this
change. Production migration has owner authorization; the fleet remains on
v1.8.1 while the complete handoff is developed.

The earlier native qualification found a detached child surviving both a
successful Codex command termination and an empty native background-terminal
list. The new `executiondomain` package starts a **new dedicated worker** in its
own transient Linux user service, independent of WebMux and shared tmux servers.
It retains the originally populated `cgroup.events` file descriptor, the boot,
unit invocation and kernel-object identity. A positive manager stop followed by
empty/offline readback of that held object produces a source-stop receipt.
Missing paths/PIDs, a lost stop response, changed invocation, reboot, a replaced
pathname and an already closed descriptor cannot produce that receipt. A
possibly issued stop is never blindly retried. Receipt persistence is the
controller's responsibility before destination admission.

The real-kernel opt-in test passed on both Sparky (Linux ARM64) and Madmax
(Linux AMD64). On each, one service and its detached `setsid` child stopped while
a second new service's child continued incrementing its counter. The test also
verified each process's actual cgroup membership. All fixture services stopped;
no production session, CLI binary, credentials or provider was changed. Private
logs contain the specific boot/unit identities; `receipt.json` retains hashes
and the bounded conclusions. This test uses no inference and causes no memory
pressure.

The task ledger now retains a handoff freeze in the original task transaction
before issuing one checkpoint permit. It preserves the original goal/scope,
authority and source custody, fences the ordinary review lease, then binds the
checkpoint and separate goal/accounting digest before issuing one stop permit.
Only a matching source-domain receipt advances it to `source-stopped`. No
transition here admits or starts destination work. Replay returns retained
metadata, never another effect permit. Task schema 2 prevents older servers
silently discarding this freeze during rollback.

Tests verify restart/lease expiry, concurrent intents, native-incarnation
rebinding, changed checkpoint/domain/fence, missing/future proof, foreign owner,
lost replies and unresolved native dispatch. A source with active delegated
work is refused, since a local group does not contain that work. A frozen parent
cannot make new work proposals or local/peer admissions. Existing task/peer work
and native HTTP tests also pass.

## Limits that remain requirements

- An existing unowned process tree cannot be adopted and retroactively proved
  complete. New worker-launch integration must establish ownership first.
- This is cooperative local lifetime containment, not an adversarial sandbox.
  Explicit cgroup/service-manager escape, SSH/remote/background work outside the
  owned domain must independently disqualify a source. Mac/Windows currently
  report this domain mechanism unsupported.
- Losing the live verifier before its receipt is durably recorded freezes the
  handoff. Missing processes after restart do not resolve it. Supervisor receipt
  persistence/reconciliation remains controller work.
- Source checkpoint creation/sealing, dirty/non-Git context transfer,
  destination readiness and continuation, accounting linkage, completion of the
  original task, full failure injection, UI/API policy and production activation
  still need their own integrated validation.

## Reproduce the kernel boundary

On an isolated Linux cgroup v2/user-systemd account, from `webmux/server`:

```sh
WEBMUX_QUALIFY_EXECUTION_DOMAIN=1 go test ./internal/executiondomain -v
```

The test creates only UUID-named private services and tiny temporary counters.
Without that variable it runs the deterministic denial/replay tests and skips
the real service exercise. Do not turn this into another universal release gate.

Kernel semantics: [cgroup v2 membership, removal and populated events](https://docs.kernel.org/admin-guide/cgroup-v2.html),
[systemd control-group stop](https://www.freedesktop.org/software/systemd/man/latest/systemd.kill.html).
