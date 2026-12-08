# Managed conversation routing qualification

The #1049 backend now retains an immutable private claim for each kernel-owned
managed Codex conversation. It records the native thread and incarnation,
process birth, executable checksum, socket and execution domain. Only the local
launcher adapter registers a live worker after fresh native owner enrollment and
an exact single-loaded-thread check. Public APIs do not accept ownership proofs.
Claims survive WebMux restart and terminal/coordinator mode changes; corruption,
changed provenance and duplicate ownership are refused.

The existing Codex catalog now routes per-conversation reads, messages, task
observations, reviews, transcript/evidence access and coordinated steering to its
claimed endpoint. The account's shared daemon remains the endpoint for ordinary
unmanaged work. Inventories replace shared-history ghost rows with observations
from the actual owner. Missing, stopped, changed or unenrolled managed endpoints
never fall back to loading the same history on the shared daemon. Their absence
makes aggregate coverage partial. A shared-daemon outage leaves live managed
work accessible, with partial aggregate coverage.

Routing revisions and native guards retain fresh owner grants and reservation
privacy checks. Changed owner profiles invalidate the old binding; explicit fresh
enrollment may restore routing to the same verified worker without restarting
it. Retained steering closures recheck routing when dispatched. The durable
handoff ledger additionally refuses ordinary messages, review responses and
coordinated mutations from the source domain after handoff begins, including
across restart or a switch to terminal mode. Read-only observations remain
available. WebMux shutdown closes observations without stopping managed jobs.

The actual official Codex 0.174.0 qualification passes on Meateater with two
app-servers sharing one fresh private native home. Both start with empty loaded
sets and have distinct kernel peers and execution services. They create separate
paused goals and route reads/tasks to the exact owner. Profile re-enrollment
invalidates old views without restarting either worker. Freezing and stopping
the first leaves the second's goal readable; the stopped conversation cannot
use the shared daemon. No model request, real account credentials, production
session or agent binary replacement is involved. The independent shared-daemon
fallback behavior is exercised with a test catalog; the owned native endpoints
and process containment are real.

Full HTTP, coordination and native-runtime race suites pass. The HTTP suite
completed in 544 seconds; it was run once for this candidate. Focused routing
and 32-row pagination race tests pass after the pagination fix. Windows AMD64
cross-compilation and focused vet pass. The actual
native test is opt-in, not a new universal release gate. `receipt.json` retains
production-source hashes and native qualification binary/log hashes.

## Remaining work

The persistent claim is not source-stop proof, a start permit or task completion.
After a WebMux restart, a claim currently blocks shared-daemon fallback until a
verified live binding is reattached; automatic reattachment remains unfinished.
Managed launch registration is available to the controller but is not yet
activated by production migration policy. Interactive terminal attachment still
needs handoff input fencing; the ordinary API fence is not a claim that all
external native clients are blocked. Managed activity notifications also still
need fan-in alongside the shared daemon's hints.

Checkpoint transfer/controller integration, portable linked-worktree export,
independent durable source-stop reconciliation, destination native continuation
with original task custody and remaining budget, accepted original-task
completion, policy UI/API and actual multi-host failure/restart acceptance remain
required before production activation. Production approval is recorded. This draft has not been deployed.
