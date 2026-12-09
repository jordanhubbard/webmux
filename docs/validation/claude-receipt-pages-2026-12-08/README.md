# Interactive Claude receipt reconciliation

References #1092. A production advice dispatch remained uncertain despite
having been consumed by the original official Claude 2.1.337 conversation.
Read-only examination found the exact input SHA256 and original sender PID/start
in a native `attachment` / `queued_command`; the following `api-request-blob`
included that attachment's exact rendered content. The receiver had changed cwd
to a worktree. These are conversation-scoped records, not exact-turn execution
or stop/handoff evidence.

There were two independent gaps: the old receipt matcher accepted only the
native print-mode user-row shape and required the registration cwd; it also
searched only the last 256 KiB. By diagnosis time the relevant records were
roughly 500 KiB behind EOF in a 4.7 MB journal. Print-mode native qualification
had not established interactive journal-format parity.

The new bounded reader scans pages across maintenance passes, retaining its
private cursor. It binds the native session/incarnation, original input digest
and sender identity, pinned native file and initial append boundary. It finishes
the scan before acknowledging so duplicates on later pages remain uncertain.
Interactive attachments require exact authenticated input and a later native
API-request record with the exact rendered context. Queue records, unconsumed
attachments and unrelated echoes do not qualify. Before ACK it re-reads the
candidate/context proof and rechecks the receiving native incarnation.

The opt-in `TestEnrolledAdviceReadbackOnly` read that actual retained dispatch
and confirmed delivery across **19 pages**, without calling `SendAdvice`,
editing a native journal, starting a worker, making a model call, or replaying
input. Its request file was private and explicitly selected by the owner. It
checked the original native incarnation from retained custody. This proves
native receipt parsing; the running service's durable pending record remains
unchanged until the reviewed fix is deployed and maintenance reconciles it.

Validation:

- Complete Linux `clauderuntime` tests pass, including both existing print-mode
  versions and the new interactive receipt cases.
- The same package passes Linux race detection (3.077s).
- Negative controls cover attachment without context, incorrect input, sender,
  conversation or context, assistant echoes, duplicates on later pages, replaced
  files, a cursor from another input, and partial/oversized records.
- Targeted coordinator receipt/admission tests pass on macOS under race
  detection (5.139s). Go vet, server build and diff checks pass.

The sanitized receipt retains artifact hashes and results. Private native
paths, input text, sender identity and native journal records stay in the
owner's local audit directory. No agent binary, enrollment, inbound policy or
production session was modified. No steering input was resent.

History/log APIs still use their independent bounded tail. Receipt scanning
targets 256 KiB per page, may finish a record up to 8 MiB, and refuses partial
or oversized records. It is not an unbounded log load or proof of task success.
