# Native worker registration binding

Tracking: [#1030](https://github.com/jordanhubbard/webmux/issues/1030), draft
[#1031](https://github.com/jordanhubbard/webmux/pull/1031).

**Rollout gate:** shared-daemon launch integration is implemented for qualified
Codex 0.174 invocations using saved policy settings. Explicit permission flags,
profiles, custom config, remote endpoints, images, pickers and other unqualified
options retain their original local CLI launch, without injected overrides. Real
worker execution is qualified against the real OpenRouter provider in an isolated
fixture, including source read, independent recomputation and explicit acceptance.
Automatic source notification, loaded-conversation registration refresh and
fleet acceptance remain unfinished; this draft is not a fleet steering completion
claim.

Real TUI testing found that `-c mcp_servers...` and named `--profile` layers force
embedded mode. Explicit `--remote` ignores those local MCP overrides and rejects
permission overrides on remote resume. The wrapper therefore preserves explicit
options instead of stripping or translating the owner's security policy.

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

The shared-viewer fixture now exercises the production launch preparer. A
wrapper-owned private Unix WebSocket bridge forwards the TUI's own native
requests and adds only its scoped MCP registration to `thread/start` or
`thread/resume`. Dotted config preserves the owner's other MCP servers. It
creates no extra conversation, sends no prompt, sets no goal and replays no
request. Keeping this native connection alive also retains the registration;
closing a separate preparation connection before attachment discarded it in
native testing.

The bridge uses a 0700 temporary directory and a 0600 Unix socket, rejects browser
origins, and connects only to the validated same-account private native daemon
socket. Each frontend connection pins its upstream socket during dial. Native
reconnect requests can establish a new connection; the bridge does not initiate
recovery or replay. Native policies, approvals, model messages and user input
remain in the CLI's protocol. Losing a coordination grant prevents new
registration injection while forwarding the original terminal request unchanged.
The first successful native reply can supply an initial `launch-selector` ID;
this is not continuous UI selection evidence.

The fixture uses the native managed-daemon lifecycle, a private home and two
workspaces, without provider credentials or pending model work. One TUI resumes
saved history; the other starts a new conversation. Both must finish displaying
and remain alive. Their exact IDs/directories and signed registrations are
checked, the owner's baseline MCP server must remain available, and
cross-registration calls must fail. Viewer process groups stop before bridges,
keys, RPC connections, the private daemon and fixture files are removed. Plugin
fetching and updater activity are disabled in this fixture only.

```sh
WEBMUX_QUALIFY_NATIVE_MCP=owner-fixture \
  WEBMUX_CODEX_BINARY=/absolute/path/to/codex \
  WEBMUX_MCP_HELPER=/absolute/private/webmux \
  go -C webmux/server test -race ./internal/coordinationmcp \
    -run '^TestNativeWorkerBindingSharedViewers$' -v -count=1
```

This establishes new-conversation and cold-resume transport with real TUI
viewers through the production launch preparer. The recovery wrapper is wired to
that preparer and records bridge-backed source metadata without claiming UI
focus. It never falls back to injected `-c` arguments for modern Codex, including
when no scoped source exists. Dynamic registration
refresh on already-loaded conversations, broader CLI option support, recovery
selection, peer placement and measured fleet speedup remain release gates. No sandbox or approval flags are removed to obtain a passing result.

Qualified coordinator launches approve five capability-scoped MCP protocol tools:
`webmux_work_report`, `webmux_work_request`, `webmux_worker_availability`,
`webmux_assignment_report` and `webmux_work_decision`. Codex otherwise asks approval for these mutations,
which prevents the authorized coordinator protocol under `approval_policy=never`.
These per-tool settings do not alter shell sandboxing, unrelated MCP servers or
legacy claim/control tool approvals. Explicit owner MCP configuration still
prevents automatic injection. Every call still requires its live session capability,
and an availability announcement or report cannot substitute for admission.

The opt-in full-stack provider qualification below uses a separate WebMux HTTP
service, native daemon, tmux namespace, Codex home and two disposable Git clones.
It spends tokens from the explicitly supplied OpenRouter key on the worker,
evaluator and source. The source goal stays paused while the worker executes.
The disposable fixture owner then explicitly resumes that same source goal for
validation; production result access never resumes it. The source must wait for
a server-authored result-ready notice before fetching or validating the result.
Success requires a retained native notification receipt, actual
worker and source commands, matching sum/digest, independent worker completion,
a retained source acceptance receipt and unchanged source edits. A placement or
receipt alone cannot pass.
Only private fixture processes are stopped on exit, and the saved provider key
is removed from fixture configuration. Retained artifacts are private and must
still be reviewed before sharing.

```sh
go -C webmux/server build -o /absolute/private/webmux ./cmd/webmux
WEBMUX_QUALIFY_NATIVE_ASSIGNMENT=owner-fixture \
  node webmux/scripts/qualify-native-assignment.mts \
    --codex /absolute/path/to/codex \
    --helper /absolute/private/webmux \
    --key-file /absolute/private/openrouter-key.txt
```
