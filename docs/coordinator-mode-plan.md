# Terminal and agent coordinator modes

Tracking: [#1004](https://github.com/jordanhubbard/webmux/issues/1004).
This checklist tracks the complete implementation goal. Passing the first
milestone does not establish fleet placement or task handoff acceptance.

Implementation checkpoint (2026-12-06): #1005 contains the mode boundary;
#1007 contains hardware evidence, its inspector and authorized peer context.
Local race, contract, frontend and browser checks pass, and isolated hardware
binaries passed natively on puck, sparky, madmax and meateater. The PRs await
merge/CI disposition; no production fleet service has been changed for this
milestone. Windows MSI fixture ownership/diagnostic failures also occur on main
and are tracked separately in #1008. Next: durable exclusive task/steering
ownership and real CLI acknowledgement/admission adapters, then placement,
verified handoffs and preserved-custody rollout.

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

- [ ] Explicit persisted major-mode switch, default Terminal; Settings/API and
      legacy policy use one switch. Terminal starts no reviewer/agent maintenance,
      provisions no new agent capabilities, and retains inert model settings.
      Turning it off cancels model requests and fences agent actions without
      replacing terminal processes. Unit, race, browser and real PTY checks.
- [ ] Timestamped, bounded local hardware observations: CPU utilization/load,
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
