# Native project context between coordinators

Tracked in #1014, within #1004/#1009. This extends read-only context; it does not
add remote steering, execution admission, placement or handoff.

A terminal broker is not the registry of all native coding work. A coordinator
also uses administrator-pinned task projects to select remote project summaries.
Pins are installed through verified source selection and remain owner scoped.
They authorize selecting context, not claiming that a job is present or granting
permission to send input. Native subjects are never inserted into broker
membership to make this work.

The existing explicit peer owner mapping, incoming coordination grant, pinned
node identity and end-to-end HTTPS remain required. Discovery creates no access.
`X-WebMux-Native-Project-Context: v1` opts into the additive native summary; older
clients retain their existing response behavior during mixed-version rollout.

The exporter examines at most 16 retained tasks in the selected owner/project,
under one three-second native-probe deadline. Each included task requires a fresh
enrolled native read and matching project, original subject, task revision,
conversation incarnation and scope kind. Changed, revoked, unloaded or
unverifiable work is omitted. The projection contains only an opaque ledger task
ID, runtime, scope kind, observed native state and pending-input flag. It exports
no objective, native conversation ID, filesystem path, key, capability, lease or
operation permit. A native state is not an execution-transfer acknowledgment.

Coverage is always explicitly incomplete and limited to enrolled retained tasks.
An empty list cannot establish that there is no competing work: unadopted,
unloaded and unverified conversations are outside the projection. Context carries
its observation time; the reviewer discards native facts older than 30 seconds
or from a future clock. Hardware may accompany a verified native-only project,
independently of optional terminal logging. It remains subject to its own
freshness and unknown-measurement rules.

Unavailable remote snapshots are also included as explicit incomplete context
for an already-active review, rather than silently disappearing from the model's
view. Neither empty summaries nor failed queries establish spare capacity.

Validation covers no-broker native projects, owner and project separation,
changed native tasks, absence/unknown coverage, Terminal-mode refusal, bounded
summary validation, mixed-version opt-in and existing TLS/grant refusal paths.
The isolated real Claude 2.1.337 controller qualification also verifies the
native project projection after receipt recovery and server restoration. Fleet
cross-host native evidence acceptance remains part of the final rollout.
