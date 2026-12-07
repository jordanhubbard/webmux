# Loaded Codex coordination tool refresh

Tracking: #1048, under #1004 and #1030. The draft implementation now manages fresh wrapper
registrations and exposes an explicit upgrade operation. Coordinator startup upgrade
wiring is included; legacy registration migration and service restart acceptance
remain open. The opt-in native
qualification below establishes the mechanism on Codex 0.174.0; it does not grant
production refresh authority or constitute a fleet deployment.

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

New WebMux wrappers inherit the managed template command and arguments, enabling
it with private conversation overrides and the existing five bounded tool approval
policies. Existing complete per-conversation specifications still pin their launch
command and cannot inherit a later template update. Neither manager nor fixture
migrates those existing registrations.

## Repeatable native qualification

Install the repository's JavaScript dependencies, then run both controls with an
absolute Codex executable and separate, previously nonexistent output directories:

```sh
node scripts/qualify-scoped-mcp-refresh.mts /absolute/path/to/codex none /absolute/path/to/no-action-proof
node scripts/qualify-scoped-mcp-refresh.mts /absolute/path/to/codex reload /absolute/path/to/reload-proof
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

## Draft implementation and remaining release work

`codexruntime.EnsureCoordinationTemplate` has a dedicated native configuration
role. Ordinary metadata and owner execution transports retain their existing
allowlists. The configuration role can read layers, replace only the one disabled
WebMux table with fixed `coordinate mcp` arguments using an expected version, and
explicitly reload MCP configuration. It cannot enable a shared server, add grant
environments or modify another configuration field.

The manager serializes its own writers with a bounded private lock and keeps a
private, atomically persisted ownership/intent record beside the Codex config.
It refuses unowned collisions, owner edits/deletion, project/profile/managed
policy overrides, unsafe helper files and config symlinks. A lost write reply
causes a fresh pinned readback, never an automatic write replay. Interrupted
upgrade intent survives an older wrapper's launch. Wrappers only create or reuse
the managed table; they cannot downgrade a newer helper. Explicit upgrades can
change the inherited helper and reload loaded conversations.

The production wrapper rechecks its provisioning identity and the live
coordinator's read-only `/view` permission at configuration dispatch and at
conversation registration. Terminal mode, expired grants and changed provisioning
therefore prevent new installation. Private grants still belong to individual
conversation overrides. An authenticated optional server-name field in the live
work-source snapshot lets the broker address the shared template; old wrappers
retain their original invocation-specific name and signing verification.

The real `TestNativeWorkerBindingSharedViewers` fixture exercises the production
preparer with two loaded Codex TUIs, verifies distinct private signing keys,
changes the inherited helper through the production upgrade manager, and verifies
both signing grants again. It uses a private daemon, a read-only provisioning
fixture and no model execution. Focused tests cover collisions, revocation,
stale writes, lost replies, interrupted reloads and protection against downgrade.

Coordinator maintenance now refreshes managed templates at startup and after
enrollment changes. It requires coordinator mode, the durable enable flag, a
current owner enrollment with message permission and a matching native UID.
Missing ownership records are inert. Success is cached for the current service
incarnation and enrollment revision; absent records and failures use one-minute
backoff. Shutdown and mode changes cancel the bounded refresh. The native
handshake must report the expected home, platform and exact qualified runtime
version; a different first frontend name is allowed.

Before deployment, qualify service restart and legacy migration, and verify
invocation binding, revocation and privacy across the documented native platforms.
Do not unload a running job or replace its goal to migrate registrations. The
existing no-grant, pending-call, original-goal and unrelated-connector native
controls remain required. This draft does not claim the full #1048 acceptance or
fleet effectiveness requirements are complete.
