# Official Claude 2.1.339 qualification

References #1102. The exact official Linux executable has SHA256
`d75a18d2410ad9e4975803acf90135def745fa25a676baf84387265e82254bfe`. The existing worker was kept running;
qualification used disposable HOME/config/workspace/PTY/socket namespaces, a
synthetic loopback provider, a dummy key, no tools and no inherited credentials.
No coding CLI fork or native permission bypass was used.

- Print-mode accept/hold/refuse pass. Acceptance reaches the provider and native
  journal; hold/refuse do neither and return native policy status.
- The actual Go sender independently confirms the authenticated native receipt
  and reads it again without resending, in both print and interactive mode.
- The interactive CLI identifies itself as `kind=interactive`, `entrypoint=cli`,
  protocol 1. Its accept/hold/refuse checks pass. In this version the interactive
  fixture records consumed peer input as a native user record, already covered
  by the strict matcher. The 2.1.337 attachment matcher is unchanged.
- The actual server controller makes one synthetic reviewer decision, persists
  conversation advice, restores server state, reconciles the exact native
  receipt and exposes its audit. Original custody, owner/log isolation and
  Terminal-mode refusal pass. Restoration recreates the service in the fixture;
  it is not a claim of production OS reboot acceptance.
- The complete Linux `clauderuntime` suite passes. All three exact versions run
  its send/receipt/refusal cases; idle and shell states refuse before any native
  frame. Neighboring versions and prerelease suffixes remain refused. Go vet
  passes for `clauderuntime` and `httpapi`.

The [sanitized receipt](receipt.json) records results and private artifact
hashes. Native credentials, production paths and session content are omitted.
These results permit adding only 2.1.339 to the existing exact-version allowlist;
they do not establish a task's completion or authorize sending to idle workers.
