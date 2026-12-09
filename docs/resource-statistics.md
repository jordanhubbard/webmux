# Resources and steering

The menu bar has **Resources** and **Steering** toggle buttons with icons and a
visible pressed state. Clicking an active button hides its floating panel; the
panel’s close button and Escape also hide it. These are modeless overlays:
neither reserves an inline strip nor resizes the session grid. Opening one
hides the other. The independent reviewer and its draft remain alive while its
panel is hidden; server steering does not depend on the browser view.

Optional MAC/Hermes discovery and connection status is under **More → MAC /
Hermes**, rather than a permanent banner above the grid. Discovery confirms an
advertisement, not an authenticated reader connection. MAC owns its host-local
service, authorization and peer communication; WebMux does not bypass these
boundaries or send a remote hub credential to a discovered endpoint.

## Dashboard

Resources contains every configured cluster node on a single page, or just the
local node on a singleton. Each node shows four historical line charts on the
left and four live stacked bars on the right: CPU, memory, network and disk I/O.
The shared history selector offers the last day, week or month (30 days).

CPU bars show busy/idle percentages; memory bars show used/available capacity.
Network bars stack receive/transmit rates, and disk bars stack read/write rates.
Their scales use the largest displayed rates; link and disk capacity are not
inferred from traffic. Select an individual network interface and disk device to avoid
adding physical and virtual layers together. Loopback interfaces and Linux
loop/ram devices are omitted; up to 16 of each are exposed per sample.

Unavailable values are not zero. First intervals, resets, suspensions and missing
measurements produce gaps. Old live measurements are explicitly marked stale.
Historical values are interval means, separate from the current measurement.
A newly installed server cannot show historical data it has not recorded.

## Collection and persistence

Collection is a core terminal service in either operating mode. It needs no
LLM connection. Pinned gopsutil collectors measure the host approximately every
15 seconds. Each server stores measurements in the official embedded Prometheus
TSDB at `data/resources/` under its private WebMux home. The engine supplies its
write-ahead log, restart replay, block storage and compaction; no external
monitoring service or database credential is required.

Time retention is 45 days. Block retention is capped at 512 MiB; WAL, active-head
files and temporary compaction space are additional. This is not a hard bound
on total directory size. Storage belongs on a local filesystem, consistent with
Prometheus TSDB requirements. A database failure is surfaced in Resources and
server logs while terminal services and live collection remain available.

Day/week/month history uses 3-minute/30-minute/2-hour buckets, respectively,
with at most 512 points per node. Queries are bounded by time, result size and
concurrency and cached briefly. These are display aggregates, not replacement
samples written over the original observations.

## API and cluster security

`GET /api/statistics?range=day|week|month` requires an administrator and returns
`{nodes: [{id, name, history?, error?}], observed_at}`. History includes `range`,
`start`, `end`, `interval_seconds`, `capacity`, `samples`, optional `latest` and
`storage` (engine, persistence, retention and a bounded error code). Each sample
contains `at`, nullable `cpu_percent`, `memory_used_bytes`, `memory_total_bytes`,
plus `network` and `io` arrays. A device has `name` and nullable
`read_bytes_per_second` / `write_bytes_per_second`; these mean receive/transmit
for network interfaces. Omitting range selects the last day. Other intervals
are refused rather than permitting arbitrary database queries.

Peer history uses the configured verified HTTPS node identity and this
account’s fleet observation mapping. The private
`GET /api/federation/statistics?range=...` endpoint accepts an active coordination
grant over HTTPS and returns only its own history. It never recursively fetches
peers or activates agent coordinator mode. Native bridge/session-client
credentials cannot acquire host observation authority. The source rechecks
peer configuration after the request and discards withdrawn or replaced access.
Older nodes and missing grants remain visible with explicit errors. Payloads
exclude addresses, MAC addresses, private paths, process details and credentials.
