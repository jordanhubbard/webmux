# Independent execution supervisor

The Linux handoff backend now runs a separate WebMux supervisor user service.
It launches the checksum-pinned official coding executable in its own execution
service and retains the original kernel cgroup descriptors. WebMux HTTP/native
observers can disconnect and reattach without owning or recreating that stop
witness. The helper uses the WebMux binary; coding CLI binaries remain official.

A private launch record and exclusive launch markers prevent replay from creating
another execution. Freeze, checkpoint seal and stop bind the exact task, scope,
native incarnation and handoff fence. Intent is synced before effects. The helper
independently hashes and checks the selected capsule and goal/accounting binding
before sealing and again before stopping. Source children remain frozen until
kernel subtree kill and manager-confirmed termination. Stop is attempted once;
a lost response is reconciled through a durable verified receipt. A failed receipt
write can be retried without issuing another native stop.

The helper exposes no TCP listener. Its abstract Unix socket requires the local
owner UID from SO_PEERCRED and a random capability kept in owner-private files.
The client also checks peer UID. Capability values, provider credentials, goal
prose and workspace paths are absent from status. Bounded strict request decoding
rejects duplicate/unknown fields. This is a same-account local trust boundary;
root or a compromised service account can access its private files. It does not
replace WebMux API authentication or the authenticated encrypted inter-host mesh.

A read-only frozen observation guards checkpoint reads without a manager request
for every file. It cannot freeze, thaw, stop or create a termination receipt.
Losing the independent supervisor before its verified receipt leaves uncertainty:
stale running/frozen/sealed files cannot authorize destination execution, and
restarting the helper cannot reconstruct its witness or relaunch the source.

## Qualification

Real user-systemd/cgroup-v2 tests pass on Madmax (AMD64) and Sparky (ARM64). An
actual source counter and detached child stay frozen through capture and stop;
unrelated work continues. The controller disconnects and reconnects, discards a
successful stop reply, then recovers the exact durable receipt after helper
retirement. Killing the supervisor instead retains uncertainty and refuses
relaunch. Fault tests cover intent-write and receipt-write failure, ambiguous
stop, changed task/scope/fence/incarnation, missing/changed checkpoint, accounting
mismatch, thawing, wrong UID and missing capability. Native Linux AMD64 race tests
for the supervisor and execution domain pass using pinned Go 1.27.4.

Official Codex 0.174.0 on Meateater also passes observer close/reattachment,
unchanged supervision routing, independent freeze, actual selected native rollout
plus original goal/accounting and unfinished workspace capture, sealing and
verified stop. This private fixture uses a paused goal, no inference and no
production credentials or existing sessions. It proves no active model turn,
destination migration or completed task. Binary/log hashes are in receipt.json.
Targeted native/coordination/HTTP race tests, vet, main entry tests and Windows
AMD64 cross-compilation pass. These opt-in qualifications add no universal gate.

## Remaining integration

The managed registry retains the supervisor ticket, but production launch and
handoff controllers are still disabled. Source-ledger reconciliation, destination
continuation with original scope/custody/accounting and accepted completion,
interactive input fencing, activity fan-in, native-profile rollback protection,
portable linked-worktree export, policy UI/API and actual active-job multi-host
failure/restart acceptance remain required. No production deployment is claimed.
Production migration remains authorized; no further approval is required.
