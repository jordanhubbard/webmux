# Native worker registration binding

Tracking: [#1030](https://github.com/jordanhubbard/webmux/issues/1030), draft
[#1031](https://github.com/jordanhubbard/webmux/pull/1031).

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

This checkpoint supplies the authenticated source public key, signing adapter,
restricted native transport and isolated qualification. It does **not yet wire
the binding into broker work-source fallback or scoped worker admission**.
Those paths still require their existing strong native identity evidence.
Integration must treat incoming thread metadata only as an untrusted lookup
hint, authorize the exact enrolled conversation/project, challenge its expected
registration, verify against the freshly authenticated invocation public key,
and recheck liveness before retaining an offer or effect. It must also reuse
the recorded native identity during later admission/delivery checks, without
claiming TUI focus or falling back to a guessed/latest conversation. Native
multi-viewer and real agent acceptance remain required before rollout. Windows
binding credentials remain unqualified; baseline Windows behavior is preserved.
