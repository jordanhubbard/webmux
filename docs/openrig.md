# Agent Deck and OpenRig

WebMux no longer launches Agent Deck or OpenRig. Coordination starts with
built-in WebMux terminals only (`coordination.enabled_providers: []`,
`default_launch_provider: webmux`). Saved configuration that still names
`agent-deck` or `rig` is loaded and those providers are ignored.

Existing tmux sessions were left running. Attach one from a WebMux terminal
with `tmux attach`. WebMux does not stop them, and it does not start or stop
the `agent-deck` or `rig` programs. A saved viewer whose command is a local
`tmux attach-session` is reattached. Viewers that launched through Agent Deck
or an SSH Rig wrapper stay disconnected; the tmux process is left untouched.

Automatic reattachment accepts one local tmux attach command with an explicit
session target and, when recorded, its explicit server socket or name. It never
starts a missing tmux server or falls back to a similarly named session. Command
lists, configuration files, format expansion and options that detach or signal
other clients require manual attachment. A refused reconnect preserves the
existing viewer and provider. See the [native restore checks](validation/legacy-tmux-restore-2026-11-29/README.md).

`make install-agent-deck` and `INSTALL_AGENT_DECK` are gone. CI no longer
installs `@openrig/cli` or compiles tmux 3.4 for Rig.

Historical qualification receipts under `docs/validation/` keep their original
scope. They describe integrations that this release removed.


Known identity gap: an exact socket/session name can be reused by a different
tmux server. Current automatic legacy restore does not verify that incarnation;
a [native refusal control](validation/legacy-tmux-incarnation-2026-11-29/README.md)
reproduces attachment to the replacement. #464 retains the required repair and
reviewed-rebind behavior. The syntax/reattach checks above do not close that gate.
