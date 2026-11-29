# Legacy tmux viewer restore: 2026-11-29

Issue #821 was found while executing #816 after the external coordinator removal.
The old predicate accepted any argv containing an attach token unless a second
token matched a short blacklist. An overlay of that original predicate fails
`TestExternalTmuxAttachRefusesCommandLists`: a compound attach/run-shell command
is accepted. This control changes the preflight only; it is not a claim that
all of the old source was exercised with the new launch guard.

The new parser admits one supported attach command with an explicit target.
The launch copy adds `-N` and exact-name selection while preserving the stored
argv, server socket/name and recovery history. Compound commands, configuration
execution, format expansion, implicit destinations and detach/HUP options are
refused. Validation precedes stopping an existing viewer.

On Linux AMD64 with tmux 3.6, all four targeted Go race controls pass without
skips. The native control creates two private tmux servers with identically named
sessions and real terminal providers. Input before and after broker reconnect
reaches only the selected server. Closing the WebMux viewer retains both original
provider PIDs. A missing exact name is refused before terminal attachment; a
missing server leaves no socket. Only these owned fixture servers are stopped.
No operator terminal, service, profile or coding conversation is changed.

The complete server-module `go test -race ./...` and `go vet ./...` pass. The
Windows AMD64 and Darwin ARM64 session tests compile; compilation is not native
execution. Source file hashes and the qualification boundaries are in
[receipt.json](receipt.json). Private command output and the failing preflight
control remain under `.build/816-execution/` in the release worktree.

This qualifies the recorded local Unix reattachment boundary. It does not
complete installed-service/reboot, authenticated coding, macOS runtime or full
release acceptance. Closed Rig-specific work must retain any independent native
WebMux recovery requirements under their active trackers.


## Early input after reconnect (#826)

Ubuntu CI exposed a separate input-loss race after the initial reattach guard.
Failure diagnostics show the immediate after-reconnect marker echoed by the new
outer PTY before tmux initialization, absent from the provider pane. The same
original test/deadline fails with a privately extracted Ubuntu Jammy tmux3.2a
package verified through signed Ubuntu indices and package hashes. It passes
with the input-readiness repair; the host tmux3.6 controls also pass.

Only a validated legacy tmux attachment queues input until that run's first
native output. This prevents early user keystrokes from being discarded while
tmux sets up its PTY. Queues retain existing size limits and are cancelled on
viewer stop/replacement; keystrokes are not replayed into another viewer.
Ordinary terminals can receive input before producing output. No sleep, retry,
longer deadline or weaker reply assertion is used. Six targeted race controls,
full server-module race tests and vet pass; Windows AMD64 and Darwin ARM64 session
tests compile. The same hashed source also passes all six controls without
skips on native macOS ARM64 with tmux3.8, using the verified cross-compiled
test executable; strict native signature verification passes. This is targeted
runtime evidence, not a full macOS application suite. Current-head hosted
qualification remains separate. See
[input-readiness.json](input-readiness.json).

The original-provider incarnation gap remains open in #464 and its
[negative control](../legacy-tmux-incarnation-2026-11-29/README.md). This input
repair does not turn an unverified saved socket/name into original identity.
