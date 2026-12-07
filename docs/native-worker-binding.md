# Native worker registration binding

Tracking: [#1030](https://github.com/jordanhubbard/webmux/issues/1030), draft
[#1031](https://github.com/jordanhubbard/webmux/pull/1031).

**Rollout gate:** the current CLI launch injection is not qualified for the
Codex 0.174 shared daemon. Real TUI testing found that `-c mcp_servers...`
forces embedded mode. Named `--profile` layers also force embedded mode.
Adding explicit `--remote unix://...` connects to the daemon, but the injected
registration is unavailable there (`unknown MCP server`). Do not deploy this
draft as a fix for shared-daemon steering. The server-side registration transport
below passes; production launch integration and actual worker execution remain
unfinished.

A native MCP conversation binding identifies the conversation served by one
live CLI invocation. It says nothing about which conversation a TUI currently
shows. It is also separate from goal ownership, worker availability, placement,
execution admission and completion. Never promote it into recovery selection
or use it to resume a conversation automatically.

The installed Codex 0.174.0 MCP transport supplies `threadId` and its native
client identity. Model-originated calls additionally carry turn metadata. The
adapter refuses conflicting identities, unknown client versions and subagent
turn metadata. Tool arguments accept only a fresh opaque nonce; callers cannot
supply conversation identity in those arguments.

For qualified Linux/macOS invocations, the WebMux CLI wrapper creates a distinct
Ed25519 credential in a private temporary directory. The live work-source
challenge authenticates its public key with the existing recovery HMAC. Only
the private credential's path is added to that invocation's scoped MCP server
configuration; key bytes are never placed in argv, HTTP responses or model
context. The adapter reloads the credential for every challenge. Normal child
exit deletes it. If a wrapper dies abruptly, its authenticated live endpoint is
unavailable, so a leftover credential or cached signature is insufficient.
This uses the existing trusted execution-account boundary; it does not isolate
an agent from other files that its operating-system account can already read.

The `webmux_worker_binding` tool signs the nonce, invocation, native thread,
qualified Codex version and a versioned domain. Its response grants no execution.
The production native client can request only that exact signing tool on a
scoped `webmux_<digest>` registration, with one nonce argument. Its private RPC
allowlist refuses arbitrary MCP tools, caller metadata, extra arguments and
metadata-only transport access. It verifies the signature and rechecks the
owner grant. No thread resume, model turn, goal mutation, hook trust change,
policy override or user work occurs in this path.

The scoped MCP server name includes the original session reference and unique
CLI invocation. Registering the same helper executable for another invocation
does not give it the first invocation's key. Cross-registration calls are
independently refused by the qualified native daemon.

The opt-in real-executable qualification starts a disposable native Unix-socket
daemon with fresh homes/workspaces and no provider credentials. Two native
threads get separate scoped MCP registrations. It checks signed challenges,
cross-invocation refusal, a challenge through the production native client while
an outer MCP work call awaits HTTP, and refusal by a surviving MCP pipe after
credential deletion. This reentrancy check is required before using such a
challenge during work-offer admission. No model calls or production state are
used.

```sh
go -C webmux/server build -o /absolute/private/webmux ./cmd/webmux
WEBMUX_QUALIFY_NATIVE_MCP=owner-fixture \
  WEBMUX_CODEX_BINARY=/absolute/path/to/codex \
  WEBMUX_MCP_HELPER=/absolute/private/webmux \
  go -C webmux/server test -race ./internal/coordinationmcp \
    -run '^TestNativeWorkerBindingIsolatedExecutable$' -v -count=1
```

Broker admission now consumes these proofs. A scoped availability, work-request
or assignment-report call supplies a conversation hint from native MCP metadata.
New adapters with a binding credential refuse missing or conflicting metadata;
they cannot silently fall back to a different selected conversation. Command-line
clients can forward native `CODEX_THREAD_ID` as the same untrusted hint when the
invocation has a binding credential. Neither header nor environment is authority.

The broker first authenticates the live source and its public key. The server
then authorizes the exact enrolled native goal and original repository/worktree,
requests a fresh signature from the expected scoped registration, and pins native
thread, goal and privacy revision around that call. The broker verifies the
signature itself and makes a second source challenge with a distinct nonce. A
changed public key, directory, version, invocation, provider, key, stale response
or dead endpoint refuses admission. Current broker identity is checked again
before publishing the transient work source. The goal identity is rechecked
before retaining an offer or worker report. A proof never changes recovery state.

Owner/reviewer placement and pending delivery reuse the native conversation
already retained in the selected offer/assignment. They do not guess a latest
conversation or scan the native fleet to infer which worker answered. Scope,
committed inputs, current permissions, hardware and capacity checks still apply.
Explicit MCP restrictions discard the unused signing credential and preserve the
legacy source path. Older helpers without a binding key continue to require
process-state, native-hook or native-selection evidence, including an exact match
when a hint is supplied.

The isolated qualification now uses the production authorized native catalog
around a signing challenge while an outer MCP availability call waits for HTTP.
Only the disposable fixture owner creates its paused test goals; production
clients still refuse goal mutation. Native metadata forwarding, cross-registration
refusal, signature checks and teardown are covered against the actual 0.174
executable. Separate broker/API tests cover qualified offers, own-parent intake,
changed goals/privacy/source, forgery and the Terminal-mode boundary. These
checks do not establish live worker execution or multi-host placement acceptance.
Production launch/agent and peer execution qualification remain required before
rollout. Windows binding credentials remain unqualified; baseline Windows
behavior is preserved.

The shared-viewer fixture now registers each disposable saved conversation
server-side through `thread/resume` before attaching its ordinary TUI. It uses
the native managed-daemon lifecycle, a private home and two private workspaces,
with no provider credentials or pending model work. Each TUI must finish
displaying its saved fixture history and remain alive. The controller then
verifies its exact native ID/directory and signed registration, starts the second
viewer, verifies both registrations again and requires cross-registration calls
to fail. Viewer process groups stop before keys, RPC connections, the private
daemon and fixture files are removed. Plugin fetching and updater activity are
disabled in this fixture only.

```sh
WEBMUX_QUALIFY_NATIVE_MCP=owner-fixture \
  WEBMUX_CODEX_BINARY=/absolute/path/to/codex \
  WEBMUX_MCP_HELPER=/absolute/private/webmux \
  go -C webmux/server test -race ./internal/coordinationmcp \
    -run '^TestNativeWorkerBindingSharedViewers$' -v -count=1
```

This establishes that per-thread server-side registration survives real shared
TUI attachment. It does not establish production wrapper integration, dynamic
registration refresh on an already loaded user conversation, new-conversation
launch, recovery selection, work execution or fleet speedup. Native server-side
registration must preserve the original CLI policy and task; neither forcing
embedded mode nor changing global user MCP configuration is an acceptable fix.
