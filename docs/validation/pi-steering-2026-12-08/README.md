# Official Pi native steering qualification

References #1090, part of #1004 and #1030. These are prerequisite native API
controls, **not completed WebMux Pi support**. No production session, provider
credential, agent binary or global agent configuration was changed.

The installed official `@earendil-works/pi-coding-agent` 0.84.2 was launched in
its interactive TUI inside a real Unix PTY on macOS ARM64. A fixture extension
used the documented custom message API. A private project, home, agent config,
session journal and loopback fake OpenAI-compatible provider isolated the test.
Only PATH and fixture-specific environment variables entered the child. No paid
provider calls occurred. Python 3 supplies the PTY; Pi's RPC mode is not used.

Run from the repository root with Node and the installed official Pi on PATH:

```sh
node scripts/qualify-pi-steering.mjs --tui
node scripts/qualify-pi-steering.mjs --tui --append-only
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
duplicates and idle-time advice are refused by the fixture. These refusal checks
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

## Remaining integration

The generated fixture extension is deliberately not shipped as a production
endpoint. Production work must bind a live Pi process incarnation and native
session/run, verify coordinator mode and current session grants on each write,
honor extension opt-outs, persist dispatch intent and correlate native receipt
with delivery before claiming success. It must handle timeout/reconnect,
session switching, revocation and restart without replaying advice or activating
idle work. Existing Pi processes without the extension have no qualified hot
injection path. Pi goal control, exclusive stop fencing and host migration have
not been established by these tests.

An active run is broader than streaming: retry and compaction windows require
additional runtime qualification before choosing a production delivery guard.
The default call omits `triggerTurn`, rather than setting it true; the fixture
refuses idle calls synchronously before invoking Pi. This must remain true in
the production implementation.
