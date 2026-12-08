# Managed native checkpoint pause qualification

The #1049 native adapter now has a typed status-only pause and exact-turn
interrupt for a dedicated, kernel-bound managed worker. The controller must
persist the one-attempt handoff intent and fence other input first. Ordinary
owner sockets retain their original restrictions: HTTP/model maps cannot select
these operations, replace a goal, change a budget or assert completion.

Before mutation, the adapter checks owner enrollment, fresh goal identity,
objective digest, original budget, non-regressing accounting, native incarnation,
exact turn and raw loaded-thread IDs. Even a privacy-hidden second conversation
or a truncated loaded page disqualifies the source. The managed role is installed
only after launch verifies kernel socket peer, executable, process birth and
execution domain, and that binding is rechecked immediately before each write.

After pause acknowledgement, independent reads must retain the same goal and
turn before interrupting. Delayed interruption is observed with bounded reads;
no mutation is resent. Ambiguous outcomes require controller reconciliation.
The returned accounting/objective snapshot is private, not a status API payload.
Native pause does not stop detached children or establish a filesystem boundary;
the execution domain must still be frozen through checkpoint capture.

Qualification with the actual official Codex 0.174.0 executable passes on
Meateater. A new private managed worker activates its goal against a held local
provider request, then pauses and interrupts the actual running turn. Readback
observes the original goal paused and the turn idle before the owned domain is
frozen and stopped. No production credentials, paid model or existing session
is used. This demonstrates source control, not destination migration. The
full native-runtime race suite, focused negative tests, vet and diff checks pass.
`receipt.json` records source, executable and test-log hashes.

Still required: managed registry/catalog and interactive fencing integration,
checkpoint transfer and linked-worktree export, independent durable source-stop
reconciliation, destination continuation and original-task completion, policy
UI/API, and actual multi-host failure/restart acceptance. Production migration
is authorized but remains disabled pending that work.
