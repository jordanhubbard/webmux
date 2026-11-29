# Agent Deck and OpenRig

WebMux no longer launches Agent Deck or OpenRig. Coordination starts with
built-in WebMux terminals only (`coordination.enabled_providers: []`,
`default_launch_provider: webmux`). Saved configuration that still names
`agent-deck` or `rig` is loaded and those providers are ignored.

Existing tmux sessions were left running. WebMux does not start or stop the
`agent-deck` or `rig` programs. A saved local native `tmux attach-session` viewer
can reconnect after the owner reviews its current destination. Older records
have no verified binding: click Reconnect, review the server socket and session,
and choose **Attach reviewed session**. Cancel leaves existing work alone.
WebMux cannot establish that an unverified destination contains the original work.

After approval, reconnect and controller restore require the same local account,
controller host/boot scope, saved route, resolved native executable and tmux
server/session incarnation. A changed destination returns to review. The native
server checks its identity before attaching; WebMux also observes the new client's
PID before replacing the old viewer. Failed candidates leave the old viewer and
history available. Changes to inherited `TMUX` or PATH cannot redirect an approved
viewer to a sibling server.

This accepts one bounded local attach command and an exact session target. It
never starts a missing server or falls back to another session. Command lists,
configuration files, format expansion, script shims and options that detach or
signal clients require manual attachment. Saved SSH Rig wrappers and Agent Deck
launchers stay disconnected; attach their work manually from a WebMux terminal.
These checks identify the selected local tmux destination, not a pane's remote
execution host, provider lifecycle owner, coding conversation, worktree or policy.
See the [native binding qualification](validation/legacy-tmux-binding-2026-11-29/README.md).

`make install-agent-deck` and `INSTALL_AGENT_DECK` are gone. CI no longer
installs `@openrig/cli` or compiles tmux 3.4 for Rig.

Historical qualification receipts under `docs/validation/` keep their original
scope. They describe integrations that this release removed.


The [earlier reused-socket failure](validation/legacy-tmux-incarnation-2026-11-29/README.md)
is retained as the pre-repair control. The new binding checks repair that local
attachment gap; #464 and #816 retain separate integration and broader acceptance.
