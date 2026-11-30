# USB relay cancellation release ordering (#900)

Native Linux ARM64 server race job142000979657, run46462145909, fails the
unchanged `TestDuplexHalfCloseAndRelease`: both relay calls finish, but the
original100ms TCP probe connects to the released loopback address. The complete
34,761-byte failed log has SHA256
`05359e68d66a93c5ae0b2f9906e1ebab36b65bde04a736497bc774c07e334726`.
Its relay implementation is byte-identical to main `e1423bb2` (Git blob
`85b0c8d8128913f52c5d9c25ced3cc43b959d0ce`); the failing feature candidate
changes reservation diagnostics elsewhere.

## Demonstrated shutdown race

The relay closes its listener from both the main receive path and a cancellation
goroutine. It previously joined accept/read pumps but did not join that closer.
Go1.27.4's `internal/poll.FD.Close` returns the already-closing error immediately
when `fdMutex.increfAndClose` finds the closed flag. The first closer can still
hold a reference before the descriptor is destroyed. Accept can meanwhile
observe that flag and return. Thus another Close and the accept-loop wait do
not establish completion of the first Close.

The regression fixture holds that first Close, allows Accept to report closure,
and lets the main path's concurrent Close return already closed. A real loopback
socket remains owned and reachable throughout the hold, excluding unrelated
port reuse from this controlled observation. The original relay then returns
before listener release: the negative control fails its specific ordering
assertion. The repair joins the cancellation goroutine before returning; the
same fixture passes after releasing its Close barrier.

The original native log contains an address probe rather than the original
socket's identity. This control proves a matching release-order defect; it does
not identify the exact original native schedule or exclude port reuse in that
historical observation. Original first failures remain retained.

## Repair and qualification boundaries

A completion channel joins the existing cancellation closer after accept/pump
cleanup. No payload, protocol, half-close, stream limit, error classification,
expiration or original test assertion/deadline changes. In particular, the
original three-second shutdown waits and100ms probe remain unchanged.

All37relay tests pass with race detection and no skips, including the original
binary duplex/half-close/release case, concurrent streams, expiry, lost exporter
and protocol/truncation controls. The complete server suite on this main-based
candidate passes1306tests with29existing skips; vet and both Windows target
cross-compiles pass. These results do not qualify the larger #803 feature tree,
native Linux ARM64 rerun, other native targets, reviewed canonical integration
or complete #816 release acceptance. Those remain required on final source.
