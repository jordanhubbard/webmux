# Native Homebrew HEAD frontend failure (#957)

[Original failed job](https://github.com/jordanhubbard/webmux/actions/runs/47423208931/job/145356869902)
ran candidate `d04485fadf83e73eb868aeb616401bf639387fda` through GitHub's
merge preview `d2a2652de05e819d51fadf33a907379382eb99ab`. Both have tree
`1f544b20d11f735f9fad660b95e70bafafe7b6d6`; this was checked against GitHub's
commit API and the checkout transcript.

Native archive, source Make/manual controls and native service checks passed.
The subsequent Homebrew HEAD install failed in `npm run build --workspace=frontend`,
whose command is `node ../scripts/run-typescript.mts && vite build`. Homebrew
installed Go1.27.4 and Node24.23.0; npm's final output identifies Node24.23.0.
The actual compiler error is absent from the last15 printed build-log lines.
The complete retained job transcript is70,015bytes; it is not a complete formula
build log. No cause is attributed to the toolchains, compiler, transport,
sandbox or manual lifecycle change.

The diagnostic change sends this step's logs to its job-owned temporary directory,
prints up to1000 failure-log lines, and retains complete files as an artifact on
success or failure. Attempt-specific artifact names preserve earlier attempts.
These are Homebrew's documented [`HOMEBREW_LOGS` and `HOMEBREW_FAIL_LOG_LINES`
settings](https://docs.brew.sh/Manpage#environment). Existing install/test/smoke/
service commands, platforms, assertions, retry policy and deadlines are unchanged.
An absent artifact warns explicitly and supplies no evidence.

Source133 retains the complete original issue alongside all132 earlier source
objects and unchanged inventory metadata. The original failure and receipts stay
retained. Capturing diagnostics is not a repair: reproduce the complete original
procedure, identify the actual cause, retain exact-source negative/positive
controls, and qualify the full final native workflow. A later passing cohort
alone does not identify this original failure. Issues264/948/91/816 and the
original release requirements remain open.
