# Official Pi integration

WebMux uses the installed official Pi coding agent. It does not patch, rebuild
or fork Pi. The qualified version is 0.84.2 on macOS ARM64 and Linux ARM64; Linux AMD64
and Windows runtime qualification remain outstanding.

In baseline terminal mode Pi runs normally, without an observer extension or
model-provider requirement. With a provisioned scoped coordination locator,
WebMux can attach an invocation-private extension through Pi's official
`--extension` flag. Explicit `--no-extensions` / `-ne`, ephemeral sessions,
print/export modes, explicit noninteractive `--mode` and unqualified versions
receive no automatic extension. No global Pi configuration is edited. Model,
provider, tools, approval settings and original session selection remain owned
by the native invocation.

The wrapper keeps the original terminal connected directly to Pi. Its private
directory is mode 0700, the extension file and Unix socket are mode 0600, and a
fresh random credential belongs only to that invocation. Before transmitting
the credential, the Go reader verifies that the socket listener's OS-reported
PID is the launched Pi process. A fresh nonce correlates each bounded read.
Native session switches get a new extension generation, and each low-level
agent run gets a separate run ID. The extension reports retry/compaction gaps
as waiting and settled work as idle. These observations grant no goal, stop,
handoff or task-completion authority.

Pi native identity and current run state are available through authenticated
WebMux work-source snapshots. A fresh socket read and a matching native journal
header are required; cached state cannot keep a disconnected observer active.
The native journal must identify the same session and project. Pi may buffer
the first journal until the first assistant response; WebMux waits for evidence.
The observer records the journal path and native session ID for manual recovery.
Automatic Pi recovery remains unavailable with an explicit explanation until
the resume adapter has been qualified, including original invocation settings.

The coordinator discovers live Pi conversations through signed provider snapshots
and exposes owner-scoped status at `GET /api/coordinator/pi/sessions`. The
reviewer uses the same durable admission ledger as other native adapters. It
binds each instruction to the original provider, invocation, native session,
extension generation and active run before a private typed RPC can send it.
The wrapper checks its scoped session capability against the retained claim
both before admission to the native socket and immediately before writing.
Administrator login tokens cannot substitute for that capability.

The extension refuses idle, stale session/run and conflicting requests;
identical retries return readback without replay. One uncertain queued request
blocks another. Lost or malformed replies retain uncertainty; readback can
resolve the original intent without sending it again. Custom reviewer messages
retain provenance and remain distinct from user prompts. Queued and journaled
are separate outcomes; neither claims that the model completed the work.
Switching to terminal mode removes coordinator authority while preserving the
native terminal. Existing processes without the extension require a normal
future invocation; WebMux does not inject an extension into them.

The native qualifier requires the next actual model request to contain advice.
This caught an installed documentation/implementation discrepancy:
`triggerTurn: false` appends the message while streaming without sending it to
the running model. The paired negative control writes a journal entry but makes
no second provider request. See the [qualification evidence](validation/pi-steering-2026-12-08/README.md).

The independent evaluator's provider connection remains separate from Pi's
model/provider selection. This integration adds no paid calls of its own.

Readback uses the native intent journal after a later agent run evicts an in-memory
entry. A new run cannot make an old request ID eligible for replay. A readback
can inspect the prior run without activating it or changing the current one.
