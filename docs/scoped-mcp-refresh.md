# Loaded Codex coordination tool refresh

Tracking: #1048, under #1004 and #1030. Production registration management and
migration remain unimplemented. The opt-in native qualification below establishes
one mechanism on Codex 0.174.0; it does not grant production refresh authority.

## Mechanism

A disabled shared `mcp_servers` launch template holds only the helper command and
arguments. A conversation opts into that template through dotted leaf overrides
for `enabled` and `env`. Its private environment supplies the invocation-specific
grant. A second conversation can use the same template with a different grant;
a conversation without those overrides receives no tools from the template.

Changing the inherited launch arguments and calling `config/mcpServer/reload`
refreshes the actual model tool definitions and MCP calls in both loaded,
enrolled conversations. Changing the file without reload leaves their old tools
in place. An unrelated MCP template and child process stay unchanged. Native
reload has no thread selector: every enrolled conversation inheriting the changed
template is affected. The shared configuration must never contain a session's
credential, grant path, session identifier or invocation identifier.

This differs from the current WebMux bridge's complete per-conversation server
specification. That specification pins the launch command and cannot inherit a
later template update. The fixture does not migrate those existing registrations.

## Repeatable native qualification

Install the repository's JavaScript dependencies, then run both controls with an
absolute Codex executable and separate, previously nonexistent output directories:

```sh
node scripts/qualify-scoped-mcp-refresh.mjs /absolute/path/to/codex none /absolute/path/to/no-action-proof
node scripts/qualify-scoped-mcp-refresh.mjs /absolute/path/to/codex reload /absolute/path/to/reload-proof
```

Each run creates a private temporary home, a separate native daemon, a loopback
synthetic Responses provider and synthetic MCP servers. It uses no production
Codex home, provider credentials or paid model requests. The executable must
report `codex-cli 0.174.0`; the receipt records its SHA-256. Each case exercises
nine actual native turns and seven actual MCP calls, including:

- Two loaded conversations using the same disabled shared template, with distinct
  private grants and model-visible tool names.
- Version-checked native configuration installation and update, exact layer
  readback, and a stale-version write refused without mutating the file.
- An unrelated connector whose original process and v1 tools remain in place.
- A conversation without a grant whose actual model requests omit fixture tools
  and whose direct calls to both templates are refused before and after reload.
- An active original goal whose identity, creation time, objective and status
  survive reload. The fixture pauses that goal only after continuity assertions
  for bounded teardown.
- An in-flight MCP call that completes once on its original process with its
  original grant, followed by calls using the refreshed definitions.

The script returns failure for assertion or cleanup errors. It verifies fixture
children have exited and the native listener is closed after stopping its own
daemon. Receipts and private raw protocol evidence remain on disk for inspection;
the stdout summary includes the temporary evidence root. These probes test the
native capability, not WebMux's eventual permission checks or rollout lifecycle.

## Implementation requirements

Before enabling this in WebMux, implement managed template ownership and collision
handling, preserve explicit owner MCP policy, and use atomic version-checked
configuration changes with deterministic readback after a lost response. Keep
private grants in conversation overrides, preserve invocation binding and
revocation, and refuse installation in Terminal mode or excluded sessions.

Helper upgrades must affect only WebMux-owned templates and retain active native
turns, pending calls, goals and terminal custody. The disabled shared template
should have bounded cardinality rather than adding one global entry per CLI
invocation. Legacy full-spec registrations need an explicit migration strategy;
unloading a running job or replacing its goal is not a migration strategy.
Qualify the implementation on the documented native platforms before deployment.
