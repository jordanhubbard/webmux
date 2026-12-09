# Local work interface

Tracking: [#1019](https://github.com/jordanhubbard/webmux/issues/1019), part of
[#1009](https://github.com/jordanhubbard/webmux/issues/1009).

The WebMux server owns fleet observation and placement reasoning. A coding CLI
can report progress and read its own work without inspecting peer inventories,
hardware, remote claims or global task ledgers. Terminal mode provisions no new
coordination capabilities and refuses these operations. No model call is needed
to read or report local work in coordinator mode.

Qualified native aliases expose `webmux_work_status` and `webmux_work_report`
through the existing private stdio MCP adapter. The shell equivalents are:

```sh
webmux coordinate status
webmux coordinate status --after 17
printf '%s\n' '{"request_id":"validation-progress-001","action":"work","text":"Validation passed; awaiting human review"}' | webmux coordinate report
```

The private session listener exposes `GET /work?after=N` and `POST /report`.
The existing session capability, exact broker incarnation, live account,
coordinator mode and current policy are rechecked at admission. Neither route is
an administrator API. The client reloads its private access file on every call,
limits bodies and responses, refuses redirects and sends capabilities only to
the existing loopback/private SSH socket transport.

`webmux-local-work/v1` returns only the caller's member record, retained tasks
whose exact execution custodian and verified project match, its inbox and its
own local legacy claim/reservation records. It exposes no peer inventory,
capacity summary, steering lease, dispatch body or native credential. Local
reads use retained project verification; they perform no Git, peer, native task
or model probes. A missing project binding withholds task scope rather than
probing other hosts. Background server maintenance still refreshes context.

Retained task scope, requirements and execution state come from the durable
ledger. They describe existing custody; they are **not new assignments or
execution admission**. Every response has `execution_admission: false`.
An empty list cannot establish that a native agent has no work. At most 100
matching tasks are returned; `tasks_incomplete` indicates further matches.
Inbox reads inspect at most 100 records per call, advancing `next_cursor` even
past entries withheld after a project change. Restart the cursor from zero if
`history_epoch` changes. Reading does not record receipt or acknowledgment.

Reports accept one strict JSON object containing `request_id`, `action` and
either `text` or `record_id`. Unknown fields are refused. Supported actions:

- `work`: up to 1024 bytes of progress text, explicitly self-reported. Reviewers
  receive it as untrusted evidence tied to the exact session incarnation.
- `delivered`, `acknowledge`, `complete`: explicit inbox receipts, in that order.
  `complete` means the message was handled; it cannot complete a native goal,
  transfer custody or authorize another worker.

Keep a stable request ID for retries of the same intent. A changed body under
the same ID is refused. Progress, message receipts and task custody survive
server restart independently of model availability. Text cannot alter the
reviewer's mission, permissions, original goal or required validation.

The legacy `view`, `act`, `wait` and MCP coordination tools remain compatible for
explicit claim/reservation and peer-message workflows; their previous conflict,
lease/fence, renewal and stop checks still apply. New shared edits and heavy work
must still use that protocol until server-owned execution admission is available.
Local status is not an
exhaustive remote reservation inventory, and a recorded local reservation may
already be expired. It never grants permission to continue work under an old
lease. Agents should not repeatedly run global discovery for ordinary progress.

Existing coding processes and MCP pipes are preserved during deployment. A
running old adapter retains its original tool list and conversation guidance;
new adapters get the local tools and updated instructions. No running CLI is
restarted merely to replace its guidance.

New shared native daemon starts remove the launcher's `WEBMUX_*` variables and
`CODEX_THREAD_ID`/`CODEX_SESSION_ID`. Grant locators, recovery keys and private
signing-file paths belong only to the explicit conversation registration. Normal
owner configuration, including `CODEX_HOME` and an explicitly supplied provider
environment, is preserved; no provider credentials are discovered. This controls
future starts. An already-running daemon is neither restarted nor claimed to
have a sanitized environment by this change.

This interface does not yet supply autonomous resource admission, a delegated
worker lifecycle, remote task authority routing or verified handoff. Those
remain prerequisites for replacing the legacy reservation protocol entirely.
