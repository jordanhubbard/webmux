# Recovery and exact visible-tab integration candidate

This isolated candidate combines the existing common-session foundation
(PR868 at00456cc302fb58ceea845dd82d526e1a6137373c), the browser presentation
component (PR924 at67ab93f666b177233c0c094f66b954392a1f0359), and the active
recovery branch (PR906, fetched at41bf6a214f303be3ddbe415ff021b4f4d6922ab8).
These are pinned source inputs, not claims that their complete acceptance gates
are closed. The original branches and their readiness remain separately owned.

The source merge reconciles coordination admission diagnostics through the newer
serialized admission helper. It keeps the validated opaque native-client request
trace in that helper's post-lock event, alongside its bounded internal request
ID and timing fields. The integration regression retains the original unique
correlation, broker-lock release, nonnegative timing and private-data exclusions;
it additionally rejects invalid correlation text. Diagnostic output does not
move into the broker or authority critical section.

The older presentation component's base pins cross-spawn7.0.6 and fails its
hosted dependency audit for GHSA-ghv9-86vm-4v8m. Current main and the recovery
input already contain7.1.2. This candidate includes that existing update.
It introduces no dependency-audit exception.

Recovery and presentation have separate authorities and receipts. Recovery
continues an authenticated unfinished native task under its original lifecycle
and checkpoint constraints. Completed, paused, blocked or unknown work retains
its documented manual boundary. Presentation consumes one explicitly granted
UI request for an existing exact session generation in a chosen owner-enrolled
document. An attachment is not a rendered tab, and a rendered tab is not task
execution or completion. An uncertain UI claim never authorizes another tab or
native provider launch.

See [task recovery](../task-checkpoints-895.md) and
[visible-tab requests](../session-access/visible-tabs.md) for the complete
contracts, validation boundaries and remaining requirements. Combined-source
tests, exact-head/main CI, native/phone/provider/platform acceptance, cluster
ownership and takeover, review, release and managed fleet deployment remain
independent gates. Source integration does not qualify a MAC sandbox execution
profile or change grants, native profiles or running services.
