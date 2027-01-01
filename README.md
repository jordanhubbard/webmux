# WebMux

A browser-based remote workspace for persistent terminal and desktop sessions. WebMux started as tmux-on-a-jump-box: a shared, scrollable wall of SSH and mosh terminals. It now also brings VNC, RDP, and optional tmux-backed coding-agent sessions into the same web interface.

Connected WebMux servers can share authenticated terminal views and session-targeted agent messages. See [multi-server setup and behavior](docs/server-federation.md) and the [active roadmap](docs/roadmap.md).

## Features

- **2D tiled terminal workspace** — scrollable CSS Grid of fixed-size terminals; click "+" placeholders to add sessions to the right or below any existing tile
- **Configurable terminal size** — default 80×24; adjust columns, rows, and font size under **Display** (persisted to config)
- **Full terminal emulation** — xterm.js with 256-color, clickable links, 5000-line scrollback
- **SSH and mosh transports** — native PTYs, with keepalive and auto-reconnect
- **Persistent sessions** — sessions survive browser closes and server reboots; auto-reconnected on startup
- **Remote desktop workspace** — arrange VNC and RDP sessions in a second tiled workspace, with fullscreen viewing and reconnect controls
- **Saved hosts** — save connection profiles for one-click connect; stored with hostname, port, username, transport, and key
- **Multi-user accounts** — multiple users with separate session collections; Argon2id password hashing
- **Multi-viewer presence** — multiple tabs can watch the same session; click-to-focus controls who has keyboard input
- **Type to All** — broadcast mode sends keystrokes to every open session simultaneously
- **Application-owned terminal keys** — control and function keys reach the terminal application; search and logging have visible toolbar controls
- **Workspace navigation** — switch among terminals, desktops, and configured agent views; use the minimap and minimized-session dock to navigate larger layouts. Click **Pack** in the terminal dock to close gaps from the top left, preserving reading order and the current column count; minimized sessions stay minimized.
- **Per-window controls** — rename, move, minimize, lock, theme, and control auto-scroll for individual terminal sessions or globally
- **SSH key and password auth** — managed keys via `keys.yaml`, password-based via `sshpass`
- **Two security modes** — local auth (Argon2id + JWT + HTTPS) or trusted mode for isolated networks
- **OS service integration** — launchd (macOS), systemd (Linux), and Windows Service Control Manager support
- **YAML configuration** — human-editable config in `~/.config/webmux/`, separate from the source tree
- **Operator settings UI** — edit runtime-safe application settings from an admin-only top-bar gear
- **Audit log** — append-only JSONL event log (logins, session lifecycle)
- **Optional agent views** — disabled-by-default tmux-backed agent session browser with attach and scratch-shell support
- **Agent coordination** — built-in WebMux terminals, scoped peer context and messaging. See [session coordination](docs/session-coordination.md).
- **Optional managed hosts** — a separately installed `webmux-client` checks in over an outbound connection, links to saved SSH hosts by a one-time code, and reports host facts; see [managed-host setup](docs/managed-hosts.md)
- **Session expiry handling** — visible JWT countdown and refresh controls prevent expired browser sessions from entering reconnect loops

### VNC and Apple Screen Sharing

VNC connections accept an optional **VNC Username**. Leave it blank for classic
VNC password authentication. For Apple Screen Sharing, enter the target Mac's
account name (for example, `polar`) and its account password. The username is
saved as `vnc_username` in the VNC session; passwords remain temporary. The
`username` in `hosts.yaml` is for SSH/Mosh and is not used as a VNC username.
Enter the VNC username before choosing a saved VNC host or connecting manually.

Open WebMux over HTTPS or through a localhost SSH tunnel. noVNC requires browser
cryptography APIs that are unavailable on ordinary LAN HTTP URLs. For example:

```bash
ssh -N -L 18081:127.0.0.1:8080 your-user@webmux-server
# Open http://localhost:18081
```

## Experimental USB transport

Use **More → USB redirection** to create a local forwarding command, view its
transport status and stop your forwarding leases.
Linux, Windows and macOS peers need compatible native USB exporter/importer
software; the peers do not need to run the same OS.

`webmux usb-forward --host developer@development-host` runs beside a USB device
and forwards a separately configured native USB exporter over SSH to a loopback
listener on the receiving host. Devices can include robots, USB security keys
and other peripherals with compatible native exporter/importer software. A simple
simulated USB device is sufficient for roadmap acceptance; physical hardware is
optional. See
[setup, transport limits and acceptance status](docs/usb-forwarding.md).

## Local terminals

In **Connect to Host**, choose **Localhost · tmux** under **Quick Connect** to open a persistent shell directly on the WebMux server. No SSH server, saved host, username, or key is needed. Install `tmux` on the server and make it available on the WebMux process's `PATH`.

Local terminals use the same terminal emulator and workspace as remote SSH sessions. They run as the OS user running WebMux (not the browser's login name). Each terminal has its own `webmux-<session-id>` tmux session; reconnecting or restarting WebMux reattaches to that shell. A machine reboot ends the running shell, and recovery creates a new one.

Open **Checkpoints** in a terminal to save a named point for a verified native conversation or restore a waiting session. When WebMux starts, it can continue supported unfinished tasks from their automatic checkpoints. [Session checkpoints and startup recovery](docs/task-checkpoints-895.md)

Two-finger or wheel scrolling without modifiers goes to the selected window,
including while the pointer is over another tile or an empty add-session cell.
Hold **Shift** to pan the grid horizontally and vertically instead. In the
desktop grid, click a VNC or RDP tile to select it; the selected tile has a bright
outline. Terminal wheel input stays local even when **Type to All** is enabled.
The same terminal routing is available in connected-server views.

The wheel scrolls a local terminal's tmux pane history. WebMux enables tmux mouse mode for those sessions when it attaches, without changing other tmux sessions. For tmux reached through SSH or another independently managed connection, enable tmux mouse mode there (`tmux set -g mouse on`) to use wheel scrolling; `Ctrl+B` then `[` enters copy mode from the keyboard.

The **Pack** button stays above the local terminal grid and compacts visible
sessions from the top left while preserving the column count. Connected-server
views also provide **Pack**, combining visible terminals into one compact matrix;
that view survives page reloads without restarting terminal providers.

Closing a tile removes its WebMux record and detaches its tmux client; the shell remains available through `tmux attach -t webmux-<session-id>`. Use `exit` inside the shell, or `tmux kill-session -t webmux-<session-id>`, to terminate it permanently.

### Adding terminals

Click **+ New Terminal** in the top bar to open a localhost terminal immediately,
without a connection dialog. It fills the first empty slot in reading order, or
starts another row when the occupied layout has no empty slots. The button also
returns you to local terminals from another workspace or connected-server view.

The virtual workspace always includes at least one pane-sized column to the
right and one pane-sized row below the current layout. Use the arrow buttons
above the workspace, Shift+scroll, scrollbars, or the overview to reach them.
Click an empty slot to choose a connection, or drag a terminal title bar into it
to move the pane. Moving leaves an empty slot behind; these positions survive
page reloads.

Click **+** in an empty slot, then press Enter or choose **Localhost · tmux**
for a persistent terminal on the WebMux server. Saved remote hosts appear directly
below it; click a saved username/host/port entry to reconnect without retyping.
Expand **New or one-time remote connection** for a new host: **Connect** leaves
it unsaved, while **Save & Connect** remembers the tuple for next time.

The Coordination tab lists built-in WebMux terminals. WebMux is the default and
sole coordination provider. Existing tmux sessions can be attached from an
ordinary terminal with `tmux attach`.

### Terminal images, files, and clipboard

Drop images or files onto a terminal, or paste a screenshot using the desktop
paste shortcut. WebMux transfers the bytes to that terminal's host and inserts
its quoted file path for the shell or CLI to use. Local tmux and agent sessions
receive a server-local path; SSH/Mosh sessions receive a path on the remote
host. Transfers never press Enter or broadcast file paths to other sessions.
Up to 16 files may be transferred at once, with a 10 MiB limit per file.
Progress, errors, and delivered paths remain visible in the terminal.

SSH transfers use a separate channel through the terminal's authenticated
connection on macOS/Linux WebMux servers. Reconnect terminals created before
this feature was installed. Key authentication is a fallback, including Mosh
and Windows-hosted WebMux. Password-only connections need an active multiplexed
SSH connection. Remote hosts must provide a POSIX shell, `mktemp`, and `cat`;
they do not need WebMux installed. Remote files are placed in private
`/tmp/webmux-upload.*` directories; local staging follows the existing upload
quota/retention policy. Files may be removed by the host's temporary-file policy.

Selecting terminal text automatically copies it to the browser host’s native
clipboard when you release the mouse. Paste into any other window with the
normal desktop shortcut; no WebMux dialog is needed. In mouse-enabled apps,
hold Option on macOS or Shift on Windows/Linux while selecting.

You can also use **Copy** and **Paste** in the terminal toolbar, **Cmd+C / Cmd+V** on Mac,
or **Ctrl+Shift+C / Ctrl+Shift+V** elsewhere. On Windows/Linux, Ctrl+V pastes and
Ctrl+C copies a selection or sends an interrupt when no text is selected.
Mac Ctrl+V also supports CLI-style image paste through the browser clipboard API.
Native browser paste events work without granting background clipboard access;
toolbar clipboard access requires HTTPS or localhost and browser permission.

For commands displayed by Codex, use its **`/copy`** menu to copy the response
or code block, or **`/raw on`** for copy-friendly terminal selection. A coding
app can insert hard line breaks while formatting its output; these are different
from terminal soft wrapping. See the [copy/wrapping investigation](docs/investigations/copy-wrapped-coding-tool-output-2026-11-28.md).

Terminal applications can copy and read UTF-8 text through OSC 52, using the
pasteboard of the browser displaying that session. Copies happen immediately,
without a confirmation badge. Clipboard queries are answered only by the focused
terminal, and replies go directly to that provider, even with Type to All enabled.
Browser clipboard access requires HTTPS or localhost and site permission.
Clipboard requests are excluded from logs and replay; stale replies are discarded
after a provider restart or viewer focus change. A tmux server's own clipboard
and passthrough policies still determine which application requests reach WebMux.
Native host commands such as `pbcopy` and `pbpaste` continue to use that host's OS
pasteboard; OSC 52 connects compatible terminal applications to the browser's
pasteboard, including over SSH.
Windows uses the bundled Microsoft ConPTY runtime to preserve OSC 52 copies,
queries, and application replies. Clipboard reads use the same focused-session
policy on all server platforms.

## CLI authentication and browser companion

In a new Local or qualified SSH terminal, CLI browser requests and clicked links open a **session-linked sign-in panel**. Choose **Continue in this browser** for device codes and manual-code flows, keeping your existing browser login and passkeys. The provider returns device approval to the waiting CLI. For state-bound localhost OAuth, choose **Prepare callback relay**, sign in, then paste the final localhost URL back into the panel. WebMux delivers it once to the originating terminal host. Check the CLI for success.

Each tile's **Tools → Sign in** action also accepts a pasted link. See [CLI authentication from any browser](docs/authentication-handoff.md) for return paths, sandbox boundaries, SSH prerequisites and security details. Device-code handoffs need no Chromium; SSH callback relay needs a matching native `webmux` binary and verified non-interactive SSH key/agent access.

**Tools → Open browser** and **Use browser on terminal host** retain the companion as an explicit fallback. It needs Chrome/Chromium on the terminal host and shares only the browser viewport. **Return to terminal** keeps it alive; **End browser** clears its temporary profile. See [companion prerequisites and limitations](docs/browser-companion.md).

## Quick Start

### Homebrew (macOS and Linux)

```bash
brew trust --formula jordanhubbard/webmux/webmux
brew tap jordanhubbard/webmux https://github.com/jordanhubbard/webmux
brew install jordanhubbard/webmux/webmux
brew services start jordanhubbard/webmux/webmux
```

WebMux provides built-in terminals and messaging. See the
[coordination contract](docs/session-coordination.md) for supported scoped agent interfaces.

Open http://localhost:8080. Run services as your normal user so WebMux can
access your SSH keys. Record formula-specific trust for WebMux before
Homebrew 6 validates its tap. See
[packaging](docs/packaging.md) for upgrades, migration from a checkout,
optional tools, and runtime release bundles.

### Windows (x64 and ARM64)

Install Microsoft OpenSSH Client, then download the
`webmux-<version>-windows-x64.msi` (or `-arm64.msi` on ARM64 Windows) asset from the latest
[GitHub release](https://github.com/jordanhubbard/webmux/releases/latest). Open
a new PowerShell window after installation and run `webmux`, or run
`webmux-service install` from an elevated terminal to register the Windows
service. See [README-Windows.md](README-Windows.md) for checksum verification,
prerequisites, upgrades, and current signing information.

### Prerequisites (source builds)

- Make, a POSIX shell, tar, curl or wget, and sha256sum or shasum for Unix source builds
- Go >= 1.27.5 and Node.js 24.x (>= 24.15.0); `make` downloads checksum-verified toolchains
  into the checkout's ignored `.build/toolchains/` when these are missing or
  incompatible (Linux/macOS, x64/ARM64). Native coordination helpers require the
  qualified Node 24 series, so newer Node majors also select the private toolchain.
  Existing compatible tools are reused. No sudo or shell
  profile changes are needed. Explicit `GO` and `NODE` overrides must already work.
- Browser tests provision Playwright Chromium below `.build/playwright/` by
  default; `PLAYWRIGHT_BROWSERS_PATH` selects another cache. Explicit browser
  executable overrides must pass rendering and context-reuse checks before the
  suite starts.
- OpenSSH client (`ssh` on macOS/Linux, `ssh.exe` on `PATH` on Windows)
- tmux on macOS/Linux for built-in local terminals; source server install/start commands check for it on `PATH`
- (Optional) `sshpass` for password-based SSH auth
- (Optional) `mosh` on both ends for mosh transport
- (Optional) a VNC target for VNC sessions
- (Optional) Apache Guacamole's `guacd` 1.6.0 or newer for RDP sessions

### Supported Platforms

WebMux runs natively on all three major desktop/server platforms. Each platform guide covers prerequisites, native terminal support, service installation, and platform-specific limitations:

- **macOS**: [README-macOS.md](README-macOS.md) (Unix PTYs and launchd)
- **Linux**: [README-Linux.md](README-Linux.md) (Unix PTYs and systemd user services)
- **Windows**: [README-Windows.md](README-Windows.md) (ConPTY and Windows Service Control Manager)

### Build and Run

```bash
make            # install deps + build
make start      # start in background
```

The build installs JavaScript build dependencies with `npm ci --include=dev` from the committed
lockfile. Bootstrapped tools are selected only inside Make recipes; direct npm
commands still require a compatible Node.js on your shell's `PATH`. An initial
build needs network access for the toolchains, npm packages and Go modules.
Go module and compiler caches default to `.build/go-mod/` and `.build/go-cache/`;
set `GOMODCACHE` and `GOCACHE` to reuse another writable cache.

Open `http://localhost:8080`. On first run with local auth, you'll be prompted to create the first administrator account.

Runtime configuration and state are created under `~/.config/webmux/` by default; the source checkout remains disposable.

The Makefile and npm build commands produce a standalone Go executable with the
browser UI and configuration defaults embedded. Copy `webmux/bin/webmux`
(`webmux.exe` on Windows) anywhere and run it; state remains in `WEBMUX_HOME`.
The legacy Node backend has been removed. Reinstall existing source services
with `make install-server` (Unix), or use `webmux-service reconfigure` (Windows), if
those services still point to a Node installation. See the
[migration history](docs/go-migration.md) for prior verification evidence.

### Install the client or server

```bash
make install         # client only, to ~/.local/bin; does not start or enroll it
make install-server  # server as a launchd or systemd service
make install-all     # client and server on the same machine
```

The server service starts automatically on login and reconnects persistent sessions.
Open WebMux's Managed host dialog and copy its command, or start the client
with `webmux-client --server WEBMUX_HOST --background` to discover the server's
advertised port. Explicit URLs remain supported. Add `~/.local/bin` to PATH if
needed; `CLIENT_BINDIR` changes
the install directory.

```bash
make uninstall         # remove the client executable
make uninstall-server  # remove the server service
make uninstall-all     # remove both
```

These Make install targets support macOS and Linux. Windows uses the npm service commands documented in [README-Windows.md](README-Windows.md).
`make install-server` uses built-in WebMux coordination.

### Makefile Targets

| Target | Description |
|--------|-------------|
| `make` | Build server and client |
| `make build-server` | Build the server and browser UI |
| `make build-client` | Build the standalone client |
| `make package` | Package server and client together |
| `make package-server` | Package the server only |
| `make package-client` | Package the client only |
| `make start` | Build and start the server (background) |
| `make stop` | Stop the running server |
| `make restart` | Restart the server |
| `make status` | Check if the server is running |
| `make install` | Install the client executable only |
| `make install-server` | Install the server service |
| `make install-all` | Install client and server |
| `make uninstall` | Remove the client executable |
| `make uninstall-server` | Remove the server service |
| `make uninstall-all` | Remove both installations |
| `make test` | Run all tests (unit + e2e) |
| `make test-unit` | Typecheck + unit tests (no browser needed) |
| `make test-e2e` | E2E tests (auto-provisions a Chromium, falls back to system Chrome) |
| `make lint` | Lint all code |
| `make clean` | Stop and remove build artifacts |
| `make configure` | Update runtime config from env/args |
| `make help` | Show help with colors |

Override settings on the command line:

```bash
make start HTTP_PORT=9090
make start AUTH_MODE=none
make start SECURE_MODE=true JWT_SECRET=$(openssl rand -hex 32)
```

## Configuration

Runtime configuration lives in `~/.config/webmux/` (override with `WEBMUX_HOME`). On first run, missing configuration files are initialized from defaults embedded in the executable. Existing configuration is preserved.

Administrators can edit runtime-safe application settings from **More → Settings**. In trusted mode, Settings is available to the local operator; in secure mode, Settings is visible only to administrator accounts. The dialog manages application identity, terminal defaults and grid limits, session logging, transport preferences, hosted fonts, the default workspace, the idle session timeout, and the host switcher. Startup and security settings—ports, bind addresses, authentication mode, and secrets—remain file-managed.

### `app.yaml` — Application Settings

```yaml
app:
  listen_host: 0.0.0.0
  http_port: 8080
  https_port: 8443
  secure_mode: false
  trusted_http_allowed: true
  default_term:
    cols: 80            # terminal width in characters
    rows: 24            # terminal height in characters
    font_size: 14       # font size in pixels
    font_family: ui-monospace, "SFMono-Regular", Monaco, Menlo, Consolas, "Liberation Mono", "DejaVu Sans Mono", monospace
  font_faces:
    # Optional local fonts to make available to browser clients.
    # source paths are relative to this app.yaml file's real path.
    # - family: Custom Mono
    #   source: fonts/CustomMono.woff2
    #   weight: 400
    #   style: normal
  terminal_grid:
    max_cols: null      # null, 0, or omitted = unlimited
    max_rows: null      # null, 0, or omitted = unlimited
  session_logging:
    enabled: false      # opt in to raw terminal transcripts on disk
  transport:
    prefer_mosh: false
    ssh_fallback: true
  ui:
    idle_timeout_minutes: 0   # 0 = Never (default); whole minutes 1-10080 signs the browser out when idle
  guacd:
    host: 127.0.0.1
    port: 4822
```

The `default_term` settings control every terminal tile's dimensions and fixed-width font. Each tile is rendered at a fixed pixel size derived from `cols`, `rows`, and `font_size`. `font_family` accepts a normal comma-separated CSS font-family list and is applied across terminal and monospace UI text. Multi-word family names such as `Custom Mono` are normalized to quoted CSS family names, so `Custom Mono, Monaco, monospace` is returned and saved as `"Custom Mono", Monaco, monospace`. The size values can also be adjusted live under **Display**; changes are saved back to `app.yaml` automatically.

Optional `font_faces` entries let WebMux host local font files for browser clients. `source` paths must be relative paths to `.otf`, `.ttf`, `.woff`, or `.woff2` files; they are resolved relative to the real `app.yaml` path, so symlinked config files can keep fonts beside the shared config. The frontend fetches configured font files through authenticated same-origin routes and registers them before refitting terminals. Once a face is declared, reference its `family` name from `default_term.font_family`.

The optional `terminal_grid` settings cap the number of columns and rows available in the terminals workspace. By default both directions are unlimited. `WEBMUX_TERMINAL_GRID_MAX_COLS` and `WEBMUX_TERMINAL_GRID_MAX_ROWS` override the YAML values at runtime; set either variable to a positive integer, or to `0`/`unlimited` for no limit.

Mosh needs a UTF-8 locale. When `LANG`, `LC_CTYPE`, and `LC_ALL` are all unset or empty, WebMux supplies `en_US.UTF-8` on macOS and `C.UTF-8` elsewhere; explicit settings are preserved. With `ssh_fallback` enabled (the default), a missing Mosh executable, startup failure, or reported initial UDP connection timeout switches that session to SSH. The session retains SSH for reconnects; the saved host preference stays unchanged. Established Mosh sessions retain their normal roaming behavior, and clean logouts do not start another shell. An initial command already sent to Mosh is not replayed on asynchronous fallback, to avoid executing it twice. SSH can prompt for authentication if needed.

Set `session_logging.enabled: true` to record every newly launched SSH, mosh, exec, and agent terminal under `WEBMUX_HOME/logs/sessions/`. Logging begins when WebMux attaches to the PTY and continues while browser viewers detach and reattach. Each initial connection or reconnect receives a separate `session-<id>-<UTC timestamp>-g<generation>-<nonce>.log` file with owner-only permissions on POSIX systems. Start, stop, and error records are also written to the daily JSONL audit stream.

Click **Log** in a terminal's toolbar to pause or resume transcript logging for that session. The control turns red while logging is active. This per-session control works regardless of the global default. Pausing preserves the transcript; resuming the same session launch appends to that file, or recreates it at the same path if it was removed. A reconnect is a new launch and receives a new transcript file.

Use the magnifying glass in the terminal toolbar to search scrollback. WebMux does not intercept `Ctrl+F`, `Ctrl+Shift+L`, terminal-cycling chords, or function keys; those remain available to editors and other terminal applications. Enter, Shift+Enter, and Escape operate the search UI only while its input has focus.

Transcripts contain raw terminal output, including ANSI control sequences and commands echoed by the remote shell. They can contain paths, tokens, and other secrets; access and retention are the operator's responsibility. WebMux does not rotate or delete transcript files. Changing this setting affects newly launched or reconnected terminals, not PTYs that are already running. VNC and RDP pixel streams are not recorded.

`ui.idle_timeout_minutes` (Settings → **Idle session timeout**) signs a browser out after that many whole minutes with no keyboard, mouse, touch or wheel activity in any of the owner's tabs on that browser; `0` or blank means Never, which is the default and the behaviour before the setting existed. It is a browser sign-out only: it is separate from the configured login-token lifetime, and it never stops or changes terminals, agent sessions or recovery checkpoints, which keep running on the server and are available again after signing in. Terminal output and background polling do not count as activity, tabs share activity so a background tab cannot sign out an active one, and the deadline is computed from wall-clock time so a suspended tab still signs out on resume. It does nothing when `auth.mode` is `none`. Values that are not whole numbers from 0 to 10080 are rejected with HTTP 400.

Optional tmux-backed agent views are configured under `app.agents` and are disabled by default. See [Agent Views](docs/agent-views.md) and the sample config at [webmux/examples/agent-views/app.yaml](webmux/examples/agent-views/app.yaml).

RDP sessions are proxied through Apache Guacamole's `guacd`; use `make check-guacd` to check the local installation. Use guacd 1.6.0 or newer; see [RDP proxy setup](docs/rdp-proxy.md) for the qualified version and older-daemon rendering failure. VNC sessions connect through WebMux's authenticated WebSocket proxy. Enable either protocol per saved host with its configured port.

### `auth.yaml` — Authentication

```yaml
auth:
  mode: local          # 'none' (trusted) or 'local'
  users: []            # populated on first login via bootstrap
```

### `hosts.yaml` — Saved Hosts

```yaml
hosts:
  - id: build01
    hostname: build01.example.com
    port: 22
    username: deploy
    transport: ssh
    key_id: ''
    tags: [linux, build]
    mosh_allowed: false
    vnc_enabled: false
    vnc_port: 5900
    rdp_enabled: false
    rdp_port: 3389
```

### `keys.yaml` — SSH Keys

```yaml
keys:
  - id: prod-key
    type: ed25519
    private_key_path: ~/.ssh/prod_key
    encrypted: false
    description: Production deployment key
```

### `layout.yaml` — Tile Positions

Automatically managed. Records which session occupies which grid cell, plus the global font size.

## Authentication Modes

### Trusted Mode (no auth)

Set `auth.mode: none` and `secure_mode: false`. Only use on a network you fully control. The UI displays a warning badge.

### Secure Mode (local auth + HTTPS)

Set `auth.mode: local` and `secure_mode: true`. Place your TLS cert at `~/.config/webmux/config/tls/cert.pem` and key at `tls/key.pem`. Passwords are stored as Argon2id hashes — plaintext is never written to disk.

### Multi-User

Each user gets their own session collection. The first user is created via the bootstrap prompt on first login and becomes an administrator. Administrators can manage additional accounts under **More → Users**; sign out and sign in as another user to switch session collections.

## Directory Layout

```
~/.config/webmux/               Runtime home (WEBMUX_HOME)
  config/
    app.yaml                    Application settings
    auth.yaml                   Auth mode + user credentials
    hosts.yaml                  Saved SSH host profiles
    keys.yaml                   SSH key references
    layout.yaml                 Tile positions (auto-managed)
    tls/                        TLS cert and key (for secure mode)
  data/
    sessions/                   Persisted session metadata
    events/                     JSONL audit log (one file per day)
  logs/
    webmux.log                  Server log output
    sessions/                   Optional raw terminal transcripts

webmux/                          Source / install directory (WEBMUX_ROOT)
  config.defaults/               Default config templates (copied on first run)
  server/                        Native Go backend (source Make default)
  frontend/                      React / TypeScript frontend (Vite + xterm.js)
  service/                       launchd / systemd service templates
```

## API Reference

### REST Endpoints

| Method | Path | Description |
|--------|------|-------------|
| `GET` | `/api/health` | Health check |
| `POST` | `/api/auth/bootstrap` | First-run account creation |
| `POST` | `/api/auth/login` | Login (returns JWT) |
| `POST` | `/api/auth/refresh` | Refresh an authenticated JWT |
| `POST` | `/api/auth/ticket` | Create a short-lived WebSocket ticket |
| `POST` | `/api/auth/register` | Create additional account (requires auth) |
| `GET` | `/api/auth/status` | Auth mode + bootstrap status |
| `GET` | `/api/auth/me` | Get the current account |
| `GET` | `/api/auth/users` | List accounts (administrator only) |
| `DELETE` | `/api/auth/users/:username` | Delete an account (administrator only) |
| `GET` | `/api/sessions` | List sessions (scoped to current user) |
| `POST` | `/api/sessions` | Create session |
| `DELETE` | `/api/sessions/:id` | Delete session |
| `POST` | `/api/sessions/:id/reconnect` | Reconnect a disconnected session |
| `GET` | `/api/hosts` | List saved hosts |
| `POST` | `/api/hosts` | Save a host profile |
| `PUT` | `/api/hosts/:id` | Update host |
| `DELETE` | `/api/hosts/:id` | Delete host |
| `GET` | `/api/keys` | List SSH keys |
| `POST` | `/api/keys` | Add SSH key reference |
| `DELETE` | `/api/keys/:id` | Delete SSH key |
| `GET` | `/api/config` | Get app config |
| `PUT` | `/api/config` | Update runtime-safe app config (administrator in secure mode) |
| `GET` | `/api/config/layout` | Get layout |
| `PUT` | `/api/config/layout` | Update layout |
| `GET` | `/api/agents/config` | Get normalized agent-view config |
| `GET` | `/api/agents/sessions` | List configured agent tmux sessions |
| `GET` | `/api/coordination` | Native WebMux terminals grouped for the Coordination tab (admin) |
| `POST` | `/api/coordination/attach` | Reopen a minimized native WebMux terminal (`provider` must be `webmux`, admin) |
| `GET` | `/api/agents/:agentId/sessions` | List sessions for one configured agent |
| `POST` | `/api/agents/:agentId/attach` | Attach to a validated tmux session |
| `POST` | `/api/agents/:agentId/scratch` | Open or reuse an agent scratch shell |
| `GET` | `/api/vnc/sessions` | List VNC sessions |
| `POST` | `/api/vnc/sessions` | Create a VNC session |
| `GET` | `/api/rdp/sessions` | List RDP sessions |
| `POST` | `/api/rdp/sessions` | Create an RDP session |

### WebSocket

The browser obtains a short-lived WebSocket ticket and connects to `/api/term/:sessionId?ticket=<ticket>` for terminal I/O. Token query parameters remain a compatibility fallback. VNC and RDP use `/api/vnc/ws/:sessionId` and `/api/rdp/ws/:sessionId` respectively.

| Type | Direction | Fields |
|------|-----------|--------|
| `input` | client -> server | `data` |
| `resize` | client -> server | `cols`, `rows` |
| `focus` | client -> server | -- |
| `output` | server -> client | `data` |
| `status` | server -> client | `state`, `message` |
| `viewer_join` | server -> client | `viewer_id`, `viewer_count`, `focus_owner` |
| `viewer_leave` | server -> client | `viewer_id`, `viewer_count`, `focus_owner` |
| `focus` | server -> client | `focus_owner`, `viewer_count` |

### API discovery

Three unauthenticated, static endpoints describe the API for scripts and coding agents. All are rendered from one operation catalog in `webmux/server/internal/httpapi/api_discovery.go`, and a test fails when a registered route is neither in the catalog nor in an explicit undocumented allowlist, so they cannot drift from the server.

- `GET /api/openapi.json`: OpenAPI 3.1 document with request/response schemas, authentication requirements and the event envelope for `GET /api/events`.
- `GET /api/help`: concise JSON index with the build version, how to authenticate, documented operations and capability flags.
- `GET /llms.txt`: short markdown version for coding agents (authenticate, operation index, pointer to the OpenAPI document).

Only a vetted subset of operations is documented so far (sessions list/get, events, health, server-info, auth status); other routes still exist. The documents contain no configuration, hosts, users or paths.

### Headless CLI

The `webmux` binary includes a client of the REST and SSE API for scripts and agents. `session send` leaves a durable inbox message for one of your sessions (it never types into the terminal). `session create`, `session terminate` and `session input` wrap the REST/WebSocket calls the browser already makes and need the same owner token; `session input` types into the running program immediately, authenticating the WebSocket with a one-time ticket (the bearer token never appears in a URL) and waiting up to 20 s for the session to connect (a session connects on its first output, so a program that prints nothing until it receives input cannot be typed into), and `session create` never accepts a password (use a template, saved host or `--local`). On Windows a local session is owner-managed, so `session terminate` is refused (409, "retain this local terminal until its original stop is confirmed") until the stop is confirmed through `POST /api/sessions/{id}/local-stop`; this is deliberate, not a CLI fault. The rest is read-only. It adds no server logic: ownership, state and status are decided by the server (see `docs/ARCHITECTURE.md`, "Event feed").

```bash
webmux session list [--json]
webmux session inspect <id> [--json]
webmux session wait <id> (--state connecting|connected|disconnected|exited|error | --status working|idle|done|blocked|error) [--timeout 60s] [--json]
webmux session send <id> [--text TEXT | stdin] [--kind message|handoff] [--request-id ID] [--json]
webmux session create (--template ID | --host ID | --local) [--cols N --rows N] [--json]
webmux session terminate <id> [--json]
webmux session input <id> [--text TEXT | stdin] [--enter] [--json]
webmux events [--types session.,program.status_changed] [--session <id>] [--after N] [--json]
```

- **Node:** `--server URL`, else `WEBMUX_SERVER`, else the local default `http://127.0.0.1:8080`. Plain `http` is refused for non-loopback hosts; use `https`. Redirects are never followed.
- **Credentials:** a user bearer token from `WEBMUX_TOKEN` or `--token-file PATH` (first line). A token is never accepted as a command-line value and is never printed. These commands do not use the session-scoped coordination capability or any other ambient credential, even inside a WebMux session: they act only with the token you give them.
- **Output:** a table by default; `--json` prints stable fields (`id, kind, host, transport, state, title, program_status, created_at, updated_at`). `program_status` is terminal-reported (`source: "reported"`) and untrusted; human output strips control, escape and bidi characters and truncates long text. JSON output carries the server's strings unmodified. `wait --status` ignores stale reports; `--state exited` means `disconnected`. `--timeout 0` waits indefinitely.
- **`wait`** subscribes to `/api/events`, rechecks the session on connect, on each relevant event and after a resync (at most 4 checks per second), and exits when the condition holds. **`events`** tails the feed (one JSON object per line with `--json`), reconnects with `Last-Event-ID`, and on `stream.resync` prints the resync event and then a snapshot (`stream.snapshot` with `--json`) refetched from `GET /api/sessions`. Without `--after` the stream is live only; Ctrl-C ends `events` cleanly.
- **Exit codes:** 0 success or condition met, 1 error, 2 usage, 3 timeout, 4 authentication failure (401/403 or no token), 5 not found, 130 interrupted. With `--json`, errors are `{"error":{"code","message"}}` on stderr.

Session create, send and terminate are intentionally not available here.

## Development

Run npm commands from `webmux/`. For the native backend:

```bash
cd webmux
npm run dev:backend
```

In a second terminal, run the frontend development server from `webmux/`:

```bash
npm run dev:frontend
```

It proxies API requests to the running backend. `dev:backend` builds Go before
starting it; stop and rerun the command after Go changes.

Run quality checks from the repository root:

```bash
make test
make lint
# Run browser tests from the application workspace
cd webmux
npx playwright install chromium
npm run test:e2e
```

If Playwright does not publish a bundled Chromium build for the host OS, set `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` to a compatible installed Chrome or Chromium executable before running `npm run test:e2e`.

The native browser companion is selected separately from the test driver.
`WEBMUX_BROWSER_EXECUTABLE` takes precedence; otherwise macOS prefers installed
Chromium/Chrome, followed by `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and Playwright's
managed Chromium. Default Linux application E2E test runs check the selected companion with its sandbox
enabled, renders and reopens two private contexts, and reports its executable and
version before discovering tests or allocating server fixtures. An unusable
selection fails immediately without choosing a replacement. If host sandbox
policy refuses managed Chromium, explicitly select a compatible installed browser,
for example `WEBMUX_BROWSER_EXECUTABLE=/usr/bin/google-chrome make test-e2e`.
This readiness check does not replace the application's browser/profile tests.
Browser-free custom configurations and `--list`/`--help` keep their browser-free
startup. Custom application configurations own their fixture readiness; the
standalone `node scripts/browser-companion-preflight.mts` check is available from
`webmux/` when they use the native companion.

Default Linux application E2E runs also require `dbus-daemon`, `busctl`,
`gnome-keyring-daemon` and the system Python GIO binding (Ubuntu packages `dbus`,
`systemd`, `gnome-keyring`, `python3-gi`).
Each file gets a separate session bus and encrypted disposable keyring. This
keeps anonymous fixture cookies independent of the desktop's unlock prompt;
the browser's normal key storage and sandbox settings stay enabled. The fixture
checks the Secret Service process owner and unlocked private vault before
starting the application, then stops its processes and removes the vault.
The metadata query completes a read-only service call before reading the lock
property on that same connection, with owner checks before and after the read.
Readiness stays within the original eight-second budget. `/usr/bin/python3 -I`
keeps this query independent of a selected virtual environment or `PYTHONPATH`.
Missing prerequisites fail the run. Personal profiles and keyrings are untouched.
To qualify the native fixture itself on Linux, run
`/usr/bin/python3 -I scripts/private-keyring-query.test.py` and
`node --test scripts/private-browser-keyring.native.test.mts` from `webmux/`.
These anonymous fixture results do not qualify personal-profile authentication.

Browser test invocations without an explicit `--output` use separate
`webmux/test-results/run-<id>/` directories, with per-file directories inside a
full-suite run. This preserves earlier diagnostic receipts when CI later checks
screenshot repeatability. Use `npm run test:e2e -- --output=chosen-directory`
to select a fixed directory; Playwright clears that directory when the run starts.

### Targeted Go tests

Direct Go commands do not inherit Make's private Node toolchain or writable Go
caches. Native coordination helpers require Node **24.x**; selecting Node 22 or
26 can refuse native creation before its owner request directory is created.
For targeted helper checks on Linux/macOS, run from the repository root:

```bash
make toolchain-node toolchain-go
go_version=$(awk '$1 == "go" { print $2; exit }' webmux/server/go.mod)
PATH="$PWD/.build/toolchains/node/bin:$PWD/.build/toolchains/go-$go_version/go/bin:$PATH" \
GOMODCACHE="$PWD/.build/go-mod" GOCACHE="$PWD/.build/go-cache" \
CGO_ENABLED=1 GOMAXPROCS=2 \
  go -C webmux/server test -race -p 2 ./internal/nativeobserve -count=1
```

Race execution requires a native C compiler. These cache settings avoid a
read-only shared module cache; they do not modify the caller's shell profile.
The [native x64/ARM64 toolchain qualification](docs/validation/native-create-toolchain-2026-11-27/README.md)
retains unsupported-runtime failures alongside the unchanged Node 24 controls.
This targeted command does not replace the full `make test` gate.

## Contributing

Public bug reports, feature requests, and proposed changes belong in [GitHub Issues](https://github.com/jordanhubbard/webmux/issues) and pull requests. The project does not use beads. Maintainers use [mac](https://github.com/jordanhubbard/mac) for internal task tracking and work dispatch; contributors do not need mac to file an issue or submit a pull request.

Before opening a pull request, run `make test` and `make lint`; describe the user-visible change and link the issue it addresses.

Thanks to the people who have contributed code and reviews as WebMux grew beyond its original one-person experiment, including [Isaiah Weiner](https://github.com/zoratu), [Shawn Edwards](https://github.com/lesserevil), and [Trent Nelson](https://github.com/tpn). GitHub's [contributors page](https://github.com/jordanhubbard/webmux/graphs/contributors) is the canonical, evolving record.

## Security Notes

- Remote **passwords** are held in memory only during session setup (5-minute TTL), then zeroed. They are never written to disk.
- **JWT tokens** use `app.login_lifetime_minutes` (default 480 minutes). Administrators can change this in Settings → **Login lifetime** or `PUT /api/config`; new and refreshed tokens use the current setting, and existing tokens keep their signed expiry. Set `JWT_SECRET` to a strong random value in production.
- **Rate limiting**: 300 req/min globally, 10 req/15 min on auth endpoints.
- SSH connections use `StrictHostKeyChecking=accept-new`.
- In secure mode, CORS is restricted to same-origin.

## Deployment

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `WEBMUX_HOME` | `~/.config/webmux` | Runtime config, data, and log directory (`%USERPROFILE%\.config\webmux` on Windows) |
| `WEBMUX_ROOT` | source tree `webmux/` | Install directory (frontend assets, default configs) |
| `HTTP_PORT` | from `app.yaml` | Override HTTP port |
| `HTTPS_PORT` | from `app.yaml` | Override HTTPS port |
| `JWT_SECRET` | dev default | **Change in production** |

### Service Management

```bash
make install-server    # build + install launchd (macOS) or systemd (Linux) user service
make uninstall-server  # stop + remove the service
make status       # check if running
make restart      # rebuild + deliberate restart via the service manager
```

The service auto-starts on login and restarts on crash. On startup, all persistent sessions with key/agent-based auth are automatically reconnected. Password-only sessions require manual reconnect since passwords are not persisted.

Once the service is installed, `make start` / `make stop` / `make restart` are **service-manager aware**: they drive `launchctl` (macOS) or `systemctl --user` (Linux) rather than killing the process directly, so a restart is a *deliberate* restart and the service manager does not treat it as a crash. On a host where the service is *not* installed, the same targets fall back to direct pidfile-based process control for development use. On Windows, use the deliberate SCM commands `npm run service:start|stop|restart` described in [README-Windows.md](README-Windows.md).

On Linux, run `sudo loginctl enable-linger "$USER"` with administrator authorization
to start the service at boot and keep it running after logout. Verify with
`loginctl show-user "$USER" -p Linger` (`Linger=yes`). If unprivileged `loginctl`
reports `Authorization not available`, use `sudo` or ask an administrator; see
[Linux service setup](README-Linux.md#install-as-a-service).

## The Totally True and Not At All Embellished History of WebMux

### The continuing adventures of Jordan Hubbard and Sir Reginald von Fluffington III

> *Part 10 of an ongoing chronicle. [← Part 9: sheme](https://github.com/jordanhubbard/sheme#the-totally-true-and-not-at-all-embellished-history-of-sheme) | [Part 11: usdagent →](https://github.com/jordanhubbard/usdagent#the-totally-true-and-not-at-all-embellished-history-of-usdagent)*
> *[Chronicle index](https://github.com/jordanhubbard/ai-template/blob/main/CHRONICLE.md) · Ordered by first recorded AI-assisted commit.*
> *Sir Reginald von Fluffington III appears throughout.  He does not endorse any of it.*

The programmer had, at various points, built a shell extension language, a Scheme interpreter, a programming language from scratch, and eight aviation applications in three languages.  What he had not done, until now, was stare at a wall of terminals and think, "This should be a website."

He was staring at a wall of terminals.

Sir Reginald von Fluffington III was asleep on the keyboard of the one terminal that mattered -- the one currently SSH'd into a production host that was, in the programmer's words, "doing something interesting."  Sir Reginald did not find it interesting.  Sir Reginald found it warm.

"Reggie," the programmer said, in the tone of a man who has just had an idea and has not yet realized that it is large, "I am tired of tmux."

Sir Reginald opened one eye.  He had heard this kind of announcement before -- four times, specifically -- and each time it had resulted in a sustained period of typing, an invocation of the word "elegant," and a new repository.  He closed the eye.

"Not tired of terminal multiplexing," the programmer clarified, because precision mattered to him even when his audience was a cat.  "Tired of terminal multiplexing that requires me to be on the jump box.  What I want is a jump box that runs in a browser.  A persistent, shared terminal wall.  Multiple sessions.  Tiling layout.  Click to focus.  Type to all."  He paused.  "WebSocket-backed xterm.js with node-pty for proper PTY semantics."

Sir Reginald shifted his weight slightly, causing the terminal beneath him to emit a string of characters that, in a different context, might have been interpreted as a command.  In this context, they were interpreted as Sir Reginald's position on the matter.

"It will have two authentication modes," the programmer continued, undeterred.  "Argon2id for password hashing.  JWT tokens.  Rate limiting.  An audit log.  YAML configuration -- human-editable, because I have opinions about TOML that I will not share at this time."  He did not share them.  Sir Reginald noted, in his internal ledger under "small mercies," that the TOML lecture had been deferred.

What emerged was WebMux: a React frontend talking to an Express backend over WebSockets, with xterm.js rendering 256-color terminals in a scrollable 2D grid, and node-pty spawning real PTY processes on the jump box.  SSH sessions with keepalive.  Mosh transport for the adventurous.  Password auth via sshpass for the pragmatic, SSH key auth for the principled.  Split right, split below, reconnect on disconnect.  Five thousand lines of scrollback per terminal, which is approximately four thousand nine hundred more lines than Sir Reginald has ever found useful.

The "Type to All" feature -- broadcast mode, where keystrokes go to every open session simultaneously -- arrived because the programmer had once needed to run the same command on twelve hosts and had done it by switching between twelve tmux panes like a man playing a pipe organ with his forehead.  "Never again," he told Sir Reginald, who was now sitting on the trackpad in a way that kept selecting and deselecting the broadcast toggle.  The orange border that appeared when broadcast mode was active was, the programmer noted, "a visual affordance."  Sir Reginald found it garish.

The multi-viewer presence system -- the part where multiple browser tabs can watch the same session, with click-to-focus determining who has keyboard input -- was described by the programmer as "collaborative."  Sir Reginald, who has never collaborated with anyone on anything, and who considers the concept of shared focus to be a fundamental misunderstanding of how attention works, did not weigh in.  He did, however, sit on the laptop's power cable until it disconnected, which the programmer chose to interpret as unrelated.

The security model was, by the programmer's standards, restrained.  Passwords held in memory for five minutes, then zeroed.  Never written to disk.  Argon2id hashes for stored credentials.  Rate limiting on auth endpoints -- ten requests per fifteen minutes, because the programmer had read enough breach reports to know that the distance between "login form" and "liability" is measured in failed attempts per second.  Trusted mode existed for isolated networks, marked with a warning badge that Sir Reginald would describe, if he described things, as "insufficient."

"The whole thing is portable," the programmer said, gesturing at the `config/` directory.  "YAML files.  Copy the directory.  Run `npm install`.  Start the service.  Lift and shift."  He said "lift and shift" with the satisfaction of a man who has just avoided writing a Dockerfile, and who knows, on some level, that the Dockerfile is coming eventually.

Sir Reginald had, by this point, migrated from the keyboard to the sectional chart that was still on the kitchen table from the Aviation project.  He was lying on the part that showed Class B airspace around SFO, which he considered his territory, and which was now covered in cat hair in a pattern that, if you squinted, resembled a denial-of-service attack on the programmer's ability to plan approaches.

A later adventure became [mac](https://github.com/jordanhubbard/mac#the-totally-true-and-not-at-all-embellished-history-of-mac), a multi-agent coordinator control plane. The route from one wall of terminals to a fleet of durable agents was neither direct nor sensible, but it is documented there for anyone determined to follow it.

WebMux did not remain a one-person production experiment. Other humans now contribute code, reviews, bug reports, and operating experience. Sir Reginald continues to withhold his endorsement, citing "procedural concerns," "insufficient tuna," "a general atmosphere of hubris," "aviation," and, in a filing delivered by walking across every open terminal session simultaneously in what can only be described as an analog implementation of broadcast mode, "multiplexing."

## License

BSD 2-Clause. See [LICENSE](LICENSE).
