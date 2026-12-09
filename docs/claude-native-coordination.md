# Native Claude coordinator adapter

Tracking: [#1011](https://github.com/jordanhubbard/webmux/issues/1011), within
[#1009](https://github.com/jordanhubbard/webmux/issues/1009) and the complete
[coordinator goal](coordinator-mode-plan.md).

## Current boundary

`internal/clauderuntime` is an internal Linux adapter qualified against Claude
Code 2.1.278, 2.1.337 and 2.1.339. The server connects it to administrator enrollment in Settings and
the API, owner-scoped native inventory/logs, the independent reviewer, durable
one-attempt admission and model-independent receipt maintenance. Terminal mode
retains enrollment as inactive configuration and refuses native observations and
advice. Other platforms and native versions remain unavailable. Existing CLI and
optional logging settings are preserved.

Enrollment explicitly binds a WebMux owner, native OS UID, configuration root
and at most 64 native conversation IDs. Finding another registry entry grants
no access. Reads validate owned regular files, protected directory ancestry,
process birth identity, the exact native session and private socket incarnation.
Group-writable authority files or ancestors are refused. No authentication token,
native path or transcript is included in public snapshot JSON.

The adapter authenticates as a native peer using the target's private peer key.
It never impersonates the session's own child, claims permission bypass or changes
inbound policy. The connected socket's kernel PID and UID must match the freshly
selected native process. Revocation, conversation switches, unknown versions,
changed process/socket identity and unqualified phases refuse advice before input.
Version 2.1.278 admits busy conversations; 2.1.337 and 2.1.339 also admit idle
conversations and the native shell phase used for background Bash jobs.
The phase must remain unchanged between observation and the final dispatch check.
Idle advice may start a follow-up turn in the existing conversation. Shell advice
uses the same native next-message queue and does not interrupt the background job.

## Advice is separate from task control

Claude's peer protocol binds a message to the exact native conversation ID. It
has no Codex-style `expectedTurnId` precondition. `SendAdvice` therefore represents
conversation-scoped workflow advice, not an exact-turn task operation. Native
`next` delivery can create a follow-up turn in that same conversation. It cannot
prove checkpoint, source stop, execution transfer or task completion. The
controller records `scope_kind: conversation_advice`, leaves `native_turn_id`
absent and labels execution as uncontrolled. Receipt audit entries preserve that
scope; they do not acknowledge execution transfer.

Each call attempts one native input. It contains a visible dispatch tag and a
bounded text body. The server persists the exact input digest, sender PID/birth
identity and one-attempt intent under its owner/project authority and fenced
reviewer lease before calling. Broker permits cannot be reused for native advice.
The transport alone supplies no durable idempotence or execution admission.
A socket write returns `uncertain`; it does not mean
Claude accepted the input and must not authorize a retry.

An unknown Claude advisory does not prevent different guidance for a new finding.
The coordinator retains up to eight earlier unknown inputs in
`unresolved_advice`, separately from the current `pending_dispatch`, with each
message's original content, digest, sender identity and receipt cursor intact.
The owner API exposes those unknown outcomes honestly. An authenticated late
receipt resolves only its own input, including after a server restart. Reusing
an uncertain request or sending identical uncertain/acknowledged advisory text
under a new request ID is refused. If all nine input slots remain unknown,
further advice is refused rather than growing an unbounded queue. This applies
only to Claude conversation advice; task execution, goal resume and migration
retain their existing exclusive fences.

`ReceiptPage` scans the owned native journal in bounded, resumable pages rather
than relying on a recent display-log tail. The coordinator retains its private
cursor across maintenance passes and service restarts; it never resends input.
A scan pins its file identity and append boundary, checks boundary fingerprints,
rejects replaced/truncated files, and finishes duplicate detection before ACK.
Each page targets 256 KiB and can finish a native record up to 8 MiB. Partial,
oversized, unreadable or unavailable evidence remains unknown. The convenience
`Receipt` method reads at most four pages; persistent callers retain pagination.
Display history remains a separate bounded 256 KiB tail.

Print-mode delivery uses the qualified native user-message record, including
exact dispatch-tagged body, native message/prompt IDs, conversation/version and
authenticated sender PID/birth identity. Interactive Claude 2.1.337 instead
consumes peer input as an `attachment` / `queued_command` with its own native
record ID, source/delivery IDs, `isMeta`, authenticated origin and exact prompt.
That attachment must be paired with a later native `api-request-blob` containing
its exact rendered context. A queue-operation record or attachment alone is not
a receipt. Conversation-scoped advice can follow the conversation into a
worktree; its receipt does not grant task or execution-transfer authority.

Assistant/tool echoes, altered input/context, other senders/conversations and
duplicate matches do not establish delivery. Candidate and context records are
re-read from the pinned native file before a receipt is returned. A missing or
incomplete scan never proves that resending is safe. Readback does not require
the original sender to remain alive, but the receiving native conversation
incarnation must still match. The compatibility field
`native_user_message_id` holds the consumed native record ID; the new optional
`native_record_kind` distinguishes user records from interactive attachments.

On the qualified versions the native record can omit `verifiedLocal` when a peer supplies no
reply address. Exact kernel-derived sender PID/birth evidence remains required;
an explicit contradictory local flag is refused. This is covered by the native
qualification and negative tests.

## Qualification

`scripts/qualify-claude-peer.py --owner-fixture --binary /absolute/claude`
starts a disposable native worker using an isolated home, config root, workspace,
private runtime/socket namespace and deterministic loopback Anthropic-compatible
provider. The child inherits only selected noncredential environment fields and
uses a synthetic fixture key. It cannot use existing sessions or provider auth.
A private child umask keeps the fixture's authority files and journals private.
Only owned fixture processes/directories are terminated or removed.

The `accept`, `hold` and `refuse` cases exercise actual native policy. The
print-mode qualification requires a delivered native user record plus provider input for
acceptance; policy-control observations must come from the expected kernel PID
and UID on this dispatch's unique return socket. Claude 2.1.337's control frames
omit the `orig_msg_id` field described in older unofficial protocol references;
those frames alone are not a reusable per-message receipt API.

To exercise the actual Go adapter, build its Linux test executable and pass its
absolute path with `--client-binary`. The opt-in native test sends through the Go
adapter, retains its sender identity, waits for independent native transcript
readback and reads that receipt again without sending another input. The fixture
returns nonzero when the required evidence is missing.

All qualified exact versions run the same Linux unit tests for enrollment/revocation,
process/session/version changes,
one native write, metadata symlinks, private authority, no discovery-derived
access, exact native receipts, queue/echo/wrong-sender refusals, duplicate records
and bounded-tail uncertainty. These checks do not establish production fleet
controller, resource placement or handoff acceptance.

Add `--interactive` to run the actual interactive CLI in a disposable PTY.
It uses the same synthetic provider, explicit inbound policy and Go sender;
it does not enable permission bypass or inherit real credentials. The qualifier
approves only its synthetic API key in the isolated startup dialog. The actual
Go adapter must independently confirm the native receipt. Claude 2.1.339 produces
an authenticated native user record in this interactive fixture; the separately
qualified 2.1.337 attachment/context matcher remains unchanged.

With the HTTP coordinator test executable, set
`WEBMUX_NATIVE_PENDING_ADVICE=1` for the qualifier to model a controller crash
after persisting an earlier dispatch claim but before native I/O. The later
reviewer input must use the actual native transport and obtain its own receipt
after server restoration, while the earlier input remains unknown and is never
sent. This distinguishes recovery bookkeeping from actual native delivery.

Use `--interactive --state idle` to qualify wake-up after the first synthetic
response, or `--interactive --state shell` to establish a bounded background
`sleep 4` Bash job before delivery. These cases can use `--client-binary` to prove
both the actual Go sender and independent native receipt. All other tools remain
disabled; shell qualification enables only the bounded fixture command. The
qualifier fails if the requested native phase is not reached. Receiver policy
can still hold or deny production advice; these tests grant no permission override.

For unattended advice, the native owner must configure `crossSessionInbound` as
`accept` in a supported Claude settings source. With no explicit setting, a
receiver running in bypass-permissions mode holds messages from peers that do
not assert the same permission class. WebMux deliberately asserts no permission
class and never changes receiver settings from an advisory message. Enabling
WebMux's `allow_advice` alone does not override Claude's native inbound policy.
An owner configuration change can release an already-held message; do not resend
an uncertain dispatch or erase its pending receipt to demonstrate activity.

The primary native behavior is described in Anthropic's
[cross-session messaging documentation](https://code.claude.com/docs/en/cross-session-messaging).
Wire-format references are unofficial and require installed-version qualification:
[cc-peer protocol](https://github.com/mikekelly/cc-peer/blob/main/docs/PROTOCOL.md),
[Go socket transport](https://github.com/PeterSR/claude-code-socket-transport).
This implementation adds no dependency on those projects.

The 2.1.278 qualification (#1068) also exercises an executable retained from
the existing worker, without stopping or restarting that worker. Native
accept/hold/refuse and the actual Go sender plus independent receipt readback
pass against an isolated synthetic provider. The exact version allowlist remains
closed: neighboring releases, prerelease labels and unknown protocols are refused.
These checks establish transport compatibility; fleet enrollment and controller
acceptance are separate steps.

## Server configuration and APIs

Administrators can edit the advanced Native Claude enrollment in Settings or
`GET`/`PUT /api/coordinator/claude/config`. The private `claude-runtime.yaml`
configuration persists across startup. It binds one existing WebMux account to
its service OS UID, configuration root, explicit conversation IDs and separate
observe/advice switches. No second LLM key is involved: the independent reviewer
uses the server-wide provider URL, API key and model settings. Native permission
is separate from permission to use that model.

Enrolled owners can use `GET /api/coordinator/claude/sessions` and
`GET`/`HEAD /api/coordinator/claude/sessions/{id}/logs`. Log availability and
truncation are explicit in JSON and response headers; reading never enables
recording. Owner removal, profile changes, major-mode changes and native
incarnation changes revoke access. Administrator enrollment does not grant other
WebMux accounts access to the owner's conversations.

The actual Linux controller qualification uses a separate deterministic reviewer
provider and real Claude 2.1.337 worker. It verifies one model decision, durable
conversation-advice intent, native transcript acknowledgment after restoring the
server, owner isolation, log availability and Terminal-mode refusal. Restoration
here recreates the server in the same test process; a new OS-process restart and
production fleet dispatch remain separate acceptance work. The conversation
retains original custody and no broker session is created.

The interactive-format regression was found through owner-authorized readback
of a real retained Meateater dispatch (#1092). The original exact input and
kernel-derived sender PID/birth were present in a native attachment and its
rendered context was present in the following API request, but the old matcher
accepted only print-mode user rows. Those records had also moved beyond its
256 KiB tail. The revised reader proved that original delivery across 19 pages
without invoking the send method, changing a native journal or replaying input.
See [the validation record](validation/claude-receipt-pages-2026-12-08/README.md).

## Steering outside a repository

An enrolled conversation does not need Git metadata to receive workflow advice. When native advice is enabled and no repository identity is available, WebMux selects a local namespace derived from the node, WebMux account, runtime and native conversation ID. The audit labels this `native-session`. It grants native message coordination only: ordinary member/file-claim admission, delegated execution, source stop, checkpoint migration and task completion cannot use it as repository proof.

A selected native namespace survives later Git initialization. Conversely, removing Git metadata from an already registered repository task cannot select a new namespace or escape its original authority/pending input. Existing verified repository authority remains in use where it was selected. Current native identity, owner/message permission, once dispatch, receipt readback and Terminal-mode isolation still apply. Unknown/idle native states are not promoted to active work merely to make a session steerable.
