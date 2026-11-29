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
