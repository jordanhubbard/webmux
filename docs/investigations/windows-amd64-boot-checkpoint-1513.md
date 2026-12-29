# Windows AMD64 boot-service checkpoint gap (#1513)

## Observation (from the issue)

The published v1.9.20 Windows AMD64 service (ZIP SHA-256
`66d8eb36…99bc0`, executable `5f90a1db…c746f`) installed on the approved
disposable Windows 11 AMD64 guest, with SCM reporting delayed automatic start,
LocalSystem and session 0. Stock Codex 0.177.1 used only the isolated loopback
model. The signed completed and unfinished controls were verified. In the
third conversation, native evidence was `unavailable`, task status was
`unknown` and no signed checkpoint existed. The witness timed out before any
reset. v1.9.19 AMD64 and v1.9.20 ARM64 passed the same three-case test.

## What `unavailable` means in this path

On Windows, a Codex invocation gets `process-state` evidence only when the
private metadata worker (`webmux --recovery-codex-files`) attributes an open
journal under `CODEX_HOME/sessions` to the pinned Codex process tree
(`codex_process_windows.go`). `bindWindowsRebootCheckpoint` signs a reboot
checkpoint only for `process-state` evidence from the current boot. When the
worker refuses, times out or returns no matching journal, the invocation stays
at `unavailable` and nothing is signed. This matches the third case: no
checkpoint before the reset, so there was nothing to recover afterwards.

## Source delta v1.9.19 → v1.9.20 (54075e11..80f220e0)

- `codex_process_windows.go`: only a diagnostic error type was added on the
  earlier-birth refusal. Error text, ownership checks and admission are
  unchanged.
- `golang.org/x/sys` v0.50.0 → v0.51.0: the `windows/` package differs only in
  test files. No API, struct layout or syscall used by recovery changed.
- The other recovery changes are Claude-specific, plus a protocol decoder
  change for truncated frames.

No architecture-specific source change explains an AMD64-only regression.
The cause is still unattributed, so the next native run must capture the actual
refusal. Before this change, the opt-in diagnostic reported only the worker's
last phase. It could not say which ownership check refused, and it gave no
native code. Several refusals (root owner mismatch, identity or parent
mismatch, process and path limits, final liveness, request decoding) returned
an unlabeled generic error.

## Diagnostic change

With `WEBMUX_DIAGNOSTICS_CODEX_FILES=1` set for the service's terminals:

- Every worker refusal carries a fixed operation label. New labels:
  `request`, `result`, `process-enumeration-limit`, `process-limit`,
  `process-cycle`, `root-query-foreign-owner`, `<scope>-process-identity`,
  `<scope>-process-parent`, `root-process-foreign-owner`, `path-limit`,
  `scan-exited`. Error identity (`errors.Is(err, errCodexObservation)`) and
  every admission check are unchanged.
- The worker writes one framed record to stderr: the label plus 8-hex-digit
  Win32 and NTSTATUS codes. The parent accepts a record only if the label is
  in the closed allow-list and both codes parse. Records are bounded to 64
  bytes and split pipe reads are handled. Other helper stderr is never copied.
  Paths, users, PIDs and raw error text are not emitted.
- The terminal line becomes
  `Codex journal observation failed: phase=<p> refusal=<label> win32=<n> ntstatus=<0x…> deadline=<bool> elapsed_ms=<n>`.
- If the root Codex process cannot be pinned at startup (which also leaves
  evidence `unavailable`), the terminal line is
  `Codex journal observation unavailable: refusal=pin-root win32=<n>`.

This keeps provider startup (pin), process attribution (identity, owner and
parent refusals) and checkpoint publication (`publish` phase, then signing)
apart in one native run.

## Qualification boundary

This change is diagnostic only. It does not repair or attribute the AMD64
failure. These acceptance items still need the disposable Windows 11 AMD64
guest:

1. Rerun the three-case SCM test under this candidate with the diagnostic
   enabled, and record the refusal line for the third terminal.
2. Repair based on the recorded refusal, then verify all three cases before and
   after an abrupt reset, including how an already published checkpoint
   behaves after reset.
3. Keep the native journal checks and the exactly-once intent checks.

Verified here (Linux host): parser unit tests; full recovery package with
`-race`; `go vet` for linux, darwin and windows on amd64 and arm64; Windows
amd64/arm64 test binaries compile; `cmd/webmux` builds for windows/amd64. The
Windows-native tests (`TestWindowsCodexWorkerRefusalReportsOperation`,
`TestWindowsCodexHelperRequestRefusalIsLabeled`) have only been compiled. They
have not been run.
