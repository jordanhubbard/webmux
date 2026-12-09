# Receiving native Codex conversation items

A native Codex runtime advertising `session.items` supports authenticated GET
`/session-access/v1/runtimes/codex/sessions/{id}/items`, optionally with one opaque
`cursor` query value. The corresponding explicit peer route is
`/session-access/v1/peers/{peer}/runtimes/codex/sessions/{id}/items`, with the
existing fresh peer selection header. The existing `session.read` scope and
runtime audience authorize this owner-requested read capability. Generic HTTP
profiles, MAC runtimes and terminal streams do not acquire native transcript
support merely from having that scope.

The response uses `contract: cooperating-sessions/v1`, `runtime`, `session`,
`items`, `next_cursor`, `scanned_items`, `omitted_items` and `observed_at_ms`.
Items are newest first. Each page scans at most 20 native items and projects:

- `userMessage`: native item ID, native turn ID where present, text content and
  native client-message ID where present.
- `agentMessage`: native item/turn IDs and actual assistant text.
- `commandExecution`: native item/turn IDs, actual aggregated output, native
  status and exit code where present.

Every item includes `truncated`. Text is limited to 4096 UTF-8 bytes; truncation
preserves code points. Reasoning and other item kinds are counted as omitted.
Attachments, file bytes and arbitrary native fields are excluded. Text and
command output may themselves contain secrets; they remain authorized private
conversation data, never bridge instructions or execution authority. Unknown or
malformed native pages fail as unavailable rather than appearing empty.

The receiver applies current native owner/private exclusions and exact ID,
creation time and working-directory checks before and after each page. Cursor
AEAD binds the native continuation to that same identity, runtime incarnation,
grant/credential and privacy revision, with a five-minute expiry. Revocation or
changed identity withholds output. Each upstream page is a separate observation;
appends are not frozen across pages. Native reads never resume/attach a session,
start work, answer a decision, modify settings or replay a submission.

The bridge exposes `runtimeRead` in the existing `omni_webmux` tool and stable
routing gateway. It returns camel-case item/cursor fields and labels content as
untrusted session data. Voice divides an observed native page into its existing
bounded continuation slices; exceptionally escaped text is further truncated
and flagged to fit an individual voice result. Finish `voiceContinuation` before
following upstream `nextCursor`. These slices preserve observation provenance,
not fresh write readiness.

`runtimeMessage` remains the separate send operation. Its native acknowledgment
proves admission, not execution. Correlate a returned `clientMessageId` with that
original receipt's native ID, and use the corresponding native `turnId` for
replies/output. If those identifiers are missing, do not infer correlation from
proximity, active-to-idle status or a receipt. Actual command success requires
native completed output with exit code zero; other execution claims must identify
their actual evidence. A read may be repeated; a failed/uncertain send is never
repeated to obtain a reply.


Session-client expiry is an administrator lifetime choice. An omitted expiry is
non-expiring; a supplied date must parse correctly and remains enforced. This
never changes owner, scope, runtime audiences, route restrictions or revocation.
Native-bridge credentials retain their existing mandatory-expiry contract.
Existing finite grants are never extended or converted automatically. Runtime
activation must precede an approved expiry removal when upgrading an older
receiver which requires finite session-client grants.
