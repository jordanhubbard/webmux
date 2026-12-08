# Native handoff boundary qualification

References #1049, part of #1004. These probes use the unmodified official
Codex CLI 0.174.0 on macOS ARM64, private homes/workspaces, a loopback synthetic
Responses provider and no real model credentials. They leave existing fleet
workers and server configuration unchanged.

Three distinct observations establish the boundaries a migration adapter needs:

1. **Registered command stop.** The actual native model loop starts a controlled
   incrementing workload through `exec_command`. Pausing its original goal and
   interrupting its exact turn leaves the background command running. Explicit
   `thread/backgroundTerminals/terminate` returns `terminated: true`; a separate
   native read reports an empty list and independent source-file observation
   confirms that the registered workload stopped. The original goal's identity,
   creation time and objective remain unchanged and its state is paused.
2. **Detached-work negative control.** A child deliberately double-forks into a
   separate session. The same native termination response and empty-list readback
   occur, and the registered parent stops, but the child keeps changing its
   progress file. The fixture then cleans up that exact owned child. Thus an empty
   native terminal list is insufficient proof that all work in a job has stopped.
   Such a source needs independently verified execution ownership/containment;
   unmanaged or remote work cannot silently acquire migration eligibility.
3. **Copied context import.** After stopping the registered source and closing
   its private native process, the fixture stages a separate copied rollout in
   the destination's conventional `sessions/date/original-filename` location.
   The official `thread/resume` loads it into an independent native home with the
   same thread ID and thread creation time and the requested destination cwd.
   Import itself makes no model request; the explicit next turn's actual request
   contains the original user input. Source checkpoint/progress bytes stay intact.
   **The original native goal is absent at the destination.** Goal identity,
   budget and usage therefore require explicit custody-linked preservation;
   copying a rollout must not be described as preserving that separate state.

The [sanitized receipts](receipt.json) retain the exact binary/qualifier hashes,
results and private artifact digests. Detailed native logs and controlled
workspace paths remain in the operator's private audit directory. Cleanup
verifies that each native process exits without forced escalation, and the
negative case terminates its separately owned child.

Run one isolated case with an absolute official binary and a new output path
whose parent already exists:

```sh
python3 scripts/qualify-native-handoff-boundaries.py --owner-fixture \
  --binary /absolute/path/to/codex --mode restore \
  --evidence /private/path/new-boundary-receipt
```

Use `tracked` and `detached` for the two stop controls. These are optional native
feature qualification tools, not additional blanket release gates.

This work does not implement or qualify the complete #1049 handoff. Durable
checkpoint/stop receipts, execution-domain proof, fenced destination admission,
goal/accounting preservation, failure/restart reconciliation, actual multi-host
continuation and production activation remain required. In particular, the
copied-progress check is not durable checkpoint persistence or completed work.
The Cloud-only `thread/resume.history` parameter is not used.
