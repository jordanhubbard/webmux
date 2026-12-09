# Managed native observation recovery

The #1049 catalog now automatically reattaches to existing managed workers after
WebMux restarts or loses a native connection. A read-only execution Observation
is deliberately separate from the original execution Domain: it has no Freeze,
Stop or receipt methods. A reattached ManagedWorker has no execution-domain
control capability. Reopening a cgroup cannot reconstruct lost stop authority.

Reattachment checks the retained boot, service invocation/policy, cgroup device
and inode, populated/unfrozen state, same-owner protected socket, actual kernel
peer PID/process birth and executable checksum. The native home must match the
retained account location. Fresh enrollment, privacy reservations, exact loaded
thread identity and native incarnation are revalidated before publishing access.
It initializes a native control connection and reads metadata; it never launches,
loads/resumes a thread, edits a goal/budget, thaws a group or copies credentials.
Changed identity, frozen/empty sources and missing evidence remain unavailable.

Recovery runs outside registry locks, in serialized bounded batches, with a
2-second request budget and at most eight attachment attempts. Directly requested
sessions are prioritized. Failed probes back off for 30 seconds; fresh owner
profiles may retry without inheriting the old enrollment's backoff. Healthy
connections are reused. Existing handoff input fences remain in the ledger.

A missing shared daemon can bootstrap a managed-only view with a stable runtime
generation. Probing a hung shared endpoint is limited to 500 milliseconds so it
cannot consume managed recovery's request budget. Later probes may restore the
shared catalog and refresh its generation. Shared coverage stays partial until
then: legacy clients receive the existing coverage-unavailable refusal; clients
that negotiate coverage v1 receive the owned rows plus explicit partial status.
The qualification initially omitted this negotiation and correctly received 503;
the fixture now verifies both protocol behaviors without weakening the guard.

## Evidence

Actual official Codex 0.174.0 qualification passes on Meateater. Two dedicated
app-servers retain their paused goals across closing the old WebMux server and
starting a new server instance on its original store. The native processes stay
alive throughout. Authenticated HTTP recovers both original tasks while the
shared account daemon is deliberately absent. Native incarnation, original goal
revision, usage counters, token budget and persistent ownership remain unchanged.
The same exercise refuses changed PID, process birth, executable checksum, native
home and invocation, and verifies that reconnecting cannot recover stop authority.
It uses no model requests, real account credentials or production sessions.

Deterministic observation checks pass on Linux AMD64 (Madmax) and ARM64 (Sparky):
changed unit/invocation/boot/device/inode/policy, inactive/non-transient services,
failed manager reads and frozen/empty/unknown-freeze objects are refused. Fast
read guards use the pinned descriptor without another manager call or writes.
Focused HTTP/native/coordination race tests, bounded/prioritized recovery tests,
Windows AMD64 HTTP cross-compilation, vet and diff checks pass. Receipt hashes
are recorded in receipt.json. These are change qualifications, not new universal
release gates; the previous full HTTP suite is not repeated for every iteration.

## Remaining scope

This proves recovery of native observation on the same system boot, using a new
WebMux server instance in the test process and independently running official
native processes. It does not prove an OS reboot, restoration of a dead coding
worker, active-work multi-host continuation, or supervisor stop-witness survival.
Source stop authority still needs an independent durable lifetime witness and
receipt reconciliation. Frozen handoffs cannot be resumed by this reader.

Managed activity-hint fan-in, interactive input fencing, controller checkpoint
transfer/portable linked-worktree export, destination continuation with original
custody/accounting and accepted completion, persistent migration policy UI/API,
and actual running-job multi-host failure/restart acceptance remain required.
A native-profile rollback guard is also required before production managed launch
so older servers cannot ignore managed routing claims. Production migration is
already authorized, but this draft remains disabled and undeployed.
