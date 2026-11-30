# Current #816 PR integration candidate

[Retained heads](constituents.json) include #827/#830/#831/#833/#835/#836;
#833 is already in #835's ancestry. Draft #682 is excluded pending its original
authority prerequisites. Original failed outcomes remain failures. Current
combined native/CI admission is required before main integration, independently
of these component receipts. No release or full-roadmap acceptance is claimed.

The public Linux `make test` at cb7aa053 exits0 with412 frontend and1,416 E2E
passes, zero E2E failures and13 existing opt-in/platform skips. Lint passes.
The [receipt](linux-before-final-cache-correction.json) and gzip log retain that
source boundary. Subsequent code changes preserve Go's implicit compiled-package
cache under private XDG isolation and add Windows-only failure metadata; this
older Make run does not qualify those additional paths. The original20-case
Mosh workload must finish within its unchanged12-minute budget on the corrected
combined source. Driver-cache and Go-cache controls fail against their original
helpers and pass with the corrections; no deadlines are extended.

At7b777f01, both [native Windows AMD64](windows-amd64-migration.json) and
[native Windows ARM64](windows-arm64-migration.json) package cohorts pass the
new wrapper migration and original service controls. Each retained log has
three injected legacy-hash refusals preserving the real running service,
three actual stopped-legacy/unknown-byte/read-only-XML rollback controls,
three complete child-exit/transcript drains and service sequences, and two
installed-MSI clean/upgrade/uninstall passes. The actual old wrapper is not
executed in the stopped-file migration control. These component results do not
qualify the combined Go/runtime source, the separate full ARM64 inventory or
browser-renderer emulation as native ARM64 browser evidence.

#837 retains the separate native ARM64 positive descendant-ownership refusal.
The combined source adds test-only worker phase metadata: started, returned or
refused, numeric native error codes, and original root-handle liveness/creation
checks on failure. Receipts contain no paths, file contents, arguments,
environment or arbitrary error messages. Original readiness, assertion and
worker deadlines stay unchanged; no observation retry is introduced. Both
Windows architectures cross-compile locally; native cause/repair remain open.
#834 likewise remains open after its failure-only reply-phase diagnostics.
The full acceptance source inventory now retains81 criterion-body hashes.
