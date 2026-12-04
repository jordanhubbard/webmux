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

## Additional native compiler acquisition failure

The first diagnostic [macOS job](https://github.com/jordanhubbard/webmux/actions/runs/47426755244/job/145369165427)
failed earlier, during combined native packaging, before reaching Homebrew.
The source-built compiler's Go build downloaded `golang.org/x/text@v0.41.0`
and received `stream error: stream ID17; INTERNAL_ERROR; received from peer`
from the HTTPS module proxy. The builder used its caller's default transport,
while the existing acquisition helper selected HTTP/1.1 for its own children.
This new failure is observed directly; it does not recover or attribute the
missing error from the original Homebrew log.

The compiler's Go build and module-metadata children now share that existing
acquisition environment. They may acquire lazy transitive modules themselves.
Only those Go children get the HTTP/1.1 selection; the caller and later compiler,
product and test processes retain their own environment. All original flags,
Go/module/compiler versions, TLS/SumDB/checksum/proxy behavior, immutable bundle
checks, retry policy and deadlines remain required and unchanged.

A private cold-cache Linux build with an audited Go launcher verifies the build
and metadata children receive `http2client=0`, while the caller and initial
Go-version query retain the original explicit HTTP/2 settings. Locked manifests
are unchanged. The complete compiler bundle retains content hash
`18157220e6dca1b57f4a62a8e645b8a7fe9664157d02d3129ff857b94687e9eb` and
binary SHA256 `b230bcd056ed4c8e284313d5efa6b9b5e368a39f8be934fda1c38f542949157b`,
identical to the previously audited compiler. The original unmodified cold Linux
build also passed; this is not a universal failure reproduction.

All7 original prefetch tests pass. Independent real-Go TLS module controls still
reproduce an owned HTTP/2 reset, accept the valid HTTP/1.1 archive, reject a
changed archive through Go checksum verification, reject an untrusted certificate
and preserve a permanent401 refusal. Original pins and global Go configuration
are unchanged. Those protocol controls do not identify the external proxy's
underlying cause. Full corrected native packaging and the original Homebrew
procedure, with retained logs, remain required before acceptance.
