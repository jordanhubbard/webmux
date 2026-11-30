# Native Make listener restart (#839)

On main `6d44f082`, a fresh private configuration selected HTTP port 44767.
Public configure, build, client install, start and status passed; an actual
health request returned 200. `make restart` then returned 0 but selected 44768.
The saved-port health assertion failed and the saved YAML still specified 44767.
The [original receipt](original-workflow.json) and compressed
[restart log](original-restart.log.gz) retain that failure.

A [native causal control](native-timewait-baseline.json) creates a closed TCP
connection with an independently observed kernel TIME_WAIT record. The original
Python helper reports that port busy, while the unchanged native Go WebMux
binary binds the same port and serves HTTP 200. The old Python helper deliberately
uses strict bind semantics, which do not match Go server restart semantics.

## Repair and ownership controls

Source `79e82c58` replaces only the Make availability probe with a small Go
command. It uses native Go listeners, checks local interface addresses and
wildcards independently, retains the20-port fallback range and bypasses the
probe for port zero. The standalone Python helper remains unchanged.

The initially proposed Python reuse flag repaired Linux but failed native macOS
live-owner controls. Adding listen() alone also failed: BSD allows overlapping
wildcard and specific-address listeners. Both rejected candidates remain
retained in the Darwin receipts and patch. They are not accepted qualifications.
The Go command checks the default dual-stack wildcard first, then family
wildcards, then specific addresses. Checking specific addresses first can
briefly intercept an existing wildcard owner's traffic on BSD. The synchronized
[native negative control](rejected-go-traffic-darwin.json) holds each successful
probe open while the original owner must serve a token, and rejects that order.
The [negative overlay](specific-first-negative.patch.gz) restores the failed order
with identical tests and deadlines. The corrected order passes those same
controls and preserves Windows' native socket ownership behavior.

The identical Go files pass the native controls on Linux x86_64 with the race
detector and macOS ARM64 with Go 1.27.4: active IPv4/IPv6 loopback and wildcard
listeners, Go's default dual-stack listeners, closed-port reuse, invalid inputs
and traffic preservation while probes are open. No native case was ignored.
The existing 16 Make controls pass without skips. Windows AMD64/ARM64 test
binaries compile; native Windows execution remains required. File hashes in the
Darwin receipt match both candidate Go files.

## Parallel Python proposal

Exact PR #840 source `4cc91018` was also checked natively on macOS. Its four
provided controls pass, but the [wildcard counterexample](pr840-darwin-counterexample.json)
fails both library and CLI ownership assertions. Those controls use the same
wildcard default as public Make; the proposal's own busy-port case passes an
explicit loopback host. The [archived control](wildcard-owner-control.py.txt)
records the missing case. Both source branches and original results are retained;
that proposal must be reconciled before merge, independently of its hosted checks.

## Public workflows at the repair source

The [manual workflow](manual-workflow.json) passes 14 actual public Make calls:
fresh configure, build, client install, start/status/restart/stop at the saved
port, explicit runtime override, live-conflict fallback, port zero and client
uninstall. Real health requests verify each listener. The conflicting listener
still accepts connections, and runtime overrides do not rewrite saved config.

The [systemd workflow](service-workflow.json) passes 11 public Make calls using
a unique native user unit and private runtime/client directory: install-all,
status, stop/start/restart, reinstall from the same source, configure/restart with port
zero, configure/restart with an explicit port, and uninstall-all. Native process
FDs attribute the health listeners to the fixture service. Auth config is
preserved; the fixture unit and client are removed afterward.

Both workflows retain the original operator WebMux and MAC PIDs and systemd
invocation identities. The operator unit file is unchanged. No original coding
session, personal browser profile, installed native fork or release was used.

These are fresh runtime/configuration homes with normal Make worktree caches.
The failed receipt's initial "fresh Go caches" wording is not evidence of empty
caches; initial cache absence was not measured. [Source/tool metadata](source.json)
records that correction explicitly. The [manifest](manifest.json) hashes every
retained receipt and compressed raw log.

Current-head hosted/native admission and merge remain required. Full final-source
Mac/Windows public Make workflows, authenticated provider/session continuity,
package-version upgrade, signing and distribution remain separate #816 gates.
