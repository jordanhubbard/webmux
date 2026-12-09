# Reactive discovery refresh evidence (#965)

The combined candidate requests a discovery query after an enrolled, pinned peer
fails its existing endpoint proof, then consumes new observations within the same
eight-second reconciliation round. Idle queries stay thirty seconds apart;
extra requests coalesce to at most one per second per browser. The original four
peers per round, four candidate probes, TLS key/node/account proof, credential
separation and compare-and-swap persistence remain. No unsolicited service or
hostname records are added, and discovery-disabled policy cannot request queries.

A separate regression fixes node service assembly: system hostname A/AAAA records
can describe interfaces where an explicitly bound WebMux listener is unavailable.
Those records must neither replace a node service response's source address nor
refresh a departed node. Generic DNS-SD hostname address resolution remains.

## Retained before/after evidence

The [receipt](receipt.json) preserves three diagnostic native Linux AMD64 receiver
and Linux ARM64 controller cases. The application qualifier is byte-for-byte
unchanged, including all eight checks, the original20-second migration predicate,
refusal behavior and cleanup. Only a generated private DNS-SD service name differs
in each build stage, so other applications querying the standard service cannot
select a favorable timing phase. Both binaries explicitly report modified source
and verify the generated namespace before launch. These are controlled diagnostic
builds, not exact-source or installed-fleet admission.

- `c8cb88b0`: first three application checks pass; migration times out at20000ms.
  The new endpoint is directly reachable by TLS, but its bound-address candidate
  is absent. All three cleanup actions complete.
- `0b78363a`, query refresh alone: the same migration gate fails. New-port metadata
  appears on an unrelated IPv6 address while the bound IPv4 candidate stays old.
  The captured source-address regression fails on this source, independently
  confirming that hostname-only traffic changes/refreshes a node endpoint.
- `fc2617c8`, query refresh plus node source preservation: all eight original
  lifecycle checks pass, including background migration, controller restart,
  expiry, rejoin and policy-disable. Source stays unchanged/clean and all owned
  resources close. The same regression and generic-hostname positive control
  pass with Go race checks in discovery/httpapi.

On final runtime source, the separate [transport control](../discovery-replacement-timing-965-2026-12-05/README.md)
retains its idle20-second timing negative and next30-second-query diagnostic.
Explicit refresh delivers the replacement inside the same20-second gate. This
separates normal cadence from reactive delivery without lengthening a deadline.

The first attempted node-file overlay did not apply because cmd/build stages
source under a new path. Its successful eight-check run is retained solely as a
standard-namespace lifecycle pass. The private adjudication and original receipts
remain, and the corrected build-helper overlay verifies the actual binaries.

## Reproduce the diagnostic namespace

Use the [preparer](prepare-namespace-overlay.py) with a clean checkout and a fresh
absolute private output directory:

```sh
python3 docs/validation/discovery-reactive-refresh-965-2026-12-05/prepare-namespace-overlay.py /absolute/clean/checkout /absolute/fresh/private-output
```

Use the reported overlay through `GOFLAGS="-p=2 -overlay=/absolute/fresh/private-output/overlay.json"`
when running the original `webmux/scripts/qualify-discovered-application.mts` with
its authorized two-host inputs and `--lifecycle --migration-after-refresh`.
Keep physical addresses, raw candidates, generated credentials and full receipts
private. The helper changes only its owned build stage, marks source modified,
and refuses to launch a binary lacking the namespace. Existing output is refused.
Source anchors fail closed if the build helper changes; inspect before adapting.
Run standard-namespace exact-source qualification separately with no overlay.

This is a timestamped evidence checkpoint. Final exact-source full repository,
standard-namespace/native refusal, current-head hosted, normal integration and
actual-main checks were still required at its receipt timestamp. The original
4aecd647 failure is retained; these controls do not uniquely reconstruct its
missing per-attempt observations. Full #965/#968/#631/#816 acceptance, all137
source requirements and all16 ordered release gates remain required. No installed
service, real account, MAC authority, network policy or user session changed.
