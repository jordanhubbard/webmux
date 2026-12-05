# Native peer execution and explicit owner reviews

Historical source checkpoint for retained commit8206d2ab under #816. The current
961 port and its qualification are recorded separately in
[native-owner-reviews-961-2026-12-04](native-owner-reviews-961-2026-12-04/README.md).
This original record does not assert service activation or
physical iPhone acceptance. Existing native daemons and receiving credentials
are preserved.

An installed Codex 0.174.0 executable was exercised under a fresh private home
with a deterministic loopback Responses provider and no API credential. The
fixture waits for a completed seed turn and persisted marker before unloading.
It observes native queue admission, a real human-command approval request,
a delayed offered Cancel, and an independently observed interrupted turn. A
new exact queue/start then produces a completed turn with its own persisted
assistant marker. The canceled command never executes. The native service may
subsequently process other already-admitted queued items; this was observed and
is not a bridge retransmission.

The native service deliberately avoids its normal queue wake while agent status
is Interrupted. Queue admission alone therefore did not fulfill a fresh execution
request after cancellation. The receiver now makes at most one native start of
only the item acknowledged by that new queue/add. Native idle/active validation
and permissions remain authoritative. No old input is reconstructed or resent,
and no status, receipt, duplicate or reconciliation route starts queued work.
Admission, attachment and start outcomes are reported separately. Optional
observation failure cannot erase a known admission.

Unloaded targets can also have a materialized queue despite another native
writer. Only an exact native target-lookup failure requires import before a
new instruction. Unsupported queue inspection is not a writer-acquisition gate.
Owner/private exclusions and ID/creation/cwd checks remain in force.

Native command, file, permission and input questions have bounded opaque
registrations bound to one native connection. The receiving adapter declares
human-review support and subscribes to the exact target. A real question can
outlive an ordinary RPC deadline without reusing that RPC's correlation slot.
Capacity retires the connection rather than evicting a consumed unresolved ID.
Strict offered-result schemas, a consumed-before-write latch and changed-result
conflicts prevent duplicate native responses. Socket submission and a native
resolved event are separate observations; neither asserts execution success.

The fixed review endpoints are:

- GET `/session-access/v1/runtimes/codex/sessions/{id}/reviews`, with bounded cursor
  pages under the common response limit and fresh owner/private checks.
- POST `/session-access/v1/runtimes/codex/sessions/{id}/reviews/{review}/response`,
  with the exact observed registration binding and explicit native result.
- The corresponding one-hop `/peers/{peer}/runtimes/codex/...` routes preserve
  receiving identity and grant checks. No arbitrary daemon RPC is exposed.

Reads require session.read; replies require session.respond separately from
session.message. Existing owner/controller enrollment is the only intended
activation delta. Generic HTTP runtime profiles do not advertise these routes.
Post-attempt authority cuts suppress captured question content, while original
response latches remain consumed. Receiver retry delays survive one-hop reads.

Full native adapter, HTTP API and protocol Go race suites pass. Dedicated checks
cover native execution, duplicate original and receipt reads, pre/post-write
identity/private cuts, delayed native questions, one-hop replies, changed-result
conflicts and separate response scopes. Windows HTTP and Darwin native compile
checks and packaged candidate assembly are tracked separately. Real phone
approval, sustained voice and productive work remain acceptance requirements.

The final race run passed all three changed package surfaces: codexruntime,
httpapi and sessionprotocol. A separate final native executable probe passed in
9.15 seconds with codex-cli 0.174.0, SHA-256
`33a9518a5c8a23bb9e6706f57dae81db0dd48c2f7defd024edb3e060411806f7`.
Windows amd64 HTTP API and Darwin arm64 native adapter cross-compiles passed;
these are compile checks, not native execution on those platforms. Private
source pins and logs remain outside the repository. No daemon was modified or
restarted, and no source has been published by this qualification.
