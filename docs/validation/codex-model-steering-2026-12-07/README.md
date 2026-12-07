# Codex model selection and managed steering

Issue #1083. Actual native Codex 0.174.0 TUI and daemon on macOS ARM64 and Linux ARM64, using private homes with a synthetic loopback provider and no model turns. The production launch preparer starts only the fixture daemon; cleanup stops that daemon and each owned TUI. Existing services and conversations are untouched.

The fixture default is `gpt-6.2-sol`. Actual TUI requests and daemon responses agree on the explicit `gpt-6.1-sol` selection for short `-m`, long `--model=` and long `--model` with an explicit saved-chat resume. Every conversation also produces a verified signature through its own injected MCP binding. An ungranted conversation cannot use that registration, and a native execution child has no ambient pane grants. A synthetic saved rollout supplies resume history; no real user history or credentials are copied.

Package race checks, vet and the macOS server build passed. These results do not qualify other explicit CLI flags, refresh already-loaded tools, migrate work, or measure coding throughput. The first Linux fixture location was rejected because an ancestor was group writable; the passing run uses a private trusted helper path without changing production permissions.

See `receipt.json` for source and executable hashes and the accompanying native logs for results. Run the opt-in test `TestNativeSharedCodexFirstStartKeepsBootstrapConversationScoped` with `WEBMUX_QUALIFY_NATIVE_MCP=owner-fixture`, `WEBMUX_CODEX_BINARY` and `WEBMUX_MCP_HELPER` pinned to absolute trusted executables.
