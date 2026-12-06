# Coordinator hardware observations

Agent coordinator mode samples local hardware every 15 seconds, independently
of provider health. Terminal mode starts no collector and refuses the hardware
API. `GET /api/coordinator/hardware` requires ordinary authenticated server access;
agent capability views include the cached observation without probing. The
reviewer receives local hardware context only when there is existing work.
Changing hardware counters or peer-summary timestamps enrich the next review;
they do not trigger extra model calls on unchanged session evidence.

Every sample has an observation time, expiry (45 seconds) and per-measurement
source. `value: null` means unknown. Numeric zero means measured zero. A missing,
unsupported, future-dated or expired sample cannot establish available capacity.
The resource inspector in the evaluator pane expires independently of requests.
An unavailable model does not hide the inspector or stop terminal processes.

On Linux the collector reads bounded kernel interfaces for CPU utilization
(counter interval), load, RAM, memory PSI, swap allocation/activity and the
filesystem holding WebMux storage. The first interval/rate sample is unknown.
On macOS it uses fixed sysctl/vm_stat/iostat queries and statfs. Available memory
is conservatively free pages, with the source labeled accordingly; Linux PSI has
no fabricated macOS equivalent. NVIDIA driver queries supply GPU identity,
utilization and VRAM. Driver-unavailable values and other GPU types are unknown.
Windows currently reports platform/CPU count and NVIDIA observations where
available; unsupported kernel metrics remain unknown. CPU count is logical CPUs,
not an allowance to launch that many jobs. These are host observations, not
container quotas or enforced resource allocations.

Only the fixed WebMux storage filesystem is queried. No model, browser or peer
can choose command arguments or filesystem paths. Commands share a three-second
deadline, a 64 KiB output budget and bounded wait after cancellation. Readers use
a cache and do not wait for a hardware subprocess. Hardware output contains no
process names, command lines, absolute storage paths or credentials.

Existing pinned-TLS coordination grants can receive the local cached hardware
observation alongside an authorized, verified project summary. An unrelated
project selector gets no hardware. A receiver validates shape, numeric bounds and
expiry; the reviewer strips stale hardware before using a peer summary. Peer
observations never recursively export another node's data. Hardware cannot
authorize access, create a task, reserve resources or migrate an existing job.

Tracked by #1006 as an evidence milestone of #1004. Exclusive steering ownership,
capacity reservations tied to actual admission, placement adapters and verified
handoffs remain separate acceptance requirements in
[the implementation checklist](coordinator-mode-plan.md).
