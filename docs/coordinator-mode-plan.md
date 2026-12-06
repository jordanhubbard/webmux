# Terminal and agent coordinator modes

Tracking: [#1004](https://github.com/jordanhubbard/webmux/issues/1004).
This checklist tracks the complete implementation goal. Passing the first
milestone does not establish fleet placement or task handoff acceptance.

Implementation checkpoint (2026-12-06): #1005 (mode boundary) and #1007
(hardware evidence, its inspector and authorized peer context) are merged into
main at `d6be956fae8d66be30e72b68b77f5437cfceff3e` and deployed to puck, sparky,
madmax and meateater. All four serve the same UI, retain their saved independent
OpenRouter connection, run explicitly in coordinator mode, and return fresh
hardware measurements. All 51 original native pane identities survived rollout.
Protected configuration, mode and hardware endpoints reject unauthenticated
requests. Local race, contract, frontend and focused browser checks passed.
Nonrequired Windows MSI fixture failures also reproduce on main (#1008); the
Linux agent browser fixture now explicitly enables coordinator mode.

#1010 remains a draft task-custody/dispatch integration. Its full evaluator,
coordination, session and HTTP race suites pass, with focused tests for native
acknowledgement versus admission, one-attempt delivery, changed task identity and
blocked/completed task refusal. The current permit path still requires broker recovery-channel task evidence,
which most existing fleet panes lack; signed fixtures do not prove fleet dispatch. The Codex adapter now reads native goals/turns independently of recording and
exposes scoped task metadata to the reviewer. Read-only enrollment qualification
passed on three Codex hosts; a disposable native daemon verified exact-turn
steering, independent receipt readback and stale-turn refusal. Next: connect this
adapter to the durable task permit, qualify Claude, then resource admission,
placement and verified handoff. No completed
handoff or full fleet coordination acceptance is claimed.

## Architecture

The terminal core owns PTYs, local/remote grid federation, transcripts, recovery,
display and native process custody. It requires no model connection. The optional
coordinator owns model-assisted observations and bounded decisions. Coding CLIs
receive local assignments/messages and report results; they do not need to poll
or reason about a whole fleet.

A model proposes a decision. Deterministic server code validates authorization,
project identity, process incarnation, task ownership, reservations, deadlines,
idempotence and evidence before applying it. Model output cannot grant access.
Provider outages stop intelligent steering and leave terminals/jobs running.

## Delivery and acceptance

- [x] Explicit persisted major-mode switch, default Terminal; Settings/API and
      legacy policy use one switch. Terminal starts no reviewer/agent maintenance,
      provisions no new agent capabilities, and retains inert model settings.
      Turning it off cancels model requests and fences agent actions without
      replacing terminal processes. Unit, race, browser and real PTY checks.
- [x] Timestamped, bounded local hardware observations: CPU utilization/load,
      memory capacity/available/pressure, swap allocation/activity, disk free,
      GPU utilization/VRAM/capabilities. Unsupported and stale values are unknown,
      never zero spare capacity. No model-selected commands or target paths.
- [ ] Authorized, project-scoped remote evidence and hardware summaries, with
      freshness and provenance. Reuse explicit grants/pinned TLS and owner maps;
      discovery alone never creates access. Cross-owner negative acceptance.
- [ ] Durable task ownership and a single fenced steering authority per task;
      bounded leases and restart/failover behavior prevent competing reviewers.
      Claims explain conflicts; execution admission enforces exclusivity.
- [ ] LLM placement uses observed capacity and real capability/context matching.
      Destination reservations account for simultaneous assignments. Decisions
      and refusals appear in the coordinator pane with evidence and uncertainty.
- [ ] CLI adapters expose minimal assignment, acknowledgement, result and message
      operations. Proposed/admitted/delivered/acknowledged/running/completed/failed/
      uncertain states reflect real acknowledgements, never inference from HTTP
      admission. Uncertain dispatch is not blindly replayed.
- [ ] Cross-host delegation and existing-task handoff validate destination
      context/artifacts and obtain source checkpoint/stop acknowledgement before
      execution transfer. No speculative migration or duplicate execution.
- [ ] Native real-agent and multi-host acceptance covers duplication, conflicts,
      uneven resource loading, stale metrics, expired grants, provider failure,
      coordinator restart and original job custody. Preserve required validation.
- [ ] Deploy reviewed code to puck, sparky, madmax and meateater with explicit
      coordinator mode and the already-validated server-wide OpenRouter settings.
      Verify running job identities, provider readiness and bounded review loops.

Optional transcript logging remains under server control in both modes. Analysis
must distinguish observed elapsed time from measured tool/CPU time; incomplete
transcripts cannot establish productive-work percentages (#995).
