// Command webmux serves the browser UI and native terminal/desktop APIs.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/assets"
	"github.com/jordanhubbard/webmux/server/internal/authhandoff"
	"github.com/jordanhubbard/webmux/server/internal/browser"
	"github.com/jordanhubbard/webmux/server/internal/browseropen"
	"github.com/jordanhubbard/webmux/server/internal/cli"
	appconfig "github.com/jordanhubbard/webmux/server/internal/config"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/coordinationmcp"
	"github.com/jordanhubbard/webmux/server/internal/httpapi"
	"github.com/jordanhubbard/webmux/server/internal/macsetup"
	"github.com/jordanhubbard/webmux/server/internal/manualcontrol"
	"github.com/jordanhubbard/webmux/server/internal/nativeobserve"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
	"github.com/jordanhubbard/webmux/server/internal/usbforward"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

func main() {
	if err := run(); err != nil {
		if len(os.Args) == 2 && os.Args[1] == "--browser-worker" {
			code := browser.WorkerExitCode(err)
			if code == 1 {
				slog.Error("browser worker stopped", "error", err)
			}
			os.Exit(code)
		}
		var helperExit recovery.ExitStatusError
		if errors.As(err, &helperExit) {
			os.Exit(helperExit.ExitCode())
		}
		var childExit *exec.ExitError
		if errors.As(err, &childExit) {
			// Native CLI aliases preserve the child's own diagnostics. The USB
			// command adds cleanup context around SSH's status; retain that
			// explanation as well as its nonzero exit code.
			if len(os.Args) >= 2 && os.Args[1] == "usb-forward" {
				slog.Error("USB forwarding stopped", "error", err)
			}
			os.Exit(childExit.ExitCode())
		}
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() (resultErr error) {
	if filepath.Base(os.Args[0]) == "git" {
		return recovery.RunOpenCodeSnapshotGit(os.Args[1:])
	}
	manualEnabled := os.Getenv("WEBMUX_MANUAL_CONTROL") == "1"
	_ = os.Unsetenv("WEBMUX_MANUAL_CONTROL")
	var manual *manualcontrol.Owner
	// Register first so completion is published only after every server,
	// session and temporary asset has finished its existing cleanup.
	defer func() { resultErr = errors.Join(resultErr, manual.Close()) }()
	// Let source Make finish first-execution preparation before its bounded
	// startup observation. This mode opens no home, listener or user session.
	if len(os.Args) == 2 && os.Args[1] == "--manual-control-prepare" {
		return nil
	}
	if len(os.Args) >= 2 && os.Args[1] == workersupervisor.Helper {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return workersupervisor.Run(ctx, os.Args[2:])
	}
	if len(os.Args) == 3 && os.Args[1] == "coordinate" && os.Args[2] == "mcp" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return coordinationmcp.Run(ctx)
	}
	if len(os.Args) >= 2 && os.Args[1] == "coordinate" {
		return coordinationclient.Run(os.Args[2:], os.Stdin, os.Stdout)
	}
	if len(os.Args) >= 2 && os.Args[1] == "prepare-local-recovery" && recovery.CLIName(filepath.Base(os.Args[0])) == "" {
		return prepareLocalRecovery(os.Args[2:])
	}
	if len(os.Args) >= 2 && (os.Args[1] == "session" || os.Args[1] == "events") && recovery.CLIName(filepath.Base(os.Args[0])) == "" {
		// Read-only headless client; exits with its own documented codes.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := cli.Run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
		stop()
		if code != 0 {
			os.Exit(code)
		}
		return nil
	}
	if len(os.Args) == 2 && os.Args[1] == recovery.CodexFilesHelper {
		return recovery.RunCodexFilesHelper()
	}
	if len(os.Args) >= 2 && os.Args[1] == nativeobserve.Helper {
		return nativeobserve.Run(os.Args[2:])
	}
	if len(os.Args) == 2 && (os.Args[1] == "--native-provider-bootstrap" || os.Args[1] == "--native-provider-owner") {
		return terminal.RunNativeProviderHelper(context.Background(), os.Args[1], os.Stdin, os.Stdout)
	}
	// Recovery helpers also run through the browser companion's CLI aliases.
	// Handle private hooks and preflight before dispatching by executable basename.
	if len(os.Args) >= 2 && os.Args[1] == "--recovery-claude-hook" {
		return recovery.ClaudeSessionHook(os.Args[2:], os.Stdin)
	}
	if len(os.Args) == 2 && os.Args[1] == "--recovery-preflight" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return recovery.ServeNativePreflightContext(ctx, os.Stdin, os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == "--macos-permission-probe" {
		return macsetup.ProbeWorker(os.Stdout)
	}
	if len(os.Args) >= 2 && (os.Args[1] == "usb-forward" || os.Args[1] == "--usb-forward-worker") {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if os.Args[1] == "usb-forward" {
			return usbforward.Run(ctx, os.Args[2:], os.Stderr)
		}
		if len(os.Args) != 2 {
			return errors.New("USB worker does not accept command-line arguments")
		}
		return usbforward.WorkerStdio(ctx)
	}

	if len(os.Args) == 3 && os.Args[1] == "--browser-connect" {
		return terminal.ConnectBrowser(os.Args[2])
	}
	name := filepath.Base(os.Args[0])
	if recovery.CLIName(name) != "" {
		return recovery.RunCLI(name, os.Args[1:])
	}
	switch name {
	case "webmux-open", "webmux-open.exe", "open", "xdg-open", "sensible-browser":
		if name == "webmux-open.exe" {
			name = "webmux-open"
		}
		return browseropen.Handle(name, os.Args[1:])
	}
	if len(os.Args) >= 2 && os.Args[1] == "--browser-open" {
		return browseropen.Open(os.Args[2:])
	}
	if len(os.Args) == 2 && os.Args[1] == "--recovery-opencode-git-view" {
		return recovery.RunOpenCodeGitView()
	}
	if len(os.Args) >= 5 && os.Args[1] == "--recovery-opencode-viewer-start" {
		return recovery.RunOpenCodeViewerStart(os.Args[2], os.Args[3:])
	}
	if len(os.Args) >= 5 && os.Args[1] == "--recovery-opencode-snapshot-start" {
		return recovery.RunOpenCodeSnapshotStart(os.Args[2], os.Args[3:])
	}
	if len(os.Args) == 2 && os.Args[1] == "--recovery-opencode-snapshot-guard" {
		return recovery.RunOpenCodeSnapshotGuard()
	}
	if len(os.Args) >= 2 && os.Args[1] == "--recovery-opencode-catalog-guard" {
		return recovery.RunOpenCodeCatalogGuard(os.Args[2:]...)
	}
	if len(os.Args) >= 2 && os.Args[1] == "--recovery-opencode-mounted" {
		return recovery.RunMountedOpenCodeCommand(os.Args[2:])
	}
	if len(os.Args) >= 2 && os.Args[1] == "--recovery-opencode-backend" {
		switch {
		case len(os.Args) == 3:
			return recovery.RunOpenCodeBackend(os.Args[2], false, false)
		case len(os.Args) == 4 && os.Args[3] == "--protect-snapshot-config":
			return recovery.RunOpenCodeBackend(os.Args[2], true, false)
		case len(os.Args) == 4 && os.Args[3] == "--sealed-executable":
			return recovery.RunOpenCodeBackend(os.Args[2], false, true)
		case len(os.Args) == 5 && os.Args[3] == "--protect-snapshot-config" && os.Args[4] == "--sealed-executable":
			return recovery.RunOpenCodeBackend(os.Args[2], true, true)
		default:
			return errors.New("invalid OpenCode backend arguments")
		}
	}
	if len(os.Args) >= 2 && os.Args[1] == "--recovery-event" {
		return recovery.ShellEvent(os.Args[2:], os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == "--recovery-rpc" {
		return recovery.ServeRPC(context.Background(), os.Stdin, os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == "--recovery-capabilities" {
		fmt.Println("1")
		return nil
	}
	if len(os.Args) == 2 && os.Args[1] == "--session-shell" {
		return terminal.SessionShell()
	}
	if len(os.Args) == 3 && os.Args[1] == "--session-attach" {
		return terminal.AttachSession(os.Args[2])
	}
	if len(os.Args) == 2 && os.Args[1] == "--recovery-wait" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return recovery.WaitForRecovery(ctx)
	}
	if len(os.Args) == 2 && os.Args[1] == "--recovery-read-command" {
		command, err := recovery.ReadReplay()
		if err == nil {
			fmt.Print(command)
		}
		return err
	}
	if len(os.Args) == 2 && os.Args[1] == "--browser-shell" {
		return browseropen.Shell()
	}
	if len(os.Args) == 2 && os.Args[1] == "--browser-capabilities" {
		fmt.Println("1")
		return nil
	}

	if len(os.Args) == 2 && os.Args[1] == "--auth-callback" {
		return authhandoff.Worker(os.Stdin, os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == "--browser-profile-remove" {
		return browser.RemoveProfile(os.Stdin, os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == "--browser-worker" {
		return browser.Worker(os.Stdin, os.Stdout)
	}
	// A server started from a WebMux terminal owns a new provider namespace.
	// Its local RPCs and launched shells must agree on this server's cache,
	// rather than importing the parent terminal's pinned cache location.
	_ = os.Unsetenv("WEBMUX_RECOVERY_CACHE_HOME")
	root := flag.String("root", os.Getenv("WEBMUX_ROOT"), "optional directory overriding embedded web/ and config.defaults/")
	home := flag.String("home", os.Getenv("WEBMUX_HOME"), "writable configuration/data directory")
	listen := flag.String("listen", "", "override HTTP listen address (e.g. 127.0.0.1:18080)")
	flag.Parse()
	slaveHost := os.Getenv("WEBMUX_SLAVE_HOST")
	slavePort := 0
	if slaveHost != "" {
		var err error
		slavePort, err = parseSlavePort(os.Getenv("WEBMUX_SLAVE_PORT"))
		if err != nil {
			return err
		}
	}
	if *home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*home = filepath.Join(userHome, ".config", "webmux")
	}
	defaults, web, err := runtimeAssets(*root)
	if err != nil {
		return err
	}
	defer defaults.Close()
	store, ownership, err := storage.OpenServerFS(*home, defaults.FS())
	if err != nil {
		return err
	}
	defer ownership.Close()
	if os.Getenv("WEBMUX_LOG_TO_HOME") == "1" {
		logFile, err := os.OpenFile(filepath.Join(store.Home, "logs", "webmux.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return fmt.Errorf("open WebMux service log: %w", err)
		}
		defer logFile.Close()
		slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, logFile), nil)))
	}
	if manualEnabled {
		manual, err = manualcontrol.Begin(store.Home)
		if err != nil {
			return fmt.Errorf("initialize manual process ownership: %w", err)
		}
	}
	var config struct {
		App struct {
			Name       string `yaml:"name"`
			ListenHost string `yaml:"listen_host"`
			HTTPPort   int    `yaml:"http_port"`
			HTTPSPort  int    `yaml:"https_port"`
			SecureMode bool   `yaml:"secure_mode"`
		} `yaml:"app"`
	}
	if err := store.ReadConfig("app.yaml", &config); err != nil {
		return fmt.Errorf("load app config: %w", err)
	}
	httpPort, err := port("HTTP_PORT", config.App.HTTPPort)
	if err != nil {
		return err
	}
	httpsPort, err := port("HTTPS_PORT", config.App.HTTPSPort)
	if err != nil {
		return err
	}
	restartRequests := make(chan struct{}, 1)
	api, err := httpapi.New(store, httpapi.Options{Restart: func() error {
		select {
		case restartRequests <- struct{}{}:
			return nil
		default:
			return errors.New("restart already requested")
		}
	}, Name: config.App.Name, SecureMode: config.App.SecureMode, JWTSecret: os.Getenv("JWT_SECRET"), WebDir: web.directory, WebFS: web.files})
	if err != nil {
		return fmt.Errorf("initialize API: %w", err)
	}
	defer func() {
		if err := api.Close(); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("close sessions: %w", err))
		}
	}()
	var certificate *tls.Certificate
	certFile, keyFile := store.ConfigPath("tls/cert.pem"), store.ConfigPath("tls/key.pem")
	_, certErr := os.Stat(certFile)
	_, keyErr := os.Stat(keyFile)
	if certErr == nil || keyErr == nil || config.App.SecureMode {
		pair, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return fmt.Errorf("load TLS certificate: %w", err)
		}
		certificate = &pair
	} else if !errors.Is(certErr, os.ErrNotExist) || !errors.Is(keyErr, os.ErrNotExist) {
		return fmt.Errorf("inspect TLS files: %w", errors.Join(certErr, keyErr))
	}
	address := net.JoinHostPort(config.App.ListenHost, strconv.Itoa(httpPort))
	if *listen != "" {
		address = *listen
	}
	httpListener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	defer httpListener.Close()
	listeners := []net.Listener{httpListener}
	if certificate != nil {
		listener, err := net.Listen("tcp", net.JoinHostPort(config.App.ListenHost, strconv.Itoa(httpsPort)))
		if err != nil {
			return err
		}
		defer listener.Close()
		listeners = append(listeners, tls.NewListener(listener, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*certificate}}))
	}
	// Private/loopback listeners do not participate in network discovery.
	if *listen == "" && config.App.ListenHost != "127.0.0.1" && config.App.ListenHost != "::1" && config.App.ListenHost != "localhost" {
		if host, err := os.Hostname(); err == nil {
			tlsPort := 0
			if certificate != nil {
				tlsPort = listeners[1].Addr().(*net.TCPAddr).Port
			}
			bound := httpListener.Addr().(*net.TCPAddr).AddrPort()
			discoveryAddress := bound.Addr()
			if discoveryAddress.IsLinkLocalUnicast() && discoveryAddress.Zone() == "" {
				// Linux may omit the zone in getsockname. The successful bind
				// proves the configured scope for this exact address.
				if configured, err := netip.ParseAddr(config.App.ListenHost); err == nil && configured.WithZone("") == discoveryAddress {
					discoveryAddress = configured
				}
			}
			api.StartNodeDiscovery(host, int(bound.Port()), tlsPort, discoveryAddress.String())
		}
	}
	// mac browse is receive-only. A missing mac, or no multicast, leaves mac
	// features disabled and does not stop the server.
	api.StartMacBridge()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	maintenanceCtx, cancelMaintenance := context.WithCancel(ctx)
	maintenanceDone := make(chan struct{})
	go func() { defer close(maintenanceDone); api.MaintainUploads(maintenanceCtx) }()
	defer func() { cancelMaintenance(); <-maintenanceDone }()
	var agentServer *http.Server
	agentListener, agentErr := net.Listen("tcp", "127.0.0.1:0")
	if agentErr != nil {
		ipv6, ipv6Err := net.Listen("tcp6", "[::1]:0")
		if ipv6Err != nil {
			agentErr = errors.Join(agentErr, ipv6Err)
		} else {
			agentListener, agentErr = ipv6, nil
		}
	}
	if agentErr != nil {
		if manual != nil {
			return fmt.Errorf("manual process control listener: %w", agentErr)
		}
		slog.Warn("local session coordination interface unavailable", "error", agentErr)
	} else {
		defer agentListener.Close()
		endpoint := "http://" + agentListener.Addr().String()
		if err := manual.Publish(endpoint, stop); err != nil {
			return fmt.Errorf("publish manual process ownership: %w", err)
		}
		api.EnableSessionCoordination(endpoint)
		agentServer = &http.Server{Handler: manual.Wrap(api.CoordinationAgentHandler()), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
		defer agentServer.Close()
	}
	// Serve before restoration: an ordinary child may use its interface as soon
	// as it starts, even while another provider is still restoring. Admission
	// checks the broker's observed live run, never a saved connected flag.
	if agentServer != nil {
		go func() {
			if err := agentServer.Serve(agentListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Warn("local coordination interface stopped", "error", err)
			}
		}()
	}
	if err := api.RestoreSessions(); err != nil {
		return fmt.Errorf("restore sessions: %w", err)
	}
	api.StartOperatingModes()
	if slaveHost != "" {
		if err := api.StartSlave(slaveHost, slavePort); err != nil {
			return fmt.Errorf("initialize slave session: %w", err)
		}
		slog.Info("slave console initialized", "host", slaveHost, "port", slavePort)
	}
	handler := api.Handler()
	servers := make([]*http.Server, 0, len(listeners))
	failures := make(chan error, len(listeners))
	for i, listener := range listeners {
		server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 1 << 20}
		pending := pendingHTTPConnections{connections: make(map[net.Conn]struct{})}
		server.ConnState = pending.observe
		server.RegisterOnShutdown(pending.close)
		servers = append(servers, server)
		go func() { failures <- server.Serve(listener) }()
		scheme := "http"
		if i > 0 {
			scheme = "https"
		}
		slog.Info("listening", "url", scheme+"://"+listener.Addr().String())
	}
	var serveErr error
	restarting := false
	signaled := false
	select {
	case <-restartRequests:
		restarting = true
	case <-ctx.Done():
		signaled = true
	case serveErr = <-failures:
	}
	api.CloseEventStreams()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := shutdownHTTPServers(shutdown, servers); err != nil {
		serveErr = errors.Join(serveErr, err)
	}
	// Interrupt, terminate, ErrServerClosed, and an intentional restart are
	// clean exits. A panic skips this marker; a kill or reboot never reaches it.
	if restarting || signaled || errors.Is(serveErr, http.ErrServerClosed) {
		if err := api.MarkCleanShutdown(); err != nil {
			slog.Warn("record clean shutdown", "error", err)
		}
	}
	if restarting {
		cancelMaintenance()
		<-maintenanceDone
		if err := api.Close(); err != nil {
			return err
		}
		// Deferred listener closes do not run across exec. Close descriptors first.
		for _, listener := range listeners {
			_ = listener.Close()
		}
		return macsetup.Replace()
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		return nil
	}
	return serveErr
}

type webAssets struct {
	directory string
	files     fs.FS
}
type defaultAssets struct {
	files fs.FS
	root  *os.Root
}

func (a defaultAssets) FS() fs.FS { return a.files }
func (a defaultAssets) Close() {
	if a.root != nil {
		_ = a.root.Close()
	}
}

func runtimeAssets(root string) (defaultAssets, webAssets, error) {
	defaults := defaultAssets{files: assets.Defaults()}
	web := webAssets{files: assets.Web()}
	// A standalone binary never discovers files from its current directory.
	// Unembedded go build retains the source-tree development fallback.
	if root == "" && defaults.files == nil {
		root = installationRoot()
	}
	if root != "" {
		for _, name := range []string{"config.defaults", "web"} {
			directory := filepath.Join(root, name)
			info, err := os.Stat(directory)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				defaults.Close()
				return defaultAssets{}, webAssets{}, err
			}
			if !info.IsDir() {
				defaults.Close()
				return defaultAssets{}, webAssets{}, fmt.Errorf("%s must be a directory", directory)
			}
			if name == "web" {
				web.directory = directory
				continue
			}
			opened, err := os.OpenRoot(directory)
			if err != nil {
				return defaultAssets{}, webAssets{}, err
			}
			defaults = defaultAssets{files: opened.FS(), root: opened}
		}
	}
	if defaults.files == nil {
		return defaults, web, errors.New("configuration defaults unavailable: build with go run ./cmd/build or set --root for development")
	}
	return defaults, web, nil
}

// Extracted bundles can start from any working directory. Source-tree runs
// retain the current-directory default when no adjacent installation exists.
func installationRoot() string {
	executable, err := os.Executable()
	if err != nil {
		return "."
	}
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		executable = resolved
	}
	root := filepath.Dir(filepath.Dir(executable))
	if info, err := os.Stat(filepath.Join(root, "config.defaults")); err == nil && info.IsDir() {
		return root
	}
	return "."
}

func parseSlavePort(raw string) (int, error) {
	value, err := appconfig.Number(raw)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.Trunc(value) != value || value < 0 || value > 65535 {
		return 0, errors.New("invalid WEBMUX_SLAVE_PORT")
	}
	return int(value), nil
}

func port(name string, fallback int) (int, error) {
	value := fallback
	if raw := os.Getenv(name); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			return 0, fmt.Errorf("invalid %s", name)
		}
		value = parsed
	}
	if value < 0 || value > 65535 {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return value, nil
}
