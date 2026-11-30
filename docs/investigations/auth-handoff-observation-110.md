# Authentication handoff phase evidence (#110)

PR #901 source `1262b676ce73f23c9ebab5ea5759a17b49a9e7c2` passed its native
Linux ARM64 Go server race phase, then failed the original device-flow browser
panel assertion in CI run `46472789192`, job `142038845507`. The five-second
assertion did not find the sign-in region. The complete job log has SHA256
`0bef4c518ca73591026214af4cfa9f85a28de230a0b8356f2de54c63ad5b4b6b`;
artifact `15405531545` has SHA256
`f3eb2c50e5d8c290b36d48a74ad2e0274c1f881cdc1143e4488bf81b7103ce6f`.
That artifact contains a DOM error context, without a screenshot or trace. It
does not identify terminal delivery, CLI startup, helper completion or rendering
as the cause. A subsequent passing run cannot by itself repair that failure.

The fixture now retains bounded viewer phase names, input byte/frame counts and
CLI/helper phase timestamps as `auth-handoff-phases.json` in each test's output
directory. It records neither command/frame payloads nor provider URLs, codes or
environment. CLI phase files belong only to this synthetic local fixture and are
removed after its session cleanup. Failure-only Playwright screenshots and traces
cover the same synthetic workflow. Existing real account credentials are unused.

All original assertions, five-second panel waits, 60-second CLI lifetime,
90-second test budget, reload/dismissal behavior, callback mismatch refusal and
authenticated CLI marker remain unchanged. The observations add no waits,
terminal input, retries, browser acknowledgments or production changes. Viewer
send observations are not proof of PTY execution; the independent CLI phase
file distinguishes whether this fixture actually started.

A private negative control withholds terminal input at a Playwright WebSocket
route while forwarding other messages. The original panel assertion fails after
5000ms; the evidence correctly has no CLI phases and records the controlled
withholding. The phase JSON, screenshot, trace and original error context all
exist. The independent control source and results are retained under
`.build/110-auth-handoff-phases/`, outside the maintained test suite. This tests
the diagnostics, not attribution of the original ARM64 failure.

An initial Linux AMD64/Chrome 158.0.8127.88 observation passed both synthetic
flows, before the artifact persistence correction. Final-source checks are
recorded with the PR. These local controls do not qualify ARM64, real identity
providers, SSH-terminal authentication, security keys, native SSO, certificates,
physical mobile devices or assistive technology. #110, #900/#901 integration
and the complete #816 acceptance remain open.
