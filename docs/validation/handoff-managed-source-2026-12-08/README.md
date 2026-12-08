# Managed source launch and frozen checkpoint boundary

This extends #1049 source prerequisites. It is not a complete migration, a
production activation, or a claim that an existing unowned task was adopted.

The new Linux managed-launch backend starts an unmodified, checksum-pinned
Codex app-server in its own execution service. It keeps the account's native
configuration/authentication location; it does not copy OAuth state or edit
provider configuration. The native control connection must resolve through the
existing same-owner protected-endpoint checks. Kernel peer credentials then
bind its PID, process birth, actual executable image and cgroup to the new
service. A same-account socket by itself is insufficient. Closing WebMux's
observer does not terminate its coding worker. The launcher returns official
`--remote unix://...` attachment arguments; pane/catalog registration remains
controller integration work.

The actual official Codex 0.174.0 executable on Meateater passed owned launch,
conversation/paused-goal observation, changed PID/birth/group refusals, frozen
binding readback and verified source termination. It starts no model turn and
uses a fresh private native home without real credentials. This test found a
bug in the initial launch check: native Codex publishes the requested socket
through a protected symlink. Reusing WebMux's established endpoint validator
fixes it while retaining both ancestry and peer-ownership checks. The positive
receipt confirms that this native socket was a symlink. A separate negative
test refuses an incorrect executable checksum before creating a worker.

The execution-domain verifier now pins the cgroup directory as well as its
original events descriptor. Before freezing, it checks write access to the
kernel's hard-stop control. A successful freeze stops all members and detached
local children while the controller copies a checkpoint. Termination uses the
pinned subtree's `cgroup.kill` **before** manager stop, so a graceful stop cannot
thaw the processes and let them write past the checkpoint. The final receipt
records whether this frozen boundary was established. The task ledger rejects
an ordinary, unfrozen stop as checkpoint-handoff proof.

The actual kernel tests pass on Sparky (ARM64) and Madmax (AMD64). Both source
counters, including a detached child, remain exactly at their frozen checkpoint
values through termination; another private service continues working.
Deterministic tests additionally reject an unverified freeze, an unexpectedly
thawed checkpoint and a failed hard-stop path without falling back to a graceful
stop. All fixture processes were cleaned up; production jobs and native CLI
binaries were not replaced. Private logs retain specific process/unit identities;
`receipt.json` contains the relevant conclusions, source hashes and log hashes.

## What this does not yet prove

This is Linux launch/ownership and source-boundary qualification. The real Codex
fixture observes a paused goal; it does not run inference or migrate a coding
job. The two-counter workload demonstrates the kernel boundary, not a coding
agent's destination continuation. Source checkpoint sealing, dirty/non-Git
context transfer, task/accounting linkage, managed registry/catalog routing,
interactive admission fencing, durable independent-supervisor reconciliation,
destination start/readback/completion, configuration/UI/API policy and actual
multi-host task/failure acceptance remain required before activation.

A local cgroup does not contain explicit service-manager escape or remote work;
those still disqualify the source. This is not an adversarial sandbox. Shared
native homes require explicit per-thread managed routing: do not redirect the
account's global profile to one new worker or let an alternate managed endpoint
resume an already owned thread. No `--managed-daemon` option is used; upstream
0.174.0 gates automatic daemon recovery on that option. Registry and lifecycle
qualification must enforce this separation before production use.

## Reproduce

From `webmux/server`, on a Linux user-systemd/cgroup-v2 host:

```sh
WEBMUX_QUALIFY_EXECUTION_DOMAIN=1 go test ./internal/executiondomain -run 'TestStopRejects|TestManagedDomainFrozenCheckpoint' -v
WEBMUX_MANAGED_NATIVE_PROBE=owner-fixture \
WEBMUX_CODEX_BINARY=/absolute/official/codex \
WEBMUX_MANAGED_BINARY_SHA256=<qualified-executable-sha256> \
WEBMUX_NATIVE_FIXTURE_ROOT=/absolute/private/fixture-parent \
go test ./internal/codexruntime -run 'TestManagedOfficialCodexExecution|TestManagedWorkerRefusesUnqualifiedBinaryBeforeLaunch' -v
```

Use a fixture parent outside `/tmp` for native homes: this official CLI refuses
to create its normal helper aliases under temporary native homes. Unix runtime
sockets themselves may use a private temporary directory. These are opt-in
qualifications, not new universal release gates.

Native lifecycle reference: [official 0.174.0 app-server startup and recovery](https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/app-server/src/lib.rs).
