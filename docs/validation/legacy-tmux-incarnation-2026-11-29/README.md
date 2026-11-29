# Legacy tmux socket/session reuse: confirmed refusal gap

Current main `49a41320` accepts a bounded tmux attach command, but its socket and
session name do not establish the original server/provider incarnation. A native
Linux control replaced the private fixture server with another server at that
same socket and session name. The replacement provider had a different PID.
Broker restore attached it, failing the required refusal assertion in #464.

The #822 command-syntax fix remains valid: it prevents compound commands, missing
server startup and session-prefix fallback. Its positive same-server test does
not cover reused server identity. Neither the old Rig-specific tracker nor its
retained native identity requirement can be closed from that positive control.

The [receipt](receipt.json) binds the unchanged application sources, test source,
patch and raw failed output. The [control patch](refusal-control.patch) adds a
single native negative test without changing the #821 assertions or the
product. It uses only owned disposable tmux servers and native test-child
providers; cleanup verifies owned server PIDs. No authenticated model work runs.

To reproduce in a separate development worktree, apply the patch at repository
root, then run from `webmux/server`:

```sh
go test -race ./internal/session \
  -run '^TestNativeLegacyTmuxRestoreRefusesReusedServerIdentity$' -count=1 -v
```

On the recorded source, exit 1 with `automatic restore attached a replacement
provider through a reused socket/session name` is the observed defect. An absent
tmux binary, compile error, timeout or setup failure is not that reproduction.
The intentionally failing control is retained as a patch rather than installed
in the ordinary passing test suite. It must become a passing regression with the
repair; no product gate is waived.

## Required repair

Automatic attachment must bind the saved viewer to the original native server
and session incarnation, and compare that identity at actual attachment, so a
check/attach race cannot switch destinations. Existing records without sufficient
identity stay unverified; their socket/name cannot silently become proof. An
explicit owner review may select the currently observed destination, as already
allowed by #464, but must not masquerade as recovery of the original provider.

Preserve the existing viewer on stale/refused reconnects, original history,
provider/sibling survival, and exact-server positive restore. Cover same socket
with a new server, same server with a replacement session, changed metadata,
missing identity, explicit reviewed rebind, foreign owner, and replacement after
preview/before attach. The old-configuration, installed-upgrade, authenticated
native and supported-platform acceptance in #816 remain required.


## Separate input-timeout diagnostics

[#826](https://github.com/jordanhubbard/webmux/issues/826) retains a different
Ubuntu CI failure: an attributed input reply timed out in the positive #821
control. This change adds failure-only phase, state, native-client, pane and
bounded viewer-tail diagnostics to that existing control. It changes no success
condition, deadline, input, retry or skip. Four local targeted race controls pass;
that local pass does not resolve or attribute the original hosted timeout.


The #826 repair subsequently reproduced the early-input failure with a verified
Jammy tmux3.2a package and passed the original native control by queuing only
external tmux input until first native output. Queue-cancellation and ordinary
silent-terminal controls also pass. This separate input fix retains the reused
server-incarnation refusal failure; see the [input receipt](../legacy-tmux-restore-2026-11-29/input-readiness.json).

## Repair checkpoint

The original failure and patch above remain historical evidence. The
[owner-reviewed binding repair](../legacy-tmux-binding-2026-11-29/README.md)
adds a server-side incarnation guard, durable approval and a candidate publication
transaction. Its native replacement test now refuses attachment before the wrong
client is attached; disabling that guard fails the same test. This does not close
broader native-provider or release acceptance.
