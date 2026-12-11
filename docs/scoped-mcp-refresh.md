# Loaded Codex coordination tool refresh

Tracking: #1048, under #1004 and #1030. The draft implementation now manages fresh wrapper
registrations and exposes an explicit upgrade operation. Coordinator startup upgrade
wiring is included. An isolated macOS service restart is qualified; legacy
registration migration and broader native/fleet acceptance remain open. The opt-in native
qualification below establishes the mechanism on Codex 0.174.0 and 0.177.0.
Production refresh authority and fleet deployment require separate qualification.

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
report `codex-cli 0.174.0` or `codex-cli 0.177.0`. The receipt records its
SHA-256. Each case exercises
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

The [private notification qualifier](../scripts/qualify-private-mcp-notifications.mts)
accepts the same versions. On Linux AMD64 with Codex 0.177.0, an explicitly
enabled per-conversation `mcp_tool_list_changed` flag let the existing MCP
connection refresh its tools. The other loaded conversations retained their
tools and processes. Omitting the flag kept the original tools in the same
fixture. This mechanism changes the catalog served over an existing connection.
Replacing an already-loaded launch specification remains open under #1048.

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

`TestNativeManagedTemplateServiceRestart` goes further on macOS and Linux AMD64:
it keeps two
actual native turns and their original goals active against a held loopback
provider response, starts and stops a real WebMux process, starts the replacement
executable in Terminal mode as a negative control, then starts that executable in
coordinator mode. Only the coordinator startup updates the managed helper. The
same active turn IDs, goal identities/scopes/status and private signing grants
survive every phase. Teardown pauses only the fixture's goals, releases the
synthetic responses and verifies those original turns finish.

The provider accounts separately for bounded native title-generation requests.
It refuses unrecognized extra work requests and uses no paid model or account
credentials. The fixture uses a private daemon/home, external TUI viewers,
a headless asset root and a read-only provisioning stub. It does not qualify
restoration of browser-owned panes, real providers, legacy registrations or
native platforms beyond the ones exercised.

The Linux AMD64 qualification used Codex 0.174.0 on Madmax, cross-built Go test
executables (without the race detector), and a same-source helper. The two-viewer
check passed in 5.022 seconds and the service-restart check in 5.222 seconds.
The latter made exactly two original work requests and two title requests to the
loopback provider. All nine recorded viewer, native-daemon and service process
IDs were absent after cleanup. These were private fixtures; production sessions
were untouched. The separate first-start environment check from #1052 passed in
2.368 seconds; this does not establish that the two branches are integrated.

The current placement integration also combines the template manager with the
shared-daemon environment boundary. On macOS, all three actual native fixtures
passed using one freshly built helper: first startup (4.23 seconds), two loaded
TUI viewers (4.41 seconds), and real WebMux service restart (5.90 seconds).
The last fixture retained both original active goals and turns, verified private
signing grants, and distinguished inert Terminal mode from coordinator upgrade.
Its loopback provider received two original work requests and two title requests;
no production provider was used. All nine recorded native/viewer/service PIDs
were absent afterward. These results qualify the combined implementation for
managed registrations, not migration of legacy full specifications or production
browser restoration.

Keep the fixture helper executable under protected ancestors as required by the
production manager. An initial Linux viewer run correctly refused a helper below
a group-writable audit directory. Moving the fixture helper to a private sibling
under the protected state directory allowed qualification without weakening the
path check or changing the operator's directory permissions.

Run the opt-in service check from `webmux/server`, using an actual freshly built
WebMux executable and the qualified Codex executable:

```sh
go build -o /absolute/path/to/fixture-webmux ./cmd/webmux
WEBMUX_QUALIFY_NATIVE_MCP=owner-fixture \
WEBMUX_CODEX_BINARY=/absolute/path/to/codex \
WEBMUX_MCP_HELPER=/absolute/path/to/fixture-webmux \
go test -race ./internal/coordinationmcp -run '^TestNativeManagedTemplateServiceRestart$' -count=1 -v
```

Before deployment, qualify legacy migration, remaining native platforms, real
providers and restored panes, and verify invocation binding, revocation and
privacy across that release scope.
Do not unload a running job or replace its goal to migrate registrations. The
existing no-grant, pending-call, original-goal and unrelated-connector native
controls remain required. This draft does not claim the full #1048 acceptance or
fleet effectiveness requirements are complete.
