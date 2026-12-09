# Native migration after a fresh discovery response (#965)

The clean `4aecd647` native run fails the original 20-second port-migration gate.
The later `4669d984` run passes all eight lifecycle checks without a product
change. Both observations remain retained under
[#965](https://github.com/jordanhubbard/webmux/issues/965); the later pass does
not identify the original cause.

The optional `--migration-after-refresh` mode requires `--lifecycle` and cannot
be combined with the manual-fallback, duplicate-host or changed-node modes.
After the original browser-driven enrollment, it waits for a new observation
of the exact receiver following a five-second settling interval. It then
restarts that receiver and applies the unchanged 20-second migration predicate.
The fresh-observation precondition has its own 38-second bound; it does not
extend the migration gate or permit a later observation to pass a failed gate.
Snapshots and failure-only directory/candidate/native TLS observations stay in
the private receipt. All original lifecycle checks and cleanup remain.

This tests a source-derived hypothesis: the custom service transport answers
queries, its browser queries every 30 seconds, and endpoint maintenance samples
candidates every 10 seconds. The controlled native run at `fcfcd71a` passes all eight lifecycle checks,
including unchanged 20-second migration, departure/expiry, rejoin and final
zero-UDP inspection. The receiver restart is requested about 312 milliseconds after
the fresh observation. Source identity remains clean and unchanged; all three
cleanup actions complete. The [sanitized receipt](receipt.json) retains source,
times, hashes and checks while raw addresses and directory records remain
private. All five strict TypeScript projects pass. This control does not
reproduce or explain the original timeout; #965 remains open. No cause,
repair, complete discovery, MAC authority or release acceptance is claimed.
Production Go, dependency graphs, the 136 source criteria and 16 ordered release
gates are unchanged. Installed services, real accounts, network policy and user
sessions are untouched.
