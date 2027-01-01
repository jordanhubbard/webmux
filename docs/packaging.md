# Installing WebMux with Homebrew

The same formula supports macOS and Linux. Install [Homebrew](https://brew.sh/), then:

```bash
brew trust --formula jordanhubbard/webmux/webmux
brew tap jordanhubbard/webmux https://github.com/jordanhubbard/webmux
brew install jordanhubbard/webmux/webmux
brew services start jordanhubbard/webmux/webmux
```

The stable formula builds the [published release selected in the formula](../Formula/webmux.rb)
with built-in WebMux coordination. See [session coordination](session-coordination.md).

Open http://localhost:8080 and create the first administrator account. To run in the
foreground instead, use `webmux`. Linux background services require systemd and an
available user service manager; foreground operation does not.

The stable formula builds the released native Go server and browser UI from the
tagged source using the npm lockfile. Go and Node.js 24.x (>= 24.15.0) are build dependencies;
the installed runtime requires OpenSSH and tmux for built-in local terminals,
but does not require Node.js or Python. Homebrew installs these runtime tools
directly, independently of the optional coordinators.
The first installation requires build tools (Xcode Command Line Tools on macOS,
or a C/C++ toolchain on Linux). There are no prebuilt Homebrew bottles yet.

`brew install --HEAD jordanhubbard/webmux/webmux` builds the native server from
`main` instead of the stable tag.

The repository itself is the tap; no separate `homebrew-webmux` repository is
required. The explicit URL in the WebMux `brew tap` is necessary. Homebrew
6 validates tap contents immediately after cloning, so record formula-specific
trust before the tap command. Trusting only `jordanhubbard/webmux/webmux`
is narrower than trusting every current and future formula in the tap.

## Services, configuration, and upgrades

Run `brew services` as your normal user. It uses launchd on macOS and a systemd
user service on Linux, preserving access to that user's SSH keys and known hosts.
On Linux, `sudo loginctl enable-linger "$USER"` enables boot startup and keeps the
user service running after logout. This requires administrator authorization;
unprivileged `loginctl` depends on polkit policy and may report `Authorization
not available`. Verify with `loginctl show-user "$USER" -p Linger` (`Linger=yes`).

Built-in tmux terminals use independent scopes under that same systemd user
manager when available, so running work can survive WebMux service restarts.
WebMux's own PTYs still close and its transcripts drain normally. If a host
cannot provide that separation, Recover work reports the limitation and retains
available evidence for explicit continuation; see [interrupted-work recovery](session-recovery.md).

The package lives in Homebrew's Cellar. Runtime files stay under
`~/.config/webmux/`: settings in `config/`, persistent state in `data/`, and
application logs in `logs/`. Service stdout/stderr go to
`$(brew --prefix)/var/log/webmux.log`.

```bash
brew services info jordanhubbard/webmux/webmux
brew services stop jordanhubbard/webmux/webmux
brew update
brew upgrade jordanhubbard/webmux/webmux
brew services start jordanhubbard/webmux/webmux
```

Stop the service before upgrading to avoid changing its files while it runs.
Upgrades and `brew uninstall webmux` preserve runtime files. To remove the package:

```bash
brew services stop jordanhubbard/webmux/webmux
brew uninstall jordanhubbard/webmux/webmux
```

For foreground use with a different state directory:

```bash
WEBMUX_HOME="$HOME/my-webmux" webmux
```

A service does not inherit environment variables exported in your interactive
shell. For a custom service environment, use Homebrew's supported service
configuration or maintain a custom launchd/systemd unit. On macOS point that
unit at `$(brew --prefix)/opt/webmux/libexec/WebMux.app/Contents/MacOS/webmux`
and set `WEBMUX_ROOT` to the libexec directory. On Linux, point it at
`$(brew --prefix)/opt/webmux/bin/webmux`. Preserve any existing `WEBMUX_HOME`
override when migrating.

## Installing directly from source

`make install-all` builds and installs both executables. `make install-server`
installs only the server service; `make install` installs only the client.
On Linux the server is copied into
`~/.local/lib/webmux/releases/source-<sha256>/bin/webmux` before systemd is
changed. Override `SERVER_INSTALL_ROOT` to select another absolute installation
root. The executable embeds the UI and defaults, so the build checkout can be
removed after installation. The installed service does not require Node.js.

The installer writes `~webmux-install.conf` under the service's drop-in directory
to select the installed executable, runtime root and working directory after
historical release overrides. The launch command sets `WEBMUX_ROOT` for the
server even if a legacy `EnvironmentFile` supplies a different value. Existing
drop-ins, environment files, and unrelated settings are preserved. The installer
checks the launch command before stopping the service and verifies the actual
executable, working directory, and runtime root after startup.
`WEBMUX_SERVICE_PATH` optionally supplies the installed service's PATH.
Uninstall removes the unit and this managed drop-in, preserving application
state, historical overrides and versioned executables for recovery.
On macOS the existing signed `~/Applications/WebMux.app` installation is used.

## Migrating from a source checkout

From a current source checkout, run `make uninstall-server` if you installed its
service (`make uninstall` on older source versions), or `make stop` if you
started it manually. Then install and start the Homebrew package.
The default state directory is shared, so existing users, hosts, keys, and layouts
remain available. Do not run both installations against the same state directory.
Use `brew services` to control the packaged installation.

## Optional features

```bash
brew install mosh
```

Mosh enables its terminal transport. RDP connects to a separately configured
[guacd 1.6.0 or newer proxy](rdp-proxy.md). Older distro packages may lose the
initial desktop size on reconnect. For password-based SSH, see the platform
guide for `sshpass` installation. The WebMux launcher includes Homebrew's bin
and sbin directories in PATH so service-launched sessions can find these tools.

## Runtime release bundles and Windows installer

Current source builds produce a standalone Go server executable containing the
browser UI and configuration defaults. Combined and server-only archives include
that executable, license, build metadata and, on Windows, optional service
installation scripts. Client-only archives contain `webmux-client` without the
server or browser assets. The server executable needs no adjacent `web/` or
`config.defaults/` directory, and neither executable requires a Node.js
runtime. OpenSSH, tmux for local terminals, and optional mosh/guacd tools remain
external dependencies for their respective features.

Native archives use built-in WebMux coordination. Existing external tmux sessions
stay running; attach one manually from a WebMux terminal with `tmux attach`.

Native filenames end in `-native.tar.gz`, `-native.zip` or `-native.msi`, with a
`.sha256` file for each artifact. `bundle.json` records the build platform and
CPU. Verify the checksum with `shasum -a 256 -c <archive>.sha256` on macOS or
`sha256sum -c <archive>.sha256` on Linux, extract the archive, and run
`bin/webmux` from a combined or server archive. For a client-only archive,
copy `bin/webmux-client` to a directory on PATH and start it explicitly with
`--server`; installation does not start or enroll it. The executables can also
be copied to another directory by themselves.
Keep the Windows service scripts if using `webmux-service`.

Stop the previous instance before upgrading. Start the replacement with the
same `WEBMUX_HOME` to retain accounts, configuration and sessions. Missing
configuration files are initialized from embedded defaults; existing files are
never overwritten. `--root`/`WEBMUX_ROOT` provides an optional external asset
and defaults override for custom installations and source development.

Already-published v1.3.12 bundles predate asset embedding and still require their
adjacent UI and defaults directories. Earlier Node bundles additionally require
Node.js 24.x (>= 24.15.0). Current stable Homebrew and HEAD builds both use the standalone
executable.

On Windows, verify a checksum with `Get-FileHash`, then install the MSI by
double-clicking it or running `msiexec.exe /i <installer>.msi`. It installs under
`%LOCALAPPDATA%\Programs\WebMux` and adds `webmux` and `webmux-service` to the
user `PATH`. The MSI is currently unsigned, so verify its checksum before
accepting the unknown-publisher warning.

To build the native bundle locally using Go and Node.js 24.x (>= 24.15.0):

```bash
make package
make package-server  # server-only archive
make package-client  # client-only archive; no frontend build or npm install
```

Output goes to `dist/`. The build uses `npm ci` for frontend/tooling dependencies;
the Go build command embeds those browser assets and configuration templates
into the server executable. The release workflow publishes combined,
server-only, and client-only archives for each native platform. The split
archives are independent outputs; installing a client archive never starts or
enrolls the client.
To test an extracted bundle:

```bash
node scripts/smoke-native-package.mts /absolute/path/to/extracted/webmux-version-platform-arch-native
```

On Windows, first build the disposable smoke-test process owner from the source
checkout and set its path (Packaging does this automatically):

```powershell
Push-Location webmux/server
go build -o "$env:TEMP/webmux-qualification-owner.exe" ./cmd/qualification-owner
Pop-Location
$env:WEBMUX_QUALIFICATION_OWNER = "$env:TEMP/webmux-qualification-owner.exe"
```

The owner assigns the suspended test server to a non-breakaway Job Object
before it runs. Explicit shutdown must produce a versioned receipt with zero
active processes. Control-pipe loss or owner exit also closes the job, but is
not admitted as a successful smoke test. Native controls cover immediate child
creation, normal stop, lost control and owner crash, including actual root and
child handle waits. The owner is qualification tooling and is not shipped.

On Windows, install Go 1.27.5 or newer, Node.js 24.x (>= 24.15.0) and WiX 5, then build the
native Go ZIP and MSI from PowerShell:

```powershell
dotnet tool install --global wix --version 5.0.2
.\scripts\package-windows.ps1
```

The command produces combined, server-only, and client-only `-native.zip`
archives plus a combined `-native.msi` installer
with SHA-256 checksums in `dist/`. Node.js is a build dependency; the installed
native server does not require it. Legacy bundle generation has been removed.
Windows CI downloads the published v1.3.11 MSI solely as an upgrade fixture,
verifies its checksum, and checks migration of its saved state to Go.

## Maintaining releases

Use the Make targets from a clean, up-to-date `main` checkout with authenticated
GitHub CLI access. They select the qualified Node 24 toolchain:

```bash
BATCH=yes make release        # patch version and a release PR
BATCH=yes make release-minor  # minor version and a release PR
BATCH=yes make release-major  # major version and a release PR
```

Preparation commits version and changelog metadata on its release branch,
pushes it, and opens the release PR. CI validates that candidate. If preparation
fails, inspect the retained branch and any edits, then finish the normal branch,
test, commit, push and PR workflow. Preserve useful work before retrying
preparation from a clean, synchronized `main`.

After the release PR is reviewed and merged, `BATCH=yes make release-publish`
requires successful completion of the latest exact-main runs of **CI**,
**Packaging**, and **Windows ARM64 native qualification**. Missing, pending,
failed, cancelled, timed-out, skipped, foreign-revision or malformed observations
refuse before a tag is created or pushed. An earlier successful run cannot hide
a newer cancelled or failed run. These checks only read existing run state; they
do not start hosted qualification or bypass the owner's worker policy.

The helper rechecks the clean/up-to-date main revision after validation and
confirmation, and pins its annotated tag to the revision that was checked.
Use the [release gate inventory](release-gates.md) for current admission and
release review. Verify published assets and their checksums after artifact
promotion. Workflow success does not establish acceptance of unqualified
roadmap features.

The packaging workflow tests macOS, Linux, and Windows on pull requests. It
builds and tests extracted runtime bundles, installs and tests the Homebrew
formula against the PR revision, and installs, tests, and removes the Windows
MSI. The release upload job promotes native artifacts from the admitted
Packaging run for the exact release revision. It verifies all five platform
directories (macOS ARM64, Linux x64/ARM64, and Windows x64/ARM64), exact filenames,
nonempty regular files and SHA-256 checksums before uploading.
Linux ARM64 jobs admit the actual kernel, Node runtime and Go host/target
architectures before building. They run the existing native server and package
controls on a hosted ARM64 runner; cross-compilation alone is not native
qualification. A missing Linux ARM64 combined, server or client archive refuses
publication alongside missing or corrupt artifacts from any other target. Before
upload and again after download and before publication,
`python3 scripts/verify_linux_arm64_archives.py <artifact-directory>` independently
checks all three ARM64 archives' checksums, target/version/component manifests and
64-bit little-endian AArch64 ELF executables without extracting or executing them.
A wrong-architecture binary with a valid checksum is refused.
The platform mapping follows the [GitHub-hosted runner architectures](https://docs.github.com/en/actions/reference/runners/github-hosted-runners).
Native runtime bundles are published starting with v1.3.12. Release publication
must trigger GitHub Actions (a release
created using another workflow's default `GITHUB_TOKEN` does not trigger new
workflows).

After publishing a reviewed release, update the formula on a branch:

```bash
node scripts/update-homebrew.mts vX.Y.Z
```

This downloads the tagged source archive and updates its URL and SHA-256. Commit
the formula update through a pull request; after merging, users receive it through
`brew update` and `brew upgrade`. Do not point the stable formula at an unpublished
tag. Runtime bundles are published starting with v1.3.9; the Windows MSI starts
with v1.3.10.

## Start WebMux before macOS login

On a Mac dedicated to serving WebMux terminals, run `make install-server` to
install the signed app, then run `make install-server-at-boot` as its service
account. Run the migration from a local administrator terminal or SSH session.
The installer uses sudo for the system launchd definition. WebMux itself runs
as the original account and uses the same configuration, session inventory,
checkpoints, and signed app. The first startup can recover eligible checkpoints
after macOS unlocks the boot volume, before GUI login.

The installer saves the original LaunchAgent definition and unloads its job
before starting the LaunchDaemon. If the new service fails to start, the
installer restores the login service. Use `make install-server-at-login` to
switch back and run local GUI integration in the owner's login session.
The usual Make service commands manage the installed mode. FileVault and
macOS privacy permissions continue to apply.

## macOS protected-folder access

After starting the service, open **More → Mac permissions** in the browser. Local
tmux terminals and SSH use separate macOS privacy grants. The wizard provides
the installed app path, local System Settings actions, bounded service-context
checks, and restart/retest guidance. See [macOS setup and signing](../README-macOS.md#mac-permissions-setup).

macOS server and combined archives include `WebMux.app`. Homebrew's launchd job runs that app's
executable directly. The `webmux` command on `PATH` remains a foreground
wrapper; starting it from Terminal or SSH does not give the session WebMux's
TCC grants. Development builds use ad-hoc signing unless
`WEBMUX_MACOS_SIGN_IDENTITY` is set to a Developer ID Application certificate.
`make check-macos-signature` verifies the installed Developer ID app without
modifying it. CI does not have the Developer ID
private key (team `ULQA4V44V5`) or the `webmux` notarytool profile. Store the
app at a stable location and verify permissions after a signature change.
A service starting successfully does not prove access to protected folders.

Setting `WEBMUX_MACOS_REQUIRE_STABLE_SIGN=1` selects distribution signature
checks during assembly. Setting `WEBMUX_MACOS_NOTARY_PROFILE` applies the same
checks before submission. The app and the standalone server and client binaries
must have Apple Developer ID Application signatures, hardened runtime, and secure
timestamps. The standalone binaries use their own stable signing identifiers. On macOS,
`make install-client` signs the staged source build when
`WEBMUX_MACOS_SIGN_IDENTITY` is set and verifies compatibility with an installed
certificate-backed client before replacing it.

Enable `requireNotarization` in `packaging/macos/release-policy.json` once the
owner's release runner has signing and notarization access. Set the repository
variables `WEBMUX_MACOS_RUNNER` to that runner's label, `WEBMUX_MACOS_SIGN_IDENTITY`
to the installed Developer ID identity, and `WEBMUX_MACOS_NOTARY_PROFILE` to the
runner's keychain profile name. These variables name credentials already on the
runner. Keep the signing key and notary credentials in its keychain.

With the policy enabled, main's macOS Packaging job submits the signed contents
of each combined, server and client archive to Apple. It checks the extracted
app signature, stapled ticket and Gatekeeper assessment, and verifies the online
notarization ticket for each standalone executable. The release check also
requires every executable and app bundle to carry the release team's Developer
ID so official updates preserve the signing identity. Apple supports stapling the
app bundle. Standalone executables use the online ticket. Release admission
requires that verification from the exact Packaging run it selects. Promotion
matches all three archive hashes against the proof from that run. Pull request
and ordinary development builds retain their existing signing path.

### Windows MSI smoke deadlines and diagnostics

The native Windows packaging jobs retain the real clean-install, Node-to-native
upgrade, service/account, transcript-shutdown and uninstall assertions.
`qualification-process.ps1` bounds each MSI transaction and fixture download to
120 seconds, state seed/verification to 60 seconds, and the installed runtime
check to 120 seconds. The clean and upgrade smoke processes each have a
300-second deadline inside a six-minute workflow step. The native bundle job
has a 30-minute limit. These deadlines apply to package qualification.

A timeout fails the check and terminates only the owned process tree. An MSI
timeout retains the installation rather than starting another transaction;
Windows Installer's service may still be finishing the first operation. The
isolated runner must be discarded after a failed smoke. Deadline tests run an
actual stalled parent/child fixture and verify termination, nonzero exit
propagation, argument fidelity and progress records without argument contents.

The workflow uploads attempt-scoped `msi-progress-<platform>-attempt-<n>-*`
checkpoints after fixture verification and after clean qualification. Each
upload is best effort and has a one-minute step deadline. The failure/cancellation
upload `msi-diagnostics-<platform>` can retain timestamped phases, PIDs, exit
codes, verbose MSI logs, service status and capped fixture service logs.
Progress is appended before each subprocess. Service logs are copied before
cleanup, and an independent snapshot can collect them after an interrupted
fixture or smoke step. The upload excludes XML, credentials, configuration,
upgrade state and session transcripts. Hard runner loss or forced cancellation
can prevent the snapshot, upload and job log from reaching GitHub.

#### Diagnosing a stalled Windows packaging job

From another machine with Bash, authenticated GitHub CLI (tested with 2.46.0),
`jq` and `curl`, save a UTC-stamped API snapshot when progress stops, again
before canceling, and after the job completes. Set `run`, `attempt`, `job` and
`platform` for the stalled job. The attempt jobs endpoint
(`repos/$repo/actions/runs/$run/attempts/$attempt/jobs`) identifies the distinct
job ID for each retry. Use the Windows matrix label from the job name, such as
`windows-2022` or `windows-11-arm`, as `platform`.

```bash
repo=jordanhubbard/webmux
run=50531234320
attempt=1
job=155917981233
platform=windows-2022
capture=$(mktemp -d "packaging-$run-$attempt-$job.XXXXXX")
date -u +%Y-%m-%dT%H:%M:%SZ > "$capture/observed-at.txt"
gh api "repos/$repo/actions/runs/$run/attempts/$attempt" > "$capture/attempt.json" 2> "$capture/attempt-error.txt"
gh api "repos/$repo/actions/jobs/$job" > "$capture/job.json" 2> "$capture/job-error.txt"
set -o pipefail
gh api --paginate "repos/$repo/check-runs/$job/annotations" 2> "$capture/annotations-error.txt" |
  jq -s 'add // []' > "$capture/annotations.json"
gh api --paginate "repos/$repo/actions/runs/$run/artifacts" 2> "$capture/artifacts-error.txt" |
  jq -s 'map(.artifacts) | add // []' > "$capture/artifacts.json"
```

Record the UTC time and method of any operator cancellation separately. After
completion, retrieve the raw job log and the attempt log archive. The log API
redirects to temporary download URLs. A `404` for the job log can coexist with
an attempt archive containing only other jobs, so check both. Download both
artifact types before retrying. The failure bundle name is shared across
attempts, so compare its creation time in `artifacts.json` with the job's
execution window before attributing it to that job. If an artifact is missing
or expired, retain the listing and download error.

```bash
download_log() {
  gh auth token --hostname github.com |
    sed 's/^/Authorization: Bearer /' |
    curl --silent --show-error --fail --location --header @- \
      --output "$2" "https://api.github.com/repos/$repo/$1"
}
download_log "actions/jobs/$job/logs" "$capture/job.log" 2> "$capture/job-log-error.txt"
download_log "actions/runs/$run/attempts/$attempt/logs" "$capture/attempt-logs.zip" 2> "$capture/attempt-log-error.txt"
gh run download "$run" -R "$repo" -p "msi-progress-$platform-attempt-$attempt-*" \
  -D "$capture/checkpoints" 2> "$capture/checkpoint-download-error.txt"
gh run download "$run" -R "$repo" -n "msi-diagnostics-$platform" \
  -D "$capture/msi-diagnostics" 2> "$capture/msi-diagnostics-download-error.txt"
```

Compare the sources before attributing the stall.

- An MSI phase with a `timeout` record or nonzero `exited` result identifies a
  qualification failure. Use the last phase and any retained service snapshot
  to locate it. A `running` record with no terminal record only establishes
  that the subprocess was started.
- A stored checkpoint with an unfinished upload step establishes that GitHub's
  artifact service accepted the checkpoint. The job timeline alone cannot
  identify where the action or worker stopped. On a needed single-job retry,
  `gh run rerun "$run" -R "$repo" --job "$job" --debug` enables runner and step
  debug logs. Inspect the attempt archive for `runner-diagnostic-logs` and
  compare the worker's step completion, timeout or transport errors with the
  job API. If the runner cannot upload these logs, the exact cause may remain
  unknown.
- Check-run annotations distinguish an operator cancellation from a job-level
  deadline. The runner applies a step timeout by canceling the step locally
  and reports a timeout if the step unwinds with cancellation while the job
  itself is still active. A canceled job with a stale timeline cannot show
  whether that local timeout occurred. See the
  [runner step implementation](https://github.com/actions/runner/blob/v2.338.2/src/Runner.Worker/StepsRunner.cs#L310-L337).

#### v1.9.21 Windows AMD64 incident

[Issue #1609](https://github.com/jordanhubbard/webmux/issues/1609) tracks
three attempts of [Packaging run 50531234320](https://github.com/jordanhubbard/webmux/actions/runs/50531234320)
on `a46797d6106e9c62fa9d3f0def1c9bff100231d0` on 2026-12-19. Times below
are UTC from the job and artifact APIs.

| Job | Last reported step and terminal evidence | Retained qualification evidence |
| --- | --- | --- |
| [Attempt 1](https://github.com/jordanhubbard/webmux/actions/runs/50531234320/job/155917981233) | `Retain progress before upgrade` began at 20:05:42 and had no completion when the job was canceled at 20:33:41. The annotation reported the 30-minute job limit. | The [clean checkpoint](https://github.com/jordanhubbard/webmux/actions/runs/50531234320/artifacts/17328440482) was created at 20:05:42. `msi-smoke` recorded `passed` and its wrapper exited 0. No upgrade start was recorded. |
| [Attempt 2](https://github.com/jordanhubbard/webmux/actions/runs/50531234320/job/155934909741) | `Exercise clean installation and service` began at 20:41:48 with no completion. The API closed the job at 20:50:30 (8m42s after the step start) and the annotation recorded a forced operator cancellation. | The [fixture checkpoint](https://github.com/jordanhubbard/webmux/actions/runs/50531234320/artifacts/17329022866) ends at `verify-upgrade-fixture: passed`. Whether the clean smoke process started or reached its local deadline is unknown. |
| [Attempt 3](https://github.com/jordanhubbard/webmux/actions/runs/50531234320/job/155939693808) | Same-SHA retry succeeded. Clean qualification took 40 seconds, the checkpoint step one second and upgrade qualification 30 seconds. | Both smoke wrappers exited 0. The [qualified native preview](https://github.com/jordanhubbard/webmux/actions/runs/50531234320/artifacts/17330177940) is present. The job log identifies runner 2.338.2 and Windows image 20261213.394.1 for this attempt. |

Both canceled job log endpoints returned `404`. The first attempt archive
contained sibling job logs only and the second was empty. Neither run retained
an interrupted-service snapshot or a reported step timeout. The first stall
occurred at or after publication of the clean checkpoint. The second could
have interrupted MSI qualification or the worker's execution or reporting.
The API and checkpoints leave runner connectivity and action cancellation
unresolved. Release admission required the third attempt's successful
qualification on the same SHA. Exact-main Packaging passed before
[v1.9.21 was published](https://github.com/jordanhubbard/webmux/releases/tag/v1.9.21).

### Apache Guacamole browser provenance

The RDP browser uses Apache Guacamole 1.6.0 sources in a deterministic local npm
package, replacing the third-party 1.5.0 runtime wrapper. Apache's archive digest
and release signer are pinned; regeneration verifies both before combining the
unchanged JavaScript sources and adding an ESM export. Normal builds install the
checked-in package using the workspace lockfile's integrity digest.

Native server bundles include `licenses/guacamole-common-js/LICENSE` and `NOTICE`.
Their `components.json` records the upstream archive, signer, per-module hashes
and local package hash, which packaging verifies. See the
[reproduction instructions](../webmux/vendor/guacamole-common-js/README.md).
Development-only DefinitelyTyped declarations remain independently versioned.
The browser change passed a real Linux ARM64 guacd 1.6.0 screen-update, reload
and keyboard-input case and 352 frontend tests. Hosted/native-platform checks
remain separate. This does not inventory an operator's guacd plugins or native
libraries, and does not complete WiX migration review in #91.
