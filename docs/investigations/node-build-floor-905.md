# Node24 source-build compatibility (#905)

The jsdom31 update in #894 declares Node `^22.22.2 || ^24.15.0 || >=26.0.0`.
WebMux already qualifies only the Node24 major for source/native helpers, but
its bootstrap admitted24.0.0 and package metadata admitted additional majors.
The new source UI/tooling contract is Node24.x >=24.15.0. The checksum-pinned
private bootstrap remains24.22.3. This changes the source-build minimum; no
Node dependency is added to installed Go-only clients or servers.

The original bootstrap admits simulated explicit24.0.0 and24.14.99 overrides;
the new below-floor negative controls fail against that original predicate.
The repaired bootstrap selects its pinned private toolchain for an older default
Node and refuses an explicit incompatible override without substitution.
Original atomic acquisition, checksum, lock, override and Go-floor tests remain.

Direct npm installs run the same major/minor policy through a source-only
preinstall check. Package engine/lock metadata agree. Windows packaging reads
the shared policy result before WiX/build allocation. Other packaging metadata
fields and qualified architecture checks remain. CI already selects Node24 or
24.22.2, and Homebrew's existing Node24 build dependency reaches the npm guard.
Existing Go-only executable runtime and provider identity policies are unchanged.

Version-admission tests simulate24.0/24.14 refusals,24.15/pinned24.22 acceptance,
newer-major refusal, explicit overrides and the install CLI. These exercise the
guards, not application execution on those simulated versions. Actual runtime,
source and platform validation must be identified separately in PR receipts.
The retained #91/#816 native, workflow and release acceptance remains required.
