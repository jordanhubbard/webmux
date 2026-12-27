# Running WebMux on Linux

The source Makefile runs WebMux's Go backend on Linux using Unix pseudoterminals. It can build the application, run it directly, or install it as a systemd user service.

## Homebrew installation

Homebrew supports both macOS and Linux:

```bash
brew trust --formula jordanhubbard/webmux/webmux
brew tap jordanhubbard/webmux https://github.com/jordanhubbard/webmux
brew install jordanhubbard/webmux/webmux
brew services start jordanhubbard/webmux/webmux
```

The formula installs tmux for WebMux's built-in terminals and coordination.

Run these commands as your normal user. Open http://localhost:8080, or run
`webmux` for foreground operation. Record formula-specific trust for WebMux
before Homebrew 6 validates its tap. See
[packaging](docs/packaging.md) for service requirements, upgrades, migration,
and release bundles. The instructions below cover building and running from a
source checkout.

## Prerequisites

- A supported 64-bit or ARM64 Linux distribution
- Make, tar, curl or wget, and sha256sum
- Go 1.27.5 or newer and Node.js 24.x (>= 24.15.0) (automatically provisioned by `make`
  on x64/ARM64 when missing or incompatible)
- Git and OpenSSH Client
- A C/C++ toolchain and Python if npm must compile a native dependency

On Debian or Ubuntu, install the common prerequisites with:

```bash
sudo apt update
sudo apt-get install -y git openssh-client build-essential python3 curl ca-certificates
```

Run `make` to download checksum-verified Go and Node toolchains into
`.build/toolchains/`, without sudo or shell profile changes. Compatible installed
tools are reused. Go caches also default to `.build/`; explicit `GOMODCACHE` and
`GOCACHE` settings override these defaults. Direct npm/Go commands outside Make
need compatible tools on your shell's PATH. To use tools installed separately,
verify them before building:

```bash
node --version
go version
ssh -V
```

Install `tmux` for built-in local terminals and agent views. Source server
installation, start, and restart commands check for it on the server PATH and
stop with installation guidance if it is missing:

```bash
sudo apt-get install -y tmux
```

Optional packages include `sshpass` for password-based SSH, `mosh` for mosh transport, and `guacd` for RDP:

```bash
sudo apt install sshpass mosh guacd
```

Package names vary by distribution. SSH keys are preferred over `sshpass`. VNC support does not require a separate local proxy.

## Build and Run

```bash
git clone https://github.com/jordanhubbard/webmux.git
cd webmux
make
make start
```

Open `http://localhost:8080`. Runtime configuration and state default to `~/.config/webmux/`.

## Install as a Service

```bash
make install-server
make status
```

This installs `~/.config/systemd/user/webmux.service` and starts WebMux as the
installing user so it can access that user's SSH configuration and keys.
WebMux provides built-in terminals and coordination.

The installer checks the loaded `ExecStart` before stopping WebMux. After
startup it verifies that systemd's main process is running the new executable
and reports its source revision when the build has Git metadata. If a drop-in
selects an older or versioned executable, the installer reports the effective
path and leaves the running service and drop-ins in place. Inspect the loaded
configuration with `systemctl --user cat webmux.service` and update the
effective `ExecStart` before retrying. If you manage versioned binaries, deploy
the new build to your versioned location, update the override, and run
`systemctl --user daemon-reload` and `systemctl --user restart webmux.service`
as part of that deployment.

Use the repository Makefile for service management:

```bash
make restart
make stop
make uninstall-server
```

Installation starts WebMux immediately and enables it for future logins. To start
the user service at boot and keep it running after the last logout, enable
lingering with administrator authorization:

```bash
sudo loginctl enable-linger "$USER"
loginctl show-user "$USER" -p Linger
```

Verify that the second command prints `Linger=yes`. An unprivileged
`loginctl enable-linger` depends on system polkit policy; if it reports
`Authorization not available`, use the `sudo` command above or ask an
administrator to enable lingering for your account. Run `make install-all` and
`systemctl --user` as your normal user. The installer does not change lingering.

Logs are written to `~/.config/webmux/logs/webmux.log` unless `WEBMUX_HOME` is overridden.

## Platform Notes

- `make check-guacd` reports whether the RDP proxy is installed.
- Package and firewall commands differ across distributions; expose only the configured WebMux port.
- When exposing WebMux beyond the local host, use local authentication, set a strong `JWT_SECRET`, configure TLS, and apply appropriate firewall or network controls.

Return to the [main README](README.md).

## Headless browser qualification and the desktop keyring

The browser companion retains Chromium's normal encrypted cookie storage. Its
Linux Secret Service login collection must be unlocked when Chrome needs it.
An SSH shell with a locked desktop keyring can stall the first network
navigation before an HTTP connection is opened.

For native tests on a headless Linux worker, install `dbus-user-session` and
`gnome-keyring`, then run an isolated encrypted fixture:

```bash
python3 scripts/with-test-keyring.py make test
```

The wrapper uses a private D-Bus session, private data/control directories and a
random in-memory password. It verifies that the disposable login collection is
unlocked before invoking the command, then stops its own keyring daemon. The
operator's desktop collection and browser security flags remain unchanged.
Production services use the operator's intended desktop Secret Service session.
