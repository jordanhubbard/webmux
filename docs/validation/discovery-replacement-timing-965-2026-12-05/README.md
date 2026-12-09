# Replacement-port timing control (#965)

On unchanged production source `c8cb88b0`, a native Linux AMD64 kernel/transport
control observes the original publisher, replaces it with a new owned and
reachable TCP metadata port, and fails the original 20-second observation gate.
The new port first arrives 30.0007095 seconds after replacement, at the next
unchanged 30-second query. All owned resources close. The deliberate Go failure
and the later positive diagnostic remain separate in the [receipt](receipt.json).

The control uses two actual transport sessions on one physical multicast
interface, with a fresh DNS-SD service type. Other applications querying the
standard WebMux type cannot choose a favorable timing phase. Production Go is
unchanged; the overlay adds only this diagnostic test. It isolates delivery
from peer selection, TLS, account proof and persistence. It is not authenticated
application/two-host/fleet admission and does not uniquely recover the missing
per-attempt facts of the original `4aecd647` failure. Original native application
failures and passing standard-namespace lifecycle/refresh controls stay retained.

## Explicit reproduction

The [probe](probe_test.go.txt) is fixture data, outside normal Go test discovery.
The [preparer](prepare-overlay.py) creates a fresh private overlay and never
writes a Go file into the repository. There is no added default test skip.
Choose an assigned owned IPv4 address and its physical multicast interface;
keep those values and raw logs private. From the canonical checkout, prepare:

```sh
python3 docs/validation/discovery-replacement-timing-965-2026-12-05/prepare-overlay.py /absolute/fresh/private-output
```

Using the reported overlay/report paths, run from `webmux/server` with
`WM_PHASE_ADDRESS`, `WM_PHASE_INTERFACE` and `WM_PHASE_REPORT` set to the owned
inputs:

```sh
go test -race -overlay /absolute/fresh/private-output/overlay.json -run '^TestOwnedServiceReplacementTimingControl$' -count=1 -timeout=50s ./internal/discovery
```

The current transport deliberately returns a failing Go test after the original
20-second gate fails. Up to 15 more seconds of late-delivery diagnostics cannot
pass it. Accept the negative control only when its report confirms the original
publisher was observed, the replacement TCP endpoint was reachable, the new port
missed the gate, the next-query diagnostic succeeded and cleanup completed.
Another failure is not a verified timing reproduction. The report path must be
fresh; exclusive creation preserves existing evidence.

[RFC6762 sections8.1 and8.3](https://www.rfc-editor.org/rfc/rfc6762.html#section-8)
cover probing and announcements. A repair must preserve unique service and
system hostname ownership as well as identity, deadline and resource bounds;
this observation does not select or admit a product repair. Full #965/#631/#816,
all137 source requirements and all16 ordered release gates remain required.

The maintained fixture and preparer also reproduce the negative on committed
`769739b9`: replacement delivery occurs after30.001334225 seconds, with new TCP
reachability, the failed20-second gate, positive late delivery and complete
cleanup. Its Go exit remains1. Reusing the output directory is refused and all
existing file digests stay unchanged; no virtual Go file is created in the
repository. Production Go remains identical to the originalc8cb control.

## Reactive refresh candidate

The follow-up candidate requests a query only after a configured pinned peer's
existing endpoint fails verification. Requests coalesce across peers to at most
one extra query per second. Idle queries remain every30 seconds. Reconciliation
subscribes atomically to new candidate observations and checks them inside its
existing8-second round, retaining at most4 candidate probes and the original
TLS key, node, receiving account and compare-and-swap persistence checks.
Discovery-disabled policy cannot request a query. The native Bonjour browser
restarts its existing bounded browse session; the custom transport uses its
existing sockets and query writer. Neither path publishes unsolicited records.

The default transport control above must still produce its timing negative.
Using a separate fresh output directory, set `WM_PHASE_REFRESH=1` for the same
command to request a query after replacement. This positive control must observe
the new port inside the unchanged20-second gate and complete cleanup. It checks
transport delivery and request coalescing only; actual two-host authenticated
application migration and refusal controls remain separately required. Historical
negative source/log/fixture hashes remain in the retained receipts.
