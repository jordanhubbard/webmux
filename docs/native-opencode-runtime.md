# Official OpenCode native steering

WebMux adapts the unmodified official OpenCode 2.4.1 root TUI in Coordinator
mode on macOS and Linux. Terminal mode does not require an LLM connection or
start an advisory backend. Other OpenCode versions, subcommands, external
servers, startup `--prompt`, positional project arguments and ambiguous session selectors pass
through without steering authority.

## Operation and security

For an eligible invocation, the CLI wrapper authenticates to the live WebMux
coordinator before starting a private official `opencode serve` on loopback with
an OS-assigned port and a random per-invocation password. The normal native TUI
attaches to the exact selected conversation. Existing native provider settings
and credentials remain under OpenCode's control; WebMux does not replace the
coding CLI or change its global configuration. The private password stays in
process memory and the two native children's environments. It is absent from
public session inventories, command arguments and persisted task dispatches.
Local processes with permission to inspect the account's environment remain
inside this trust boundary.

The reviewer sees authenticated source snapshots and can submit bounded,
conversation-scoped advice. Each write requires the original owner, provider
run, invocation, private-server generation, native session, retained dispatch,
input digest, unexpired lease and current task fence to match. The worker checks
a live scoped capability at the final effect boundary; an administrator's
browser JWT cannot substitute for that capability. Observation and permit
callbacks avoid provider RPC under broker locks.

Advice uses the native V2 synthetic-message inbox with `delivery: steer` and
`resume: false`. An idle conversation is never started by this adapter. The
initial receipt means queued; only exact native message readback establishes
that the advice entered the conversation journal. Neither receipt proves useful
progress, completion, an exact executing turn, stopped work or permission to
transfer custody. A lost response stays uncertain and is reconciled by readback
without sending the advice again.

`GET /api/coordinator/opencode/sessions` returns the authenticated owner's native
sources while Coordinator mode is enabled. Switching to Terminal mode revokes
new coordinator actions without stopping the native TUI. The wrapper owns a
private pipe to the backend supervisor. Normal wrapper exit, forced wrapper
termination and durable terminal teardown close that pipe. The supervisor
interrupts the backend group and ends remaining members after a bounded grace
period. A viewer can detach while the wrapper and backend continue. Processes
that create their own OS session require separate lifecycle handling.

Automatic OpenCode V2 recovery after a host crash remains manual pending
execution reconciliation qualification. V1 recovery routes are not V2 authority.
This adapter grants no goal-resume, completion, stop or handoff authority.

## Qualification

The controller test uses a newly built WebMux helper, actual official OpenCode,
real PTYs, the normal tmux launcher, scoped callbacks, the durable dispatch ledger
and loopback-only fake model/reviewer endpoints:

```sh
cd webmux/server
go build -o /private/path/webmux-helper ./cmd/webmux
WEBMUX_TEST_NATIVE_OPENCODE=1 \
  WEBMUX_OPENCODE_HELPER_BINARY=/private/path/webmux-helper \
  go test -race ./internal/httpapi \
    -run '^TestOfficialOpenCodeCoordinatorEndToEnd$' -count=1 -v
```

It checks native next-request consumption, visible TUI advice, exact receipt
readback, lost-response reconciliation without replay, cross-owner isolation,
revoked/stale/wrong-input permission refusal, preserved custody and Terminal-mode
revocation. A project-local fixture model configuration, unset inherited inline overrides
and a short explicit native binary search path prevent host login profiles or
public default providers from taking over the test. Prompts are submitted only
after the actual TUI displays the local fixture model: startup `--prompt` can race
native model initialization and is deliberately outside the adapted arguments. Failed fixtures retain isolated diagnostics for inspection.

The backend lifetime controls use the installed runtime with a disposable home
and private tmux socket. They verify authenticated access before teardown,
survival after detaching the viewer, and listener shutdown after killing the
terminal or its wrapper.

```sh
cd webmux/server
WEBMUX_QUALIFY_OPENCODE=1 go test -race ./internal/recovery \
  -run '^TestOfficialOpenCodeBackend' -count=1 -v
```

The lower-level native API control remains available:

```sh
python3 scripts/qualify-opencode-steering.py --binary /path/to/opencode \
  --evidence /private/path/to/new-receipt.json
```

That control separately checks missing-auth refusal, duplicate native IDs,
cross-session collision refusal and native journal persistence across a private
server restart. It does not prove automatic WebMux recovery or production
productivity. Published release archives must be checked against their official
SHA-256 digests before qualifying Linux binaries.

References: [V2 API](https://opencode.ai/docs/build/api),
[model configuration](https://opencode.ai/docs/models/), and
[V1 migration/authentication](https://opencode.ai/docs/migrate-v1/).
