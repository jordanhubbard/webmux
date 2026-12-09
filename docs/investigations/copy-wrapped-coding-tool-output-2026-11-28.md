# Copying wrapped commands from coding tools

The owner reported added line breaks when copying commands between Codex
sessions, mostly in full-screen coding-tool output (WebMux #800). The evidence
currently points toward application formatting. No WebMux newline-rewriting
change is justified by this investigation.

## Reproduction and distinction

Against unchanged WebMux application source `5c38c2ce877b11783d439cfe420694a85b9908c8`,
actual browser tests create a PTY, print one long logical line followed by an
intentional newline, select through multiple rendered rows with the mouse, and
inspect the real host clipboard. Fresh output and reconnected/snapshot output
preserve the continuous logical line and the intentional break. Automatic copy,
keyboard copy and the toolbar Copy action have explicit clipboard checks.

A controlled application that instead emits CRLF between display-width chunks
reproduces the reported symptom. The original diagnostic assertion expected
one logical line and failed, showing the application-provided row breaks in the
clipboard. Its failed log and browser attachment remain private. This is an
intentional wire-level reproduction, not an actual Codex runtime trace.

The regression distinguishes these cases: terminal soft wraps join; application
hard newlines stay. The same PTY fixture then supplies original source text
through OSC 52, and the clipboard receives the exact original logical line plus
its intentional newline. Platform CRLF/LF encoding is normalized only in the
test comparison; additional line breaks and characters are still significant.
A preliminary narrow-viewport run also passed, but it did not establish a PTY
column change and is not counted as terminal-resize qualification.

## Codex source evidence

The read-only Codex checkout at `00d3e8c2ac9694e5c0fa4891f198b52455a17467`
has two explicit policies. The committed
[history policy selector](https://github.com/jordanhubbard/codex/blob/00d3e8c2ac9694e5c0fa4891f198b52455a17467/codex-rs/tui/src/app/resize_reflow.rs#L245)
chooses terminal wrapping for raw output and pre-wrapping otherwise. The
[history writer](https://github.com/jordanhubbard/codex/blob/00d3e8c2ac9694e5c0fa4891f198b52455a17467/codex-rs/tui/src/insert_history.rs#L123)
splits pre-wrapped lines and writes CRLF between rendered rows. Once those
bytes reach a terminal, a visual formatting break is indistinguishable from
an intentional command newline without application-level source information.

This establishes a concrete source mechanism consistent with the report; it
does not prove the exact bytes emitted by the owner's affected session. The
installed Puck CLI reports 0.172.0; its executable contains the copy menu and
raw-output feature descriptions. That is command-surface evidence, not an
end-to-end test of that installed Codex session. The inspected source checkout
is separate from that installed executable. No Codex source, owner profile,
credentials or running session was modified.

## Follow-up on native Codex and terminal resize

An official Codex 0.174.0 inline TUI on macOS ARM64 ran in a disposable
profile against a loopback fixture. At 52 columns, two logical code-block
lines produced five display rows separated by four literal CRLF pairs.
Sending `/raw on` made the same TUI redraw the existing response with exactly
one CRLF between the two original logical lines. The redraw did not issue a
model request. This establishes the application boundary directly from PTY
bytes. The fixture used `--no-daemon` and a synthetic response.

The browser regression now reconnects the live PTY, reduces its width via
Display settings, checks the width echoed by the PTY, and verifies clipboard
contents across the reflowed rows. It exercises automatic, keyboard and
toolbar copy. A partial selection starts mid-line and ends after the first
four characters of the next line, retaining the intentional break. The
original owner conversation is separate from these controlled reproductions.

## Copy commands from their source

In the source Codex session, use `/copy` and choose the relevant code block or
response. In Codex fullscreen mode, use its transcript block selection and
Enter to copy. Use `/raw on` when ordinary terminal mouse selection is preferred;
`/raw off` restores formatted output. See the current official
[Codex command reference](https://learn.chatgpt.com/docs/developer-commands?surface=cli#copy-the-latest-response-with-copy).
These commands retain the application's source text rather than asking the
terminal to infer which rendered rows belong together.

Do not globally strip clipboard newlines: that would join separate shell
commands and damage multiline code. The current WebMux tests establish its
soft-wrap, hard-break and source-text clipboard behavior on the tested browser;
other providers and the owner's exact native reproduction remain unverified.
Issue #800 remains open for that provider-specific follow-up.

## Qualified source and deployment boundary

The final [receipt](copy-wrapped-coding-tool-output-2026-11-28.json) binds test
source `7f9a93fde537b78fbbfbc5ceeedb2c3e9746762a`, test/fixture hashes and the
retained diagnostic failure. Full local Make test/lint pass: Go/race, strict
TypeScript, 500 frontend, 308 helpers/three existing skips and 1,421 E2E passes
with 22 existing skips. This adds three copy regressions to the prior E2E set.

Puck's running WebMux bundle still reports 1.4.5 and its source is unattested.
These development-source results do not qualify that installed service. No
installed WebMux service, Codex profile or native account was changed.
