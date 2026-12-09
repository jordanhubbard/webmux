# Physical two-host continuation steering and goal resumption

Issue #1049, draft PR #1104. Disposable official Codex 0.174.0 jobs moved from Meateater to Madmax over the production pinned HTTPS handoff protocol. Source and receiver have distinct kernel boot identities. All three receipts in `receipts.json` passed on both hosts, preserving original task authority, scope and cumulative accounting through independent validation and acceptance. Provider replies are deterministic; no production job was moved.

- Steering: the destination reviewer acquired original-authority admission, sent native steering and read the retained acknowledgement on repeat without another send.
- Paused-goal resume: the fixture owner paused the actual admitted native goal. Disabled destination resume policy refused the operation; enabling the configured policy allowed original-authority resumption of the same goal. Repeating the request after the goal became active read the retained acknowledgement rather than sending again. Both servers require resume permission.
- Steering after restart and lost preparation reply: the receiver Server was closed/recreated after durable preparation and its successful reply was dropped. The source Server was closed/recreated after verified original stop. The same original task then accepted steering and completed once.

These are physical multi-host native integration runs, with binary and log digests retained. The restart scenario is Server Close/New, not an abrupt OS process kill or machine reboot. It does not qualify arbitrary unmanaged processes, remote SSH/service-manager work, repeated migrations or the entire failure matrix.

The resume test found an acknowledgement lookup wrongly gated by current paused status: after successful resume the goal is active, so repeats could not read their own retained outcome. Cached admission lookup now precedes fresh operation readiness; readiness and the exact paused-goal binding are still required before any new native effect. Receipt auditing also avoids recursively acquiring the coordinator read gate when a mode-change writer is queued. A focused race test proves initialization progresses under an already-held read gate and lets the waiting writer finish afterward. Focused HTTP race tests passed in 13.839s; Linux vet and Windows HTTP cross-compilation passed.

Production activation and release remain separate from this qualification.
