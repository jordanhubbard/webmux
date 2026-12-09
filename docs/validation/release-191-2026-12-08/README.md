# v1.9.1 release fixes

Tracks #1110, #1108 and #1109 against v1.9.0 main
`cda8d4961c0aa4183f00a2c0de3dd7ede94382c6`.

## Credential replacement regression

`TestFleetCredentialReplacementPreservesNativeSessionAccess` exercises a real
HTTP receiver with separate native and coordination-only grants. Ordinary fleet
credential edits preserve native access, invalidate stale peer selections and
leave the new fleet credential selected. Native credential rotation is explicit:
a coordination-only credential is refused without changing the directory;
a replacement native grant is checked against the original principal and all
enrolled runtime audiences. Cosmetic edits preserve both credentials. Directory
read APIs expose neither credential and an unenrolled peer remains unenrolled.

A source overlay removing only credential preservation fails this same test:
HTTP 403 instead of 200 on the native description after the fleet credential
edit. The corrected implementation passes. Authorization/refusal/transport
responses are independently tested without reflecting private receiver bodies.

## Migration diagnostics

The receiver classifies missing project authority, private path prerequisites,
unavailable execution manager/native profile, and retained identity conflicts.
Only allowlisted public codes traverse pinned peer transport. Unknown, oversized
or arbitrary private errors are not reflected. The source rechecks peer authority
before accepting a diagnostic. A diagnostic grants no retry, stop or fencing
permission.

The existing Linux source-refusal control retains its original 403 negative and
adds a real pinned-peer 409 prerequisite response. The original task, lease and
handoff remain unchanged; the owner sees the repair hint. Existing admission
privacy/revocation controls retain their refusals. Settings reads the last
process-local diagnostic without retrying work; it is explicitly advisory.

## Backlog and recovery evidence

All 124 originally open issues have a disposition in
[the backlog inventory](../../backlog-2026-12-08.md). Fifty obsolete fork/campaign
items and three already-shipped fixes were closed with explanations. Current
WebMux defects and unfinished features remain independently tracked. Review of
the 13 open PRs found dependency updates and two current feature/infrastructure
drafts, rather than another obsolete fork PR to delete.

The original #1099 Linux ARM64 artifact (16135449913, run47985124022) is retained.
It records live=true, shell_ready=false, host_revision=3 and no control instance
through the original five-second readiness poll. The snapshot shows a lost
viewer while the provider remains connected. This confirms missing readiness,
not replay duplication or successful task recovery. No causal repair is claimed;
#1099 remains open and its original assertions/deadlines remain in ordinary CI.

## Validation scope

Focused macOS ARM64 race tests and native Linux AMD64 protocol tests pass for
credential and diagnostic behavior. The credential-removal negative fails at the
intended native authorization assertion. All 510 frontend tests, strict source
checks, frontend lint/build and affected Go vet pass during development. The
final candidate's checks are recorded in its PR/CI; publication still requires
CI, Packaging and Windows ARM64 qualification for exact integrated main.

An initial local recovery browser attempt could not launch an absent managed
browser. A subsequent attempt selected installed Chrome but correctly refused
when release metadata changed while staging its executable. Neither is a
recovery pass or a new product defect. Final recovery qualification must hold
source fixed. No worker reboot or native coding-job restart was performed.
