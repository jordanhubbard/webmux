# Resource statistics

Use **Show statistics** in the menu bar for one floating page containing the
local server and every configured cluster peer. **Hide statistics**, the close
button, or Escape returns to the grid. **Show reviewer / Hide reviewer** controls
the independent reviewer in the same way. These are modeless overlays: neither
resizes the terminal grid or reserves an inline strip. Opening one brings that
view forward by hiding the other; the reviewer draft and follow setting remain
mounted. Server steering continues while its panel is hidden.

Statistics are core terminal services and work in either operating mode without
a model connection. Each server uses pinned `gopsutil/v4` collectors to sample
host-wide CPU, memory, network and disk I/O every 15 seconds. No root agent,
container stack, Prometheus server, or browser-side OS access is needed. The
bounded ring retains 120 samples (roughly 30 minutes) in memory; server restart
clears it. Browser hiding does not stop collection. Collection has a three-second
context deadline and shutdown cancels the collector.

Network and disk I/O graphs select an individual interface or device. They do
not sum physical devices with bridges, device-mapper volumes, or other virtual
layers. Loopback network and Linux loop/ram block devices are omitted. Up to
16 devices of each kind are exposed, sorted by name. Memory is total minus
available memory, not the sum of process RSS. The first rate sample, a counter
reset, missing measurement, or long suspension produces a gap. Unavailable
measurements are never represented as zero; old observations are labeled stale.

`GET /api/statistics` requires an authenticated administrator and returns
`{nodes: [{id, name, history?, error?}], observed_at}`. A singleton has one local
node. History contains `interval_seconds`, `capacity`, and `samples`; each sample
has `at`, nullable `cpu_percent`, `memory_used_bytes`, `memory_total_bytes`, and
`network` / `io` arrays. Each device has `name` and nullable
`read_bytes_per_second` / `write_bytes_per_second` (receive/transmit for network).

Cluster reads use the existing verified HTTPS identity, account mapping, and
fleet observation credential. The private `GET /api/federation/statistics`
endpoint accepts only an active coordination grant over HTTPS and returns local
history only, preventing recursive cluster traversal. It does not activate the
agent coordinator or accept native session-client credentials. The source
rechecks the configured peer after the request; changed access discards the
response. Requests, response sizes, history shape, and concurrency are bounded.
No addresses, MAC addresses, private paths, process details, or credentials are
included. Older nodes and missing grants remain visible with an actionable error.

Coroot was considered. It provides substantially deeper observability, but a
separate collection and storage stack is unnecessary for this built-in,
cross-platform host overview. This implementation reuses an established
collector library and adds small SVG graphs; it does not implement tracing,
alerting, or a general monitoring platform. Existing external monitoring can
continue alongside WebMux.
