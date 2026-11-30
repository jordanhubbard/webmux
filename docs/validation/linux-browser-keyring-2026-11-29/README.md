# Native Linux browser fixture credential isolation (#828)

The unmodified public `make test` at source
`56821c5434f386fe53a3a33a435cd8bf7e7136fe` exits **0**: server race and unit
stages, five strict TypeScript projects, 408 frontend tests, 109 helper passes
with two existing macOS skips, and **1,416 E2E passes / zero failures / 13 existing
opt-in/platform skips**. Full `make lint` also exits 0. Both driver and companion
use installed Linux AMD64 Chrome 158.0.8127.36. There is no external keyring
wrapper, held Make prerequisite, assertion/deadline change or mutation retry.
These results precede #827 integration and do not qualify a final release SHA.

The [receipt](receipt.json) binds the source, counts and artifact hashes. Full
passing and original failing Make logs are retained as gzip files; decompress
before comparing their recorded raw hashes. Native controls cover the new
fixture's refusal/isolation/cleanup, unchanged browser first navigation,
saved-cookie restart and frame/action ownership. Two Windows-only NetLog
capture variants retain their existing Linux skips; frame/ownership and saved
cookies pass. The fixture creates a real Chrome key item in its separate
native encrypted Secret Service, without reading its secret value.

## Original failure and causal bounds

The original public Make run at #827 source86a6a8b2 exits 2 with 1,403 E2E
passes, 13 failures and 13 existing skips. A controlled main-equivalent
application build on #829 sourcef3e9ddf3 reproduces the same first `read_page`
refusal after about 25.5 seconds. Browser and E2E source trees are byte-identical
across those revisions and this candidate. Both original failures remain
failures in the retained logs.

Native first-navigation controls fail at the original 15-second deadline on
both direct CDP pipe and WebSocket paths and on the worker path, before any
fixture HTTP request arrives. A private anonymous trace shows navigation ACK
timeout near15 seconds and the first HTTP response near25 seconds, followed by
initial iframe changes during the read. The stale-document guard is correctly
observing an actual changing document. The rejected independent load-marker
experiment is retained as a patch; it also failed within its unchanged wait and
was reverted. It is not part of this repair.

A bounded anonymous NetLog projection shows cookie-key loading started without
completion. The desktop login collection is locked. A separate native D-Bus
session and real password-encrypted GNOME keyring, with the same browser,
allocator and controls, make first navigation and saved-cookie restart pass.
All14 cases in the eight affected browser files then pass, and the maintained
fixture passes the complete public Make workflow. This attributes the current
fixture dependency on desktop credential availability; it does not establish
that a single lock bit explains every historical #282 navigation failure.
Raw NetLog, personal profiles and keyring/vault files are not published here.

## Fixture boundary

Default Linux application E2E runs own one private bus and encrypted keyring per
file. They require `dbus-daemon`, `busctl` and `gnome-keyring-daemon`; missing tools
refuse before application launch. Inherited desktop bus routing is cleared.
XDG credential/config/runtime directories are private, while HOME and the
application's explicit configuration home remain unchanged. The fixture
verifies that the Secret Service belongs to its spawned daemon and that its
private collection is unlocked before the application runs.

The random fixture password is sent through the owned daemon's stdin. It is
never put in argv, environment, logs or a plaintext file. Owned daemon/bus
processes stop and the vault is removed on normal completion and controlled
application failure. Native controls exercise two concurrent distinct services
and cleanup after an intentional callback failure. Production browser flags,
sandbox, site isolation, safe browsing, normal key storage and document/action
guards are unchanged. There is no basic-store fallback or personal-keyring
unlock/copy.

From `webmux/`, qualify the Linux fixture with:

```sh
node --test scripts/private-browser-keyring.test.mts scripts/private-browser-keyring.native.test.mts
```

Then run the public `make test` and `make lint` from the root. Select an installed
sandbox-capable browser explicitly where the host refuses the managed image.
This receipt covers this native Linux AMD64 browser and anonymous fixtures.
Personal-profile authentication, real-provider/SSH sign-in, other native
platforms and strict Snap behavior, physical input, broader #110/#282 acceptance,
combined-main checks and release/distribution gates remain open under #816.
The operator WebMux and system MAC worker retained their original active PIDs.

## Hosted default-cache regression

The original head1b5d15b4 fails all20 native Mosh samples before driver launch:
Playwright looks for its installed headless shell under the disposable XDG
cache. The full local Make run above used an explicit browser-cache path, which
masked that fixture regression. Its passing result retains that narrower
configuration boundary; the hosted failures remain failures.

The correction freezes Playwright's original Linux registry location before
isolating XDG state. Explicit absolute/relative paths and hermetic `0` retain
their meaning. A real installed Playwright SDK control, with the registry
override removed, fails against the original helper and passes unchanged with
the correction. It compares fresh child-process SDK resolution outside/inside
the private encrypted fixture; it is not a browser-launch result. Five controls
now pass without skips, including native service isolation, callback cleanup,
missing-tools refusal and actual SDK cache resolution. Original assertions and
deadlines are unchanged. The original hosted Windows reservation-recovery
barrier failure is separately tracked by #834, with no Go source change or
cause inferred from this Linux cache correction.

The corrected-driver hosted Mosh run at e57d48fd then passes15 real cases, but
its original12-minute job limit interrupts completion of all20. Its server
startup takes about33seconds per file. Isolating XDG also moved Go's implicit
compiled-package cache into each disposable vault; a second unchanged real
SDK control fails against that helper and passes after preserving the original
Go cache. Explicit cache choices, including `off`, retain their meaning. No
job, step, case or SDK deadline is extended. Seven controls now pass without
skips; the full original20-case native run still requires completion on the
combined corrected candidate. The passing explicit-cache Make receipts above
retain their configuration/source boundaries.
