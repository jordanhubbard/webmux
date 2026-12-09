# Receiver controller and authenticated custody commands

Issue [#1049](https://github.com/jordanhubbard/webmux/issues/1049), after
`fef654f49b529348e5bc797817d78d436c4e0999`. Production migration remains approved,
but disabled and undeployed while the remaining integration/acceptance is open.

The receiver controller now connects the durable preparation permit, verified
import, independent supervisor, official-native paused continuation, immutable
managed claim/original-task alias, source custody permission and native activation.
It records cumulative continuation accounting privately before publishing its
ledger digest. That exact synced receipt can be reopened after the live workspace
changes; it is not reconstructed from reset native counters or a mutable workspace.
Observation/failed enrollment closes local connections without killing execution.

A fresh preparation attempt may launch once. Recovery verifies the existing
supervisor's exact retained launch and connects through read-only kernel
observation; it creates no launch metadata or helper and never recreates Domain
stop authority. Missing or incomplete preparation remains retained. Successful
paused preparation can be read back and registered after a lost acknowledgement.
The receiver writes the source start authorization before native resumption.
Existing pending/active starts only read back the admitted goal; they never send
another resume. Source running confirmation publishes ordinary native access.

The source captures its exact destination peer/node/account/TLS route at handoff
begin. Source `ready`, `authorize` and `running` requests contain identifiers only.
The source pulls a receiver projection over that pinned reverse HTTPS channel,
validates the original task/checkpoint/accounting/scope and obtains paused/start
observations from the receiver's private native adapter. No caller-uploaded native
readiness/start proof is accepted. The receiver endpoint is restricted to its
original source node/account and the separate migration permission. Repeated
source commands return retained state rather than another transition or peer
probe. Control requests have an eight-second timeout; archive transfers have
a two-minute timeout. These settings do not restart a job on timeout.

The HTTP server's Linux adapter now supplies the real profile-3 enrollment,
mode/owner/privacy guards, reserved HTTPS import and peer authority to this
controller. Preparation installs quarantined managed routing. This is backend
wiring, not an enabled public migration-intake or evaluator placement loop.

## Validation and practical limits

`TestOfficialDestinationControllerReconcilesWithoutNativeReplay` passed on
Meateater in **5.42 seconds**, using official Codex 0.174.0 and the deterministic
provider. The new controller itself performed fresh preparation, reconciled a
lost preparation reply, retained native start permission, handled a discarded
running report across ledger/observer restart without another inference and
reopened its pinned accounting after native tools changed the workspace. One
accepted, independently validated result still closed the unchanged original task.
This fixture uses separate source/receiver ledgers on **one physical host** and a
local trusted source-authority adapter, not the peer transport.

Separate source-command tests use real HTTPS with isolated receiver projections:
wrong task/owner/goal, premature/unobserved start, authorization and malformed
replies leave source custody intact. Valid readiness/start transitions preserve
the original task; lost ready/authorization/running replies do not replay effects.
The receiver credential follows same-channel node proof. Native Linux tests on
Meateater also passed accounting receipt immutability and symlink/hardlink/FIFO/
partial-file refusal. Published protocol logs are test summaries with their own
hashes; receipts also retain full private log hashes.

Development race tests passed for HTTP (13.796 seconds) and coordination (8.791
seconds). Native Linux race tests passed for receiver, source, supervisor and
coordination. The initial combined harness failed to set up codexruntime because
its existing tests import storage; that harness omitted storage/YAML. The failure
receipt is retained. Adding those test dependencies without product/test changes
allowed the codexruntime race suite to pass separately in 9.831 seconds; the four
already-passed packages were not repeated. The final observation-close cleanup
change was subsequently vetted and the official-native fixture rerun successfully.
Linux vet and Windows AMD64 HTTP compilation pass. No universal gate is added.

Remaining: final-result transport and source validation/acceptance orchestration;
production migration intake and persisted policy/UI/API/evaluator activation;
source terminal retirement/recovery, managed activity fan-in and remote-authority
steering forwarding; portable linked-worktree export; actual already-running
multi-host fault acceptance, review, merge, release and five-host deployment.
Fast completion before a running acknowledgement must take the pending-to-result
path; an unknown/paused native start must not be replayed. Eligibility must remain
explicit for unmanaged, remote/service-manager work and global/shared native
homes. These tests do not qualify those cases or establish a fleet speedup.
