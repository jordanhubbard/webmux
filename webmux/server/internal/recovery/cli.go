package recovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
	"golang.org/x/term"
)

func cliOutput(binary string, args ...string) (string, error) {
	return cliOutputAt("", binary, args...)
}

func cliOutputAt(cwd, binary string, args ...string) (string, error) {
	return cliTextAt(cwd, binary, false, args...)
}

func cliHelpAt(cwd, binary string, args ...string) (string, error) {
	return cliTextAt(cwd, binary, true, args...)
}

type boundedCLIOutput struct {
	mu       sync.Mutex
	buffer   bytes.Buffer
	exceeded bool
}

func (b *boundedCLIOutput) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := (64 << 10) - b.buffer.Len()
	if len(data) > remaining {
		b.exceeded = true
	}
	_, _ = b.buffer.Write(data[:min(len(data), remaining)])
	return len(data), nil
}

func cliTextAt(cwd, binary string, includeStderr bool, args ...string) (string, error) {
	return cliTextContext(context.Background(), cwd, binary, includeStderr, args...)
}

func cliTextContext(parent context.Context, cwd, binary string, includeStderr bool, args ...string) (string, error) {
	return cliTextWithExecutable(parent, cwd, binary, nil, includeStderr, args...)
}

func cliTextWithExecutable(parent context.Context, cwd, binary string, executable *os.File, includeStderr bool, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	if err := pinOpenCodeCommand(cmd, executable); err != nil {
		return "", err
	}
	cmd.Dir = cwd
	cmd.Env = cmd.Environ()
	var output boundedCLIOutput
	cmd.Stdout = &output
	if includeStderr {
		// Several native CLIs, including OpenCode, print successful help to
		// stderr. Identity-producing commands must still read stdout alone.
		cmd.Stderr = &output
	}
	err := cmd.Run()
	if output.exceeded {
		return "", errors.New("coding CLI returned too much metadata")
	}
	return strings.TrimSpace(output.buffer.String()), err
}

func newNativeUUID() (string, error) {
	hex, err := NewInstance()
	if err != nil {
		return "", err
	}
	return hex[:8] + "-" + hex[8:12] + "-4" + hex[13:16] + "-a" + hex[17:20] + "-" + hex[20:], nil
}

// RunCLI keeps the native CLI attached directly to the same TTY. Capturing its
// stdout in a pipe would change interactive behavior and terminal capabilities.
func RunCLI(name string, args []string) error {
	binary, err := OriginalCLI(name)
	if err != nil {
		return err
	}
	return runCLI(name, args, binary)
}

func runCLI(name string, args []string, binary string) error {
	err := runNativeCLI(name, args, binary, false, nil)
	var interrupted *claudeProcessExit
	if !errors.As(err, &interrupted) {
		return err
	}
	return recoverAfterClaudeExit(interrupted)
}

func localCodexExec(args []string) bool {
	if len(args) == 0 || args[0] != "exec" {
		return false
	}
	for _, arg := range args[1:] {
		if arg == "--" {
			break
		}
		key, _, _ := strings.Cut(arg, "=")
		switch key {
		case "resume", "fork", "review", "help", "--cd", "--worktree", "--remote", "--remote-auth-token-env":
			return false
		}
		if strings.HasPrefix(key, "-C") {
			return false
		}
	}
	return true
}

func codexExecCoordinationAvailable() bool {
	access, err := coordinationclient.Load()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return coordinationclient.Request(ctx, access, "GET", "/view", nil, io.Discard) == nil
}

func runNativeCLI(name string, args []string, binary string, recovering bool, continuation *openCodeContinuation) error {
	cli := CLIName(name)
	if cli == "" {
		return errors.New("unknown coding CLI")
	}
	instance := os.Getenv("WEBMUX_RECOVERY_INSTANCE")
	recoverOpenCode := recovering && cli == "opencode"
	reviewClaude := recovering && cli == "claude"
	var claudeReviewID string
	if reviewClaude && len(args) > 0 {
		claudeReviewID, _ = strings.CutPrefix(args[0], "/resume ")
		if claudeReviewID != "" && !ValidNativeID("claude", claudeReviewID) {
			return errors.New("Claude recovery requires a valid original conversation")
		}
	}
	bypass := instance == "" || os.Getenv("WEBMUX_RECOVERY_NATIVE_PARENT") == instance
	command := commandOnly(cli, args)
	if continuation != nil && (!recoverOpenCode || command) {
		return errors.New("invalid OpenCode task continuation")
	}
	if continuation != nil {
		if err := verifyOpenCodeLoaderEnvironment(); err != nil {
			return err
		}
	}
	if command {
		return executeCLI(cli, binary, args)
	}
	if bypass && !recoverOpenCode && claudeReviewID == "" {
		return executeCLI(cli, binary, claudeLaunchArgs(args, nil, reviewClaude))
	}
	// Other products also install an executable named agent. Never inject
	// Cursor's selectors into an unrelated CLI, even when its flags overlap.
	if cli == "cursor" && !isCursorCLI(binary) {
		return executeCLI(cli, binary, args)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	var executable *os.File
	var closeExecutable func()
	if continuation != nil {
		executable, closeExecutable, err = prepareOpenCodeExecutable(context.Background(), continuation.activity.Configuration.Executable)
		if err != nil {
			return err
		}
		defer closeExecutable()
	}
	version, versionErr := cliTextWithExecutable(context.Background(), "", binary, executable, false, "--version")
	if versionErr != nil {
		version = "unknown"
	}
	restoreOpenCodeV2 := recoverOpenCode && version == openCodeV2Version
	if continuation != nil && !restoreOpenCodeV2 {
		return errors.New("the original OpenCode continuation version is unavailable")
	}
	if bypass && !restoreOpenCodeV2 && claudeReviewID == "" {
		return executeCLI(cli, binary, args)
	}
	id := SelectedNativeID(cli, args)
	launchArgs := append([]string(nil), args...)
	if id == "" && cli == "claude" && claudeReviewID == "" && !hasSessionSelection(cli, args) {
		help, err := cliHelpAt(cwd, binary, "--help")
		if err == nil && strings.Contains(help, "--session-id") {
			id, err = newNativeUUID()
			if err == nil {
				launchArgs = append([]string{"--session-id", id}, launchArgs...)
			}
		}
	}
	if id == "" && cli == "cursor" && !hasSessionSelection(cli, args) {
		created, err := cliOutput(binary, "create-chat")
		if err == nil && ValidNativeID(cli, created) {
			id = created
			launchArgs = append([]string{"--resume", id}, launchArgs...)
		}
	}
	if id == "" && cli == "opencode" && !strings.HasPrefix(version, "opencode v2.") && !hasSessionSelection(cli, args) {
		if created, err := createOpenCodeSession(binary, cwd); err == nil {
			id = created
			launchArgs = append([]string{"--session", id}, launchArgs...)
		}
	}
	event := Event{Kind: "cli", Helper: os.Getenv("WEBMUX_RECOVERY_HELPER"), Platform: runtime.GOOS, Instance: os.Getenv("WEBMUX_RECOVERY_INSTANCE"), Cwd: cwd, CLI: cli, Version: version, SessionID: id, Argv: safeArgv(append([]string{name}, args...))}
	if cli == "codex" && id != "" {
		event.StateFile = codexStateFile(id, cwd, "")
	}
	event.Configuration = captureNativeInvocationConfiguration(cli, event.Argv)
	if executable != nil {
		event.Configuration.Version = 2
		event.Configuration.Executable = continuation.activity.Configuration.Executable
	} else {
		bindNativeExecutable(event.Configuration, binary)
	}
	event.NativeEvidence = "unavailable"
	if id != "" {
		event.NativeEvidence = "launch-selector"
	}
	var observations <-chan claudeSessionObservation
	var claudeHookTranscript string
	var observer *claudeObserver
	if cli == "claude" {
		observer = newClaudeObserver(version, args)
		if observer != nil {
			defer observer.close()
			observations = observer.observations
			if claudeTaskHooksSupported(runtime.GOOS, runtime.GOARCH, version) {
				hostSession, key := os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY")
				policyArgv := event.Argv
				var launchedSettings string
				release, _, _ := strings.Cut(version, " ")
				if launchTransport := readClaudeTransportInputs(os.LookupEnv); release == claudeTaskObservationVersion && launchTransport.canAttest() {
					launchedSettings = readClaudeSettingsInputs(cwd, policyArgv).digest
					observer.attestTransport = func(observation claudeSessionObservation, witness string) string {
						return launchTransport.attest(key, hostSession, observer.token, witness, observation)
					}
				}
				observer.recordTurn = func(observation claudeSessionObservation) bool {
					if observation.Event == "UserPromptSubmit" && observation.transportProof != "" && launchedSettings != "" &&
						launchedSettings == readClaudeSettingsInputs(cwd, policyArgv).digest {
						observation.settingsProof = claudeSettingsProof(key, hostSession, observation.SessionID,
							observation.PromptID, launchedSettings)
					}
					return recordClaudeTurn(hostSession, key, instance, cwd, observation)
				}
			}
		}
	}
	if claudeReviewID != "" && (observer == nil || !claudeReviewCommandSupported(runtime.GOOS, runtime.GOARCH, version)) {
		return errors.New("WebMux could not verify this Claude recovery launch")
	}
	launchArgs = claudeLaunchArgs(launchArgs, observer, reviewClaude)
	priorWorkerInstance, hadWorkerInstance := os.LookupEnv(coordinationclient.WorkerInstanceEnv)
	_ = os.Unsetenv(coordinationclient.WorkerInstanceEnv)
	defer func() {
		if hadWorkerInstance {
			_ = os.Setenv(coordinationclient.WorkerInstanceEnv, priorWorkerInstance)
		} else {
			_ = os.Unsetenv(coordinationclient.WorkerInstanceEnv)
		}
	}()
	var workSource *cliWorkSource
	if _, accessErr := coordinationclient.Load(); accessErr == nil {
		workSource, _ = prepareCLIWorkSource(event)
		defer workSource.close()
		if workSource != nil {
			_ = os.Setenv(coordinationclient.WorkerInstanceEnv, workSource.info.Instance)
		}
	}
	// The path is an invocation-scoped adapter credential, never key bytes.
	// Restore any caller environment when this wrapper returns.
	priorBinding, hadBinding := os.LookupEnv(workerbinding.FileEnv)
	_ = os.Unsetenv(workerbinding.FileEnv)
	defer func() {
		if hadBinding {
			_ = os.Setenv(workerbinding.FileEnv, priorBinding)
		} else {
			_ = os.Unsetenv(workerbinding.FileEnv)
		}
	}()
	if workSource != nil && workSource.bindingFile != "" {
		_ = os.Setenv(workerbinding.FileEnv, workSource.bindingFile)
	}
	var codexNativeLaunches <-chan coordinationclient.CodexViewerSelection
	helper, _ := os.Executable()
	if cli == "codex" && version == "codex-cli "+workerbinding.CodexVersion {
		event.Coordination = "mcp-shared-launch-unavailable"
		if localCodexExec(args) {
			event.Coordination = "mcp-interface-unavailable"
			if workSource.availableForBinding() == nil && codexExecCoordinationAvailable() {
				// A one-shot worker uses its own scoped stdio registration.
				// It cannot attest ownership of a shared viewer's conversation.
				workSource.disableBinding()
				_ = os.Unsetenv(workerbinding.FileEnv)
				launchArgs, event.Coordination = coordinationclient.NativeLaunch(cli, version, helper, launchArgs)
			}
		} else if workSource != nil && workSource.bindingPublic != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
			prepared, prepareErr := coordinationclient.PrepareSharedCodexLaunch(ctx, binary, cwd, helper, workSource.bindingPublic, launchArgs, workSource.availableForBinding)
			cancel()
			if prepared.Close != nil {
				defer prepared.Close()
			}
			launchArgs, event.Coordination = prepared.Args, prepared.Status
			if prepareErr != nil {
				return prepareErr
			}
			codexNativeLaunches = prepared.Native
			workSource.setBindingServer(prepared.Server)
		}
	} else {
		launchArgs, event.Coordination = coordinationclient.NativeLaunch(cli, version, helper, launchArgs)
	}
	if cli == "codex" && codexNativeLaunches == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		observed := coordinationclient.ObserveSharedCodexLaunch(ctx, binary, cwd, version, launchArgs)
		cancel()
		launchArgs, codexNativeLaunches = observed.Args, observed.Native
		if observed.Close != nil {
			defer observed.Close()
		}
	}
	if event.Coordination != "mcp-configured" && event.Coordination != "mcp-shared-configured" {
		workSource.disableBinding()
		_ = os.Unsetenv(workerbinding.FileEnv)
	}
	var pi *piObserver
	// Baseline terminals need no provider or extension. Attach the native Pi
	// observer only while this invocation has coordinator credentials.
	if cli == "pi" && workSource != nil {
		pi = newPiObserver(version, args)
		if pi != nil {
			defer pi.close()
			launchArgs = append([]string{"--extension", pi.extension}, launchArgs...)
		}
	}
	var openCode *openCodeObserver
	var openCodeStateFile string
	var protectedLaunch *openCodeSnapshotLaunch
	openCodeCoordination := cli == "opencode" && workSource != nil && openCodeCoordinatorReady()
	if restoreOpenCodeV2 && (!openCodeObserverEligible(version, launchArgs) || id == "" || openCodeV2Store(event.Configuration) == "") {
		return errors.New("the exact OpenCode recovery settings changed before launch")
	}
	if openCodeCoordination || restoreOpenCodeV2 {
		key := os.Getenv("WEBMUX_RECOVERY_KEY")
		if restoreOpenCodeV2 {
			if err := recoverOpenCodeGitTransactions(cwd, key); err != nil {
				return err
			}
		}
		var startupProof string
		systemGit := &openCodeGitSystemSelection{observe: continuation == nil}
		if continuation != nil {
			continuation.catalog, err = readOpenCodeStartupCatalog(context.Background(), continuation.activity)
			if err != nil {
				return fmt.Errorf("OpenCode continuation needs manual review: the cached model catalog could not be verified: %w", err)
			}
			protectedLaunch = &openCodeSnapshotLaunch{
				Root: filepath.Dir(continuation.activity.NativeStateFile), ModelCatalog: continuation.catalog,
			}
			continuation.store, err = verifyOpenCodeStartupProof(cwd, key, continuation.activity.Configuration, protectedLaunch, continuation.catalog)
			if err != nil {
				return err
			}
			systemGit.path = continuation.activity.Configuration.OpenCodeGitSystemPath
		}
		if version == openCodeV2Version && openCodeObserverEligible(version, launchArgs) && event.Configuration.ManualReason == "" {
			startupProof, _ = openCodePluginProof(cwd, key, nil, systemGit)
			systemGit.observe = false
		}
		backendEnv := cliProcessEnvironment(cli, os.Environ(), instance)
		var backendLaunch *openCodeBackendLaunch
		if continuation != nil {
			backendLaunch = &openCodeBackendLaunch{executable: executable}
			continuation.snapshots = make(map[string]openCodeSnapshotFiles)
			if err := openCodeAutomaticStartup(context.Background(), continuation.activity, continuation.snapshots); err != nil {
				return err
			}
			// Every automatic Linux replacement needs the startup connection
			// gate, including projects with no Git or snapshot inputs.
			if runtime.GOOS == "linux" {
				protectedLaunch.Files = continuation.snapshots
				protectedLaunch.GateStartupConnect = true
				if key != "" && len(protectedLaunch.Git.Local) != 0 {
					protectedLaunch.Git.ConfigWriteKey = workSourceMAC(key, "open-code-git-config/v1")
				}
				backendLaunch.snapshots = protectedLaunch
			}
			if runtime.GOOS == "darwin" && len(protectedLaunch.ModelCatalog) > 0 {
				path, closeMount, err := mountOpenCodeCatalog(protectedLaunch.ModelCatalog)
				if err != nil {
					return err
				}
				defer closeMount()
				backendEnv = append(backendEnv, "OPENCODE_MODELS_PATH="+path)
			}
			// Automatic continuation verifies the cached, bundled or local
			// catalog the replacement loads. A background download must not
			// change those routes between verification and the native wake.
			backendEnv = append(backendEnv, "OPENCODE_DISABLE_MODELS_FETCH=true")
			if continuation.store != currentOpenCodeStoreIdentity(openCodeV2Store(continuation.activity.Configuration)) {
				return errOpenCodeStartupChanged
			}
		}
		openCode, launchArgs, err = newOpenCodeObserver(binary, version, cwd, launchArgs, backendEnv, restoreOpenCodeV2, backendLaunch)
		if err != nil {
			return err
		}
		if openCode != nil {
			defer openCode.close()
			event.SessionID, event.NativeEvidence = openCode.session, "native-api"
			if version == openCodeV2Version {
				openCodeStateFile = openCodeV2Store(event.Configuration)
				store := currentOpenCodeStoreIdentity(openCodeStateFile)
				if continuation != nil && store != continuation.store {
					return errOpenCodeStartupChanged
				}
				if openCodeStateFile != "" {
					event.ExecutionBoot = currentExecutionBoot()
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					activity := Activity{
						CLIVersion: version, Cwd: cwd, NativeSessionID: openCode.session,
						NativeStateFile: openCodeStateFile, Configuration: event.Configuration,
					}
					var catalog []byte
					var catalogErr error
					if startupProof != "" {
						if continuation == nil {
							catalog, catalogErr = readOpenCodeStartupCatalog(ctx, activity)
						} else {
							catalog = continuation.catalog
						}
					}
					var startup openCodeStartupPaths
					event.Configuration.OpenCodeProfile, _ = openCode.profile(ctx, key, "", activity, &startup)
					if catalogErr == nil && len(catalog) != 0 && continuation == nil {
						after, err := readOpenCodeStartupCatalog(ctx, activity)
						if err != nil || !bytes.Equal(catalog, after) {
							catalogErr = errOpenCodeStoreUnavailable
						}
					}
					if catalogErr != nil {
						startupProof = ""
					}
					if startupProof != "" && event.Configuration.OpenCodeProfile != "" {
						if current, err := openCodePluginProof(cwd, key, nil, systemGit); err == nil && hmac.Equal([]byte(startupProof), []byte(current)) {
							proof := current
							if len(startup.plugins) != 0 || len(startup.skills) != 0 {
								proof, _ = openCodePluginProof(cwd, key, startup.plugins, systemGit, startup.skills...)
							}
							if store == currentOpenCodeStoreIdentity(openCodeStateFile) {
								proof = bindOpenCodeStoreProof(key, proof, catalog, store)
							} else {
								proof = ""
							}
							if proof != "" {
								event.Configuration.OpenCodePluginProof = proof
								event.Configuration.OpenCodePluginRoots = startup.plugins
								event.Configuration.OpenCodeSkillRoots = startup.skills
								event.Configuration.OpenCodeGitSystemPath = systemGit.path
							}
						}
					}
					cancel()
				}
				if openCodeStateFile == "" && event.Configuration.ManualReason == "" {
					event.Configuration.ManualReason = "The original OpenCode database could not be verified. Restore the conversation manually."
				}
			} else if event.Configuration.ManualReason == "" {
				event.Configuration.ManualReason = "This OpenCode version requires opening the original conversation in OpenCode."
			}
		}
	}
	if restoreOpenCodeV2 && openCode == nil {
		return errors.New("the private OpenCode backend is unavailable for exact recovery")
	}
	continueOpenCode := func() error {
		if openCode == nil || !restoreOpenCodeV2 || openCodeStateFile == "" {
			return errors.New("the original OpenCode recovery backend is unavailable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err := openCode.continueInterruptedTask(ctx, continuation)
		cancel()
		if err != nil {
			return fmt.Errorf("OpenCode continuation needs manual review: %w", err)
		}
		if err := continuation.confirm(); err != nil {
			// Delivery was acknowledged. A receipt write failure must never
			// rearm automatic recovery or invite duplicate input.
			fmt.Fprintln(os.Stderr, "\r\n[WebMux] Could not record OpenCode recovery acknowledgement:", err)
		}
		return nil
	}
	protectViewer := continuation != nil && runtime.GOOS == "linux"
	if continuation != nil && !protectViewer {
		if err := continueOpenCode(); err != nil {
			return err
		}
	}
	if continuation != nil && runtime.GOOS == "darwin" {
		// The mounted executable starts on its own volume. The stock viewer
		// takes the original project as a positional directory argument.
		launchArgs = append(launchArgs, cwd)
	}
	cmd := exec.Command(binary, launchArgs...)
	if !protectViewer {
		if err := pinOpenCodeCommand(cmd, executable); err != nil {
			return err
		}
	}
	cmd.Dir = cwd
	// Commands launched by a coding CLI do not own its terminal's foreground
	// recovery identity. A new provider's distinct instance remains independent.
	cmd.Env = cliProcessEnvironment(cli, cmd.Environ(), instance)
	if openCode != nil {
		cmd.Env = openCodePrivateEnvironment(cmd.Env, openCode.password)
	}
	var codexSelection *codexSelectionObserver
	var codexSelections <-chan codexSelectionObservation
	if cli == "codex" && codexNativeLaunches == nil {
		codexSelection = newCodexSelectionObserver(binary, cwd, args)
		if codexSelection != nil {
			defer codexSelection.close()
			codexSelections = codexSelection.observations
		}
	}
	helper, _ := os.Executable()
	launchArgs, event.Coordination = coordinationclient.NativeLaunch(cli, version, helper, launchArgs)
	var browserSource *cliBrowserSource
	if codexSelection != nil {
		var prefix []string
		browserSource, prefix = prepareCLIBrowserSource(event, helper, args)
		defer browserSource.close()
		launchArgs = append(prefix, launchArgs...)
	}
	cmd := exec.Command(binary, launchArgs...)
	cmd.Dir = cwd
	// Commands launched by a coding CLI do not own its terminal's foreground
	// recovery identity. A new provider's distinct instance remains independent.
	cmd.Env = cliProcessEnvironment(cli, cmd.Environ(), instance)
	if codexSelection != nil {
		codexSelection.attach(cmd)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	var completed <-chan error
	if protectViewer {
		viewer, exited, closeViewer, err := startVerifiedOpenCodeViewer(cmd, executable, protectedLaunch, continueOpenCode)
		if err != nil {
			return err
		}
		defer closeViewer()
		cmd, completed = viewer, exited
	} else if err := cmd.Start(); err != nil {
		return err
	}
	if observer != nil && observer.pin != nil {
		observer.pin(cmd.Process.Pid)
	}
	workSource.setPiObserver(pi, cmd.Process.Pid)
	if openCodeCoordination {
		workSource.setOpenCodeObserver(openCode)
	}
	workSource.activate()
	if codexSelection != nil {
		codexSelection.start(cmd.Process.Pid)
	}
	var latestCodexSelection codexSelectionObservation
	var observeCodex func(string) (string, string)
	if cli == "codex" && codexSelection == nil && codexNativeLaunches == nil {
		// Pin the launched process before Wait can release its OS handle. A
		// later process reusing this PID must never own this conversation.
		var closer io.Closer
		observeCodex, closer = newCodexProcessObserver(cmd.Process.Pid)
		if closer != nil {
			defer closer.Close()
		}
	}
	if completed == nil {
		exited := make(chan error, 1)
		go func() {
			err := cmd.Wait()
			workSource.close()
			exited <- err
		}()
		completed = exited
	}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, cliSignals()...)
	defer signal.Stop(signals)
	var codexProcessBoot *ExecutionBoot
	if runtime.GOOS == "windows" && observeCodex != nil {
		codexProcessBoot = currentExecutionBoot()
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	codexBindingPolls := 8
	var latestViewer coordinationclient.CodexViewerSelection
	var viewerBoot *ExecutionBoot
	if codexNativeLaunches != nil {
		viewerBoot = currentExecutionBoot()
	}
	observeNativeLaunch := func(viewer coordinationclient.CodexViewerSelection) {
		if latestViewer.ThreadID != viewer.ThreadID ||
			latestViewer.Disconnected != viewer.Disconnected {
			codexBindingPolls = 8
			ticker.Reset(500 * time.Millisecond)
		}
		latestViewer = viewer
		event.NativeEvidence = "unavailable"
		event.ExecutionBoot = nil
		if ValidNativeID("codex", viewer.ThreadID) {
			file := codexStateFile(viewer.ThreadID, cwd, viewer.Path)
			if file != "" {
				event.SessionID, event.StateFile, event.NativeEvidence = viewer.ThreadID, file, "native-selection"
				event.ExecutionBoot = viewerBoot
			}
		}
	}
	const claudeReviewTimeout = 30 * time.Second
	var claudeReviewTimer *time.Timer
	var claudeReviewDeadline <-chan time.Time
	claudeStartupObserved := false
	interactiveClaudeReview := claudeReviewID != "" && term.IsTerminal(int(os.Stdin.Fd()))
	if claudeReviewID != "" {
		startupTimeout := claudeReviewTimeout
		if interactiveClaudeReview {
			// The native CLI may need the user to respond to directory trust
			// before its authenticated startup hook can run.
			startupTimeout = 2 * time.Minute
			_, _ = io.WriteString(os.Stdout, "\r\n[WebMux] Respond to any Claude startup prompts to reopen the saved conversation.\r\n")
		}
		claudeReviewTimer = time.NewTimer(startupTimeout)
		defer claudeReviewTimer.Stop()
		claudeReviewDeadline = claudeReviewTimer.C
	}
	emit := func() {
		// Retain the interrupted conversation until the exact restoration is
		// confirmed. In particular, do not publish the transient startup.
		if claudeReviewDeadline != nil {
			return
		}
		if workSource != nil {
			workSource.update(event)
		}
		// Keep the OpenCode store binding in the recovery record. Unlike a
		// polled journal path, this binding does not change the polling cadence.
		record := event
		if openCodeStateFile != "" {
			record.StateFile = openCodeStateFile
			if record.NativeEvidence != "native-api" {
				record.ExecutionBoot = nil
			}
		}
		_ = Emit(record, os.Stdout)
	}
	emit()
	if observer != nil {
		observer.start(cmd.Process.Pid)
	}
	observeClaude := func(observation claudeSessionObservation) {
		if claudeReviewDeadline != nil {
			if !observation.confirmsReview(claudeReviewID, cwd) {
				if interactiveClaudeReview && !claudeStartupObserved && observation.Event == "SessionStart" &&
					observation.Source == "startup" && observation.valid() && sameDirectory(observation.Cwd, cwd) {
					claudeStartupObserved = true
					claudeReviewTimer.Reset(claudeReviewTimeout)
				}
				return
			}
			claudeReviewTimer.Stop()
			claudeReviewDeadline = nil
		}
		if observeClaudeSession(&event, observation, cwd, claudeReviewID) {
			claudeHookTranscript = observation.Transcript
		}
	}
	for {
		select {
		case <-claudeReviewDeadline:
			_ = cmd.Process.Kill()
			<-completed
			if interactiveClaudeReview && !claudeStartupObserved {
				return errors.New("Claude did not finish starting. Respond to its startup prompts when retrying recovery.")
			}
			return errors.New("Claude did not reopen the original conversation. Open it in Claude to recover manually.")
		case err := <-completed:
			if protectViewer {
				workSource.close()
			}
			// Native hooks can finish just before the CLI exits. Preserve any
			// already authenticated observations queued before completion.
			for {
				select {
				case nativeID := <-codexNativeLaunches:
					observeNativeLaunch(nativeID)
				case selection := <-codexSelections:
					observeCodexSelection(&event, selection, cwd)
				case observation := <-observations:
					observeClaude(observation)
				default:
					if claudeReviewDeadline != nil {
						return errors.Join(errors.New("Claude exited before confirming the original conversation"), err)
					}
					emit()
					if runtime.GOOS == "windows" && !recovering && cli == "claude" &&
						event.NativeEvidence == "native-hook" && term.IsTerminal(int(os.Stdin.Fd())) {
						return &claudeProcessExit{event: event, cause: err}
					}
					_ = Emit(Event{Kind: "complete", Instance: event.Instance, Cwd: cwd}, os.Stdout)
					return err
				}
			}
		case nativeID := <-codexNativeLaunches:
			observeNativeLaunch(nativeID)
			emit()
		case sig := <-signals:
			// The terminal sends Ctrl-C to the complete foreground process group.
			// Forwarding it again turns a single interrupt into a double interrupt.
			if sig != os.Interrupt || !term.IsTerminal(int(os.Stdin.Fd())) {
				_ = cmd.Process.Signal(sig)
			}
		case selection := <-codexSelections:
			latestCodexSelection = selection
			observeCodexSelection(&event, selection, cwd)
			emit()
		case observation := <-observations:
			observeClaude(observation)
			emit()
		case <-ticker.C:
			if openCode != nil {
				// The initial native conversation is only a routing hint here. Review
				// authority always requires WorkSource's fresh authenticated API read;
				// do not poll the private server twice on every shell metadata tick.
				event.NativeEvidence = "native-api"
				select {
				case <-openCode.done:
					event.NativeEvidence = "unavailable"
				default:
				}
			}

			if pi != nil {
				status, err := pi.read(cmd.Process.Pid)
				if err == nil && sameDirectory(status.Directory, cwd) {
					event.SessionID, event.NativeEvidence = status.Session, "native-hook"
					event.StateFile = piObservedStateFile(status, cwd)
				} else {
					event.NativeEvidence, event.StateFile = "unavailable", ""
				}
			}
			if cli == "claude" && event.SessionID != "" {
				if event.NativeEvidence == "native-hook" {
					event.StateFile = claudeObservedStateFile(event.SessionID, cwd, claudeHookTranscript)
				} else {
					event.StateFile = claudeStateFile(event.SessionID, cwd)
				}
			}
			if cli == "cursor" {
				currentID, currentFile := cursorSessionForProcess(cmd.Process.Pid, cwd)
				observeProcessState(&event, currentID, currentFile)
				if event.NativeEvidence != "process-state" && event.SessionID != "" {
					event.StateFile = cursorStateFile(event.SessionID, cwd)
				}
			}
			if cli == "codex" && codexSelection != nil {
				observeCodexSelection(&event, latestCodexSelection, cwd)
			}
			if codexNativeLaunches != nil {
				observeNativeLaunch(latestViewer)
			}
			if observeCodex != nil {
				currentID, currentFile := observeCodex(cwd)
				observeProcessState(&event, currentID, currentFile)
				event.codexWriter = nil
				if event.NativeEvidence == "process-state" {
					event.ExecutionBoot = codexProcessBoot
					event.codexWriter = observeCodexWriter(cmd.Process.Pid, currentFile)
				}
			}
			// Keep the fast polls briefly while the verified selection or
			// the original exact resume is waiting for its journal.
			bindingCodex := cli == "codex" && codexSelection == nil &&
				(event.NativeEvidence == "launch-selector" || latestViewer.ThreadID != "" && event.NativeEvidence == "unavailable")
			if bindingCodex && codexBindingPolls > 0 {
				codexBindingPolls--
			} else if event.StateFile != "" || latestViewer.ThreadID != "" {
				ticker.Reset(5 * time.Second)
			}
			emit()
		}
	}
}

// A CLI can autostart its native shared daemon even when explicit owner flags
// bypass PrepareSharedCodexLaunch. Keep recovery and coordination authority in
// this wrapper; the bridge supplies grants to individual MCP registrations.
func cliProcessEnvironment(cli string, environment []string, instance string) []string {
	if cli == "codex" {
		return coordinationclient.CodexProcessEnvironment(environment)
	}
	if instance != "" {
		return append(environment, "WEBMUX_RECOVERY_NATIVE_PARENT="+instance)
	}
	return environment
}

func executeCLI(cli, binary string, args []string) error {
	cmd := exec.Command(binary, args...)
	cmd.Env = cliProcessEnvironment(cli, cmd.Environ(), "")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func hasContinue(args []string) bool {
	for _, arg := range args {
		if arg == "--continue" || arg == "--last" || arg == "-c" {
			return true
		}
	}
	return false
}

func hasSessionSelection(cli string, args []string) bool {
	if hasContinue(args) {
		return true
	}
	for _, arg := range args {
		key, _, _ := strings.Cut(arg, "=")
		if cli == "cursor" && (key == "ls" || key == "resume" || key == "--worktree" || key == "-w" || key == "--workspace") || cli == "claude" && (key == "--from-pr" || key == "--teleport" || key == "--cloud" || key == "--environment" || key == "--fork-session" || key == "--worktree" || key == "-w" || key == "--desktop" || key == "--bg" || key == "--background") || cli == "opencode" && (key == "--fork" || key == "pr") {
			return true
		}
		if key == "--resume" || key == "--session" || key == "--session-id" || cli == "claude" && key == "-r" || cli == "opencode" && key == "-s" {
			return true
		}
	}
	return false
}

func isCursorCLI(binary string) bool {
	return isCursorCLIContext(context.Background(), binary)
}

func isCursorCLIContext(ctx context.Context, binary string) bool {
	help, err := cliTextContext(ctx, "", binary, true, "--help")
	return err == nil && strings.Contains(help, "Start the Cursor Agent") && strings.Contains(help, "create-chat") && strings.Contains(help, "--resume")
}

// Prefer the unambiguous alias, but support installations that expose only
// agent after verifying its native help. A shared basename is not identity.
func cursorCLI() (string, string, error) {
	return cursorCLIContext(context.Background())
}

func cursorCLIContext(ctx context.Context) (string, string, error) {
	for _, name := range []string{"cursor-agent", "agent"} {
		if binary, err := OriginalCLI(name); err == nil && isCursorCLIContext(ctx, binary) {
			return name, binary, nil
		}
	}
	return "", "", errors.New("a supported Cursor Agent is unavailable on this execution host")
}
