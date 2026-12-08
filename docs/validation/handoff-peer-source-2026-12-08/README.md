# Authenticated source checkpoint transport

Issue [#1049](https://github.com/jordanhubbard/webmux/issues/1049), after
`b3d4fea53fbb09ebe39a8a2bfcac5c32c5d06cb7`. Production migration is approved.
This branch remains a draft: source snapshot/checkpoint transport is implemented,
but remote custody commands and the production destination controller are not
wired. Nothing here enables production migration or introduces a release gate.

## Security and behavior

A separate default-off `coordination_handoff` permission is saved on both the
outgoing peer and incoming server grant. It is editable in Manage servers and
the existing server/grant APIs, requires mapped coordination accounts and a
pinned HTTPS identity, and is cleared on incoming summary revocation or source
scope change. Work/message/reservation permissions do not imply it. Native
bridge and session-client grants cannot acquire it. Configuration reads expose
the flag, not credentials. Terminal mode does not perform these transfers.

`POST /api/federation/coordination/handoff-source` accepts only bounded `status`
or `capsule` requests identifying the retained task, handoff, fence and checkpoint
digest. It reads the original source-authority ledger and exact retained capture
receipt. Private paths, caller-supplied stop proofs and native mutation commands
are not accepted. Only the already-selected receiving node/account may read the
snapshot or archive. The source exporter does not pause, seal, stop, launch or
reconstruct source-stop evidence. Source status remains readable after custody
has moved. Archive reads are owner-only, regular, single-link, size-bound and
refuse final symlinks.

The client uses the existing same-channel node/account/TLS proof before sending
the scoped bearer; redirects, plaintext, ambient proxies and changed pins are
refused. The exact source peer/node/account/TLS key is retained in the receiver's
immutable launch record. Archive import requires that reservation before any
network fetch and checks it, the grant and cancellation while reading. Bounded
checkpoint parsing verifies archive/manifest/accounting/file hashes and rejects
unsafe entries. Failed transfers publish no imported workspace and admit no
execution. A lost import reply verifies the existing local capsule without
another download; a changed workspace is refused rather than overwritten.
Source streaming has a deadline and coordinator cancellation interrupts blocked
writes, so disabling coordination can drain the operation.

This is a powerful permission: it discloses the selected workspace, including
its tracked/ignored/untracked files, to the selected trusted peer. It does not
copy native account homes/authentication state. Same-account hostile filesystem
or process tampering is not an OS isolation boundary; the existing managed-native
eligibility restrictions remain. SSH is used for deployment/qualification here;
the application peer protocol itself requires HTTPS and scoped credentials.

## Validation

The official Codex 0.174.0 ONE-HOST fixture on Meateater passed in 4.28 seconds.
It now reads the actual sealed source through `OpenExport`, verifies byte identity,
refuses a revoked export and reads source authority again after custody transfer.
It still completes the original native file work, independent validation and
accepted result through separate source and receiver ledgers. This fixture does
not send its native lifecycle over the new HTTP endpoint.

Separate real-HTTPS tests with isolated source responses passed on native Linux
AMD64: correct source pin/account and same-channel credential order; redirect,
authorization, malformed/oversized and wrong task/fence/checkpoint/stop/receiver
refusals; reserved archive import with original progress; corrupt/truncated/header
failure cleanup; no execution claims; local import-reply reconciliation and
changed-workspace refusal. Source paths/stop-proof/native command request fields
and oversize requests are also rejected by final focused development race tests.
The published HTTP log is a concise test summary with its own digest; the receipt
also retains the full private run's log digest.

Relevant development HTTP/federation/identity/native-bridge race checks passed
(8.969 seconds), with the final request-schema test passing in 2.392 seconds.
Managed routing/journal race checks, Linux vet, Windows AMD64 HTTP compilation,
strict maintained-source TypeScript checks and frontend lint pass. These are
scoped tests, not proof of a production or multi-host native migration.

## Next integration

The source controller still needs authenticated receiver readiness/start/result
observations and remote custody commands. The receiver controller must connect
reservation/import, official native preparation, retained start permission and
readback to those commands, preserving uncertainty rather than replaying a lost
attempt. Source terminal retirement/recovery, activity fan-in, portable linked
worktrees, migration policy/UI/API/evaluator activation and actual multi-host
fault acceptance remain before review, merge, release and all-five-host rollout.
