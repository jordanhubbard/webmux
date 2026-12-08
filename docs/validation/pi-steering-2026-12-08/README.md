# Official Pi native steering qualification

References #1090, part of #1004 and #1030. These are prerequisite native API
controls and the subsequent coordinator integration, **not full cross-platform Pi support**. No production session, provider
credential, agent binary or global agent configuration was changed.

The installed official `@earendil-works/pi-coding-agent` 0.84.2 was launched in
its interactive TUI inside a real Unix PTY on macOS ARM64. A fixture extension
loaded the same WebMux extension module embedded by the Go wrapper and used the native custom message API. A private project, home, agent config,
session journal and loopback fake OpenAI-compatible provider isolated the test.
Only PATH and fixture-specific environment variables entered the child. No paid
provider calls occurred. Python 3 supplies the PTY; Pi's RPC mode is not used.

Run from the repository root with Node and the installed official Pi on PATH:

```sh
node scripts/qualify-pi-steering.mjs --tui --later-run
node scripts/qualify-pi-steering.mjs --tui --append-only --later-run
```

Omit `--tui` for print-mode qualification. `WEBMUX_PI_BINARY` selects an official
binary; the qualifier deliberately refuses other versions until separately
qualified. An optional positional argument names the output JSON receipt.
Private fixture artifacts remain under the printed `/tmp/wmpi-*` directory.

## Evidence and surprising behavior

The first model request stays pending while advice is submitted. With
`{ deliverAs: 'steer' }`, Pi queues the custom message and then makes a second
actual model request containing that advice. Exactly one custom message appears
in the native journal **after** the first assistant response. The original
session ID remains unchanged. Wrong credentials, another session, a stale run,
conflicting session/run inputs and idle-time advice are refused by the extension. Repeating an identical request returns readback without replay. These refusal checks
qualify the proposed fixture guard, not WebMux's production authorization.

Despite the installed documentation describing `triggerTurn` as an idle-time
option, the 0.84.2 implementation takes its non-streaming append branch when
`triggerTurn: false` is supplied, even during streaming. The paired negative
control produces one model request, and writes its custom journal entry before
the assistant response. **Journal existence alone does not prove delivery to
the model.** The test asserts both request count and native journal ordering.

`agent_end` can precede automatic retry, compaction or continuation. The fixture
uses `agent_settled` plus `ctx.isIdle()` for idle refusal. Advice is a custom
message with reviewer provenance, never a forged user message. It does not
create or replace a goal. Pi exits through the extension's native `shutdown()`
after settling. Both successful runs exited with code zero.

## Coordinator integration and remaining qualification

The Go wrapper embeds the tested module and attaches it through the official
`--extension` interface when a scoped coordination locator is available.
Coordinator discovery now verifies signed provider snapshots and native socket
identity, then durably admits conversation advice before private typed RPC.
The wrapper validates a session capability against the original retained claim
at the last write boundary. Receipt maintenance uses the same retained request;
it does not replay input. API discovery documents the owner-scoped inventory.

`TestOfficialPiCoordinatorEndToEnd` passed on macOS with the official binary
under the race detector (7.087s for normal and lost-reply cases). It uses a real PTY, actual WebMux wrapper,
provider RPC, capability callback, admission ledger, reviewer and receipt
maintenance. A private fake provider receives the next actual native request
containing one reviewer finding. The original advice-only custody stays intact;
repeating its ID makes no additional native model request. Missing capability,
administrator JWT, another provider, wrong invocation/run/content and another
account are refused. Terminal mode removes coordination while retaining the UI.
The same normal/lost-reply controller passed on Linux ARM64 (2.52s), using an
isolated official npm installation and no paid provider calls. See
[the controller receipt](controller.json). The fixture uses a trusted test
launcher, so it does not establish production launcher qualification. Linux
AMD64 and Windows qualification remain outstanding. Automatic Pi recovery, goal control, exclusive
stop fencing and host migration remain unqualified.

The module removes write availability at `agent_end` and creates a new run ID
at the next `agent_start`, excluding retry/compaction gaps. Full native retry
and compaction controls remain to be qualified before production activation.
The default call omits `triggerTurn`, rather than setting it true; the fixture
refuses idle calls synchronously before invoking Pi. This must remain true in
the production implementation.

The Go native observer test passed with the official Pi binary under the race
detector (2.127s). The full recovery and browser integration packages passed
under the race detector (32.090s / 1.421s); work-source freshness and tamper
controls passed (1.105s). Go vet and the server build passed. Pi can buffer its
first journal entries until the first assistant response, so missing first-turn
journals remain unavailable rather than being fabricated or inferred.

The final socket control also splits a Unicode code point across separate
writes and verifies exact advice in both the native journal and the next model
request. Socket connect and read phases each have a 750ms deadline.

The final native Go control test exercises a successful custom message as well
as observation: missing permits, a permit revoked at the last pre-write check,
and stale generations refuse input. It verifies the next actual model request
contains the original advice, distinguishes queued/journaled, binds readback to
its content digest, and repeats the same request without another model input.
The opt-in native race run passed in 2.127s. Full recovery/browser race tests
passed in 30.876s / 1.456s, followed by vet and server build.

The interactive later-run control then submits one additional fixture user
prompt, confirms a new native run ID, and retrieves the old receipt from native
journal data after cache eviction. The positive control therefore has three
provider calls (initial, steering continuation, subsequent fixture prompt); the
append-only negative control has two (initial, subsequent fixture prompt).
Both retain exactly one custom message. This is not a replay of the advice.
The later server-level test above covers coordinator mode, owner/capability checks
and durable admission separately from these low-level permit controls.
