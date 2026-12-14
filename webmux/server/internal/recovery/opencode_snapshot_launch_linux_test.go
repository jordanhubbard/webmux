package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOpenCodeSnapshotLaunchSealsTheCapturedBytes(t *testing.T) {
	const settings = "verified snapshot settings"
	file, err := openCodeSealedFile([]byte(settings))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if seals, err := unix.FcntlInt(file.Fd(), unix.F_GET_SEALS, 0); err != nil || seals != openCodeSnapshotSeals {
		t.Fatalf("unexpected seals %x: %v", seals, err)
	}
	if _, err := file.WriteAt([]byte("new"), 0); !errors.Is(err, unix.EPERM) {
		t.Fatalf("unexpected write result: %v", err)
	}
	data, err := io.ReadAll(file)
	if err != nil || string(data) != settings {
		t.Fatalf("unexpected sealed contents %q: %v", data, err)
	}
}

func TestOpenCodeSnapshotLaunchPinsVerifiedGitExecutable(t *testing.T) {
	const original = "original fixture executable"
	path := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(path, []byte(original), 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := readNativeExecutable(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := sealOpenCodeGitExecutable(identity)
	if err != nil {
		t.Fatal(err)
	}
	defer sealed.Close()
	replacement := path + ".replacement"
	if err := os.WriteFile(replacement, []byte("replacement fixture executable"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(sealed)
	if err != nil || string(data) != original {
		t.Fatalf("sealed executable changed after replacement: %q, %v", data, err)
	}
	if _, err := sealed.WriteAt([]byte("changed"), 0); !errors.Is(err, unix.EPERM) {
		t.Fatalf("sealed executable remained writable: %v", err)
	}
	if file, err := sealOpenCodeGitExecutable(identity); !errors.Is(err, errOpenCodeSnapshotIsolation) {
		if file != nil {
			file.Close()
		}
		t.Fatalf("replacement executable was admitted: %v", err)
	}
}

func TestOpenCodeLaunchRechecksSealedLocalGitSettings(t *testing.T) {
	for _, scenario := range []string{"changed bytes", "created optional settings", "replaced parent"} {
		t.Run(scenario, func(t *testing.T) {
			repository := filepath.Join(t.TempDir(), ".git")
			if err := os.Mkdir(repository, 0700); err != nil {
				t.Fatal(err)
			}
			settings, optional := filepath.Join(repository, "config"), filepath.Join(repository, "config.worktree")
			// Keep raw bytes, including comments with non-UTF-8 encodings.
			contents := []byte("[core]\n bare = false\n# fixture \xff\n")
			if err := os.WriteFile(settings, contents, 0600); err != nil {
				t.Fatal(err)
			}
			plan := &openCodeSnapshotLaunch{
				Root: t.TempDir(), Git: openCodeGitConfigFiles{
					Executable: &NativeExecutable{Path: "/usr/bin/git", SHA256: strings.Repeat("a", 64)},
					Global:     []string{""},
				},
			}
			digest := sha256.New()
			proof := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest),
				systemGit: &openCodeGitSystemSelection{capture: plan}}
			if err := proof.addGitLocalConfig(repository, repository); err != nil {
				t.Fatal(err)
			}
			sealed, err := sealOpenCodeSnapshotLaunch(plan)
			if err != nil {
				t.Fatal(err)
			}
			defer sealed.Close()
			captured, err := readOpenCodeSnapshotLaunch(sealed)
			if err != nil {
				t.Fatal(err)
			}
			if len(captured.Git.Local) != 2 {
				t.Fatalf("got %d Git launch inputs, want 2", len(captured.Git.Local))
			}
			for _, input := range captured.Git.Local {
				if !input.matchesLaunchFiles() {
					t.Fatalf("unchanged startup input was refused: %s", input.Path)
				}
			}
			var changed string
			switch scenario {
			case "changed bytes":
				if err := os.WriteFile(settings, []byte("[core]\n bare = true\n"), 0600); err != nil {
					t.Fatal(err)
				}
				changed = settings
			case "created optional settings":
				if err := os.WriteFile(optional, nil, 0600); err != nil {
					t.Fatal(err)
				}
				changed = optional
			case "replaced parent":
				if err := os.Rename(repository, repository+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(repository, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(settings, contents, 0600); err != nil {
					t.Fatal(err)
				}
				changed = settings
			}
			for _, input := range captured.Git.Local {
				if input.Path == changed && input.matchesLaunchFiles() {
					t.Fatalf("sealed launch accepted changed startup input: %s", input.Path)
				}
			}
		})
	}
}

func TestOpenCodeSupervisorRefusesChangedLocalGitInput(t *testing.T) {
	const supervisor = "WEBMUX_TEST_OPENCODE_GIT_SUPERVISOR"
	if mode := os.Getenv(supervisor); mode != "" {
		const nativeStarted = "native-backend-started"
		native := exec.Command("/bin/echo", nativeStarted)
		command, release, startup, err := protectOpenCodeLaunch(native, nil)
		if release != nil {
			defer release()
		}
		if startup != nil {
			defer startup.gate.Close()
			defer startup.close()
		}
		if mode == "changed" {
			if command != nil || !errors.Is(err, errOpenCodeStartupChanged) {
				t.Fatalf("supervisor did not refuse the replaced configuration: %v", err)
			}
			return
		}
		if err != nil || command == nil {
			t.Fatalf("supervisor refused unchanged configuration: %v", err)
		}
		if mode != "unchanged" {
			if mode == "late change" {
				settings := os.Getenv("WEBMUX_TEST_OPENCODE_GIT_SETTINGS")
				if err := os.WriteFile(settings, []byte("[core]\n bare = true\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if startup == nil {
				t.Fatal("expected startup handshake for protected local Git")
			}
			var output bytes.Buffer
			command.Stdout, command.Stderr = &output, &output
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			release()
			owner := make(chan struct{})
			if mode == "owner gone" {
				if err := startup.gate.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
					t.Fatal(err)
				}
				var stage [1]byte
				if _, err := io.ReadFull(startup.gate, stage[:]); err != nil || stage[0] != openCodeSnapshotReady {
					t.Fatalf("sandbox never finished its startup checks: %v", err)
				}
				close(owner)
			}
			prepare := startup.prepare
			startup.prepare = func() error {
				err := prepare()
				if err != nil {
					t.Logf("mount handoff: %v", err)
				}
				return err
			}
			admitted := admitOpenCodeSnapshotStartup(startup, owner, nil, nil, nil)
			err = command.Wait()
			switch mode {
			case "owner gone":
				if admitted || err == nil || strings.Contains(output.String(), nativeStarted) {
					t.Fatalf("sandbox started after its owner disappeared: %v\n%s", err, &output)
				}
			case "launch", "late change":
				if !admitted || err != nil || strings.TrimSpace(output.String()) != nativeStarted {
					t.Fatalf("sandbox could not start unchanged native command: %v\n%s", err, &output)
				}
			}
		}
		return
	}
	if _, err := os.Stat("/usr/bin/bwrap"); err != nil {
		t.Skip("Bubblewrap unavailable")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("FUSE unavailable")
	}
	path, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	git, err := readNativeExecutable(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	repository := t.TempDir()
	settings := filepath.Join(repository, "config")
	if err := os.WriteFile(settings, []byte("[core]\n bare = false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := &openCodeSnapshotLaunch{
		Root: t.TempDir(),
		Git:  openCodeGitConfigFiles{Executable: git, Global: []string{""}},
	}
	digest := sha256.New()
	proof := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest),
		systemGit: &openCodeGitSystemSelection{capture: plan}}
	if err := proof.addGitLocalConfig(repository, repository); err != nil {
		t.Fatal(err)
	}
	sealed, err := sealOpenCodeSnapshotLaunch(plan)
	if err != nil {
		t.Fatal(err)
	}
	defer sealed.Close()
	placeholder, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer placeholder.Close()
	modes := []string{"unchanged"}
	probe := exec.Command("/usr/bin/bwrap", "--unshare-user", "--unshare-pid", "--ro-bind", "/", "/", "--", "/bin/true")
	if output, err := probe.CombinedOutput(); err != nil {
		t.Logf("Bubblewrap sandbox unavailable, testing only supervisor checks: %s", output)
	} else {
		modes = append(modes, "launch", "owner gone", "late change")
	}
	modes = append(modes, "changed")
	for _, mode := range modes {
		if mode == "changed" {
			if err := os.WriteFile(settings, []byte("[core]\n bare = true\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := sealed.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		child := exec.Command(os.Args[0], "-test.run=^TestOpenCodeSupervisorRefusesChangedLocalGitInput$")
		child.Env = append(os.Environ(), supervisor+"="+mode, "WEBMUX_TEST_OPENCODE_GIT_SETTINGS="+settings)
		child.ExtraFiles = []*os.File{placeholder, placeholder, sealed}
		if output, err := child.CombinedOutput(); err != nil {
			t.Fatalf("%s supervisor result: %v\n%s", mode, err, output)
		}
	}
}

func TestOpenCodeSnapshotLaunchAcceptsProjectGitWithoutSnapshots(t *testing.T) {
	plan := &openCodeSnapshotLaunch{
		Root: t.TempDir(),
		Git: openCodeGitConfigFiles{
			Executable: &NativeExecutable{Path: "/usr/bin/git", SHA256: strings.Repeat("a", 64)},
			Global:     []string{""},
		},
	}
	file, err := sealOpenCodeSnapshotLaunch(plan)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	got, err := readOpenCodeSnapshotLaunch(file)
	if err != nil {
		t.Fatalf("read verified Git plan without snapshot repositories: %v", err)
	}
	if got.Root != plan.Root || len(got.Files) != 0 || got.Git.Executable == nil || *got.Git.Executable != *plan.Git.Executable {
		t.Fatalf("unexpected plan after reopening: %+v", got)
	}
}

func TestOpenCodeSnapshotLaunchAcceptsCatalogWithoutGit(t *testing.T) {
	const catalog = `{"fixture":{}}`
	plan := &openCodeSnapshotLaunch{Root: t.TempDir(), ModelCatalog: []byte(catalog)}
	file, err := sealOpenCodeSnapshotLaunch(plan)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	got, err := readOpenCodeSnapshotLaunch(file)
	if err != nil || string(got.ModelCatalog) != catalog || got.Git.Executable != nil {
		t.Fatal("catalog-only launch lost the verified input", err)
	}
	plan.ModelCatalog = []byte(`[]`)
	if plan.validInputs() {
		t.Fatal("an invalid model catalog was accepted")
	}
	plan.ModelCatalog = []byte(openCodeBundledCatalog)
	bundled, err := sealOpenCodeSnapshotLaunch(plan)
	if err != nil {
		t.Fatal(err)
	}
	defer bundled.Close()
	got, err = readOpenCodeSnapshotLaunch(bundled)
	if err != nil || string(got.ModelCatalog) != openCodeBundledCatalog {
		t.Fatal("bundled catalog selection was lost", err)
	}
}

func TestOpenCodeRecoveryRunsTheSealedExecutableAfterPathReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := readNativeExecutable(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := sealOpenCodeExecutable(t.Context(), identity)
	if err != nil {
		t.Fatal(err)
	}
	defer executable.Close()
	replacement := path + ".new"
	if err := os.WriteFile(replacement, []byte("#!/bin/sh\necho path-replacement\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	const argument = "--test-opencode-sealed-image"
	if output, err := cliTextContext(t.Context(), "", path, false, argument); err != nil || output != "path-replacement" {
		t.Fatalf("replacement path control: %q, %v", output, err)
	}
	if output, err := cliTextWithExecutable(t.Context(), "", path, executable, false, argument); err != nil || output != "original-executable" {
		t.Fatalf("verified executable: %q, %v", output, err)
	}
}

func TestOpenCodeSnapshotGitDirectory(t *testing.T) {
	data := t.TempDir()
	root := filepath.Join(data, "snapshot")
	original := filepath.Join(root, "project", "worktree")
	if err := os.MkdirAll(original, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(data, "linked-snapshot")
	if err := os.Symlink(original, link); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, inherited, expected string
		args                      []string
		refuse                    bool
	}{
		{name: "native", args: []string{"--git-dir", original, "write-tree"}, expected: original},
		{name: "another global option", args: []string{"--no-optional-locks", "--git-dir=" + original, "status"}, expected: original},
		{name: "relative directory", args: []string{"-C", root, "--git-dir", "project/worktree", "write-tree"}, expected: original},
		{name: "inherited directory", inherited: original, args: []string{"write-tree"}, expected: original},
		{name: "ordinary project", args: []string{"-C", data, "status"}},
		{name: "argument after subcommand", args: []string{"config", "--git-dir", original}},
		{name: "two selectors", args: []string{"--git-dir", original, "--git-dir", data, "status"}, refuse: true},
		{name: "implicit snapshot directory", args: []string{"-C", original, "status"}, refuse: true},
		{name: "symlink route", args: []string{"--git-dir", link, "status"}, refuse: true},
		{name: "missing option value", args: []string{"--git-dir"}, refuse: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("GIT_DIR", test.inherited)
			got, _, err := openCodeSnapshotGitDirectory(test.args, root)
			if test.refuse != errors.Is(err, errOpenCodeSnapshotIsolation) || !test.refuse && err != nil || got != test.expected {
				t.Fatalf("directory %q, error %v", got, err)
			}
		})
	}
}

func TestOpenCodeSnapshotGitUsesCapturedConfigForProjectDiscovery(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("native Git is required")
	}
	root := t.TempDir()
	writeConfig := func(name, value string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte("[fixture]\n source = "+value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	routes := openCodeSnapshotGitRoutes{
		Root: filepath.Join(root, "snapshots"), Git: git, GitArg0: git,
		Global: writeConfig("captured-global", "captured-global"),
		System: writeConfig("captured-system", "captured-system"),
	}
	path := filepath.Join(root, "routes.json")
	data, err := json.Marshal(routes)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "--test-opencode-snapshot-git", "config", "--includes", "--get-all", "fixture.source")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, openCodeSnapshotGitRoutesEnv + "=" + path, "GIT_CONFIG_NOSYSTEM=0",
		"GIT_CONFIG_GLOBAL=" + writeConfig("live-global", "live-global"),
		"GIT_CONFIG_SYSTEM=" + writeConfig("live-system", "live-system")}
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != "captured-system\ncaptured-global\n" {
		t.Fatalf("ordinary Git command did not use captured configuration: %q %v", output, err)
	}
}

func TestOpenCodeSnapshotProjectsConfigurationReferences(t *testing.T) {
	configRoot := t.TempDir()
	overlay := filepath.Join(configRoot, "project", "fixture")
	nested := filepath.Join(overlay, "refs")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(nested, "selection")
	secret := []byte("fixture-selection-original")
	if err := os.WriteFile(path, secret, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(overlay)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	plan := &openCodeSnapshotLaunch{}
	digest := sha256.New()
	proof := &openCodeInputProof{
		digest: digest, encoder: json.NewEncoder(digest),
		systemGit:    &openCodeGitSystemSelection{capture: plan},
		startupRoots: []string{configRoot},
	}
	t.Setenv("WEBMUX_FIXTURE_REFERENCE", "refs/selection")
	text := `{"username":"{file:{env:WEBMUX_FIXTURE_REFERENCE}}","model":"{file:refs/missing}"}`
	if err := proof.addConfigReferences(overlay, text, root); err != nil {
		t.Fatal(err)
	}
	if err := proof.verifyNamedInputs(); err != nil {
		t.Fatal(err)
	}
	files := make(map[string]openCodeStartupVerification)
	for _, record := range openCodeVerificationData(plan.StartupInputs) {
		files[record.Path] = record
		if len(record.Content) != 0 {
			t.Fatalf("verification record retained file contents: %s", record.Path)
		}
		if !record.matchesSandboxFiles() {
			t.Fatalf("verification failed for unchanged path: %s", record.Path)
		}
	}
	if files[path].SHA256 == "" || files[path].Size != len(secret) || !files[nested].Directory {
		t.Fatalf("file reference or its parent missing from capture: %+v", files)
	}
	missing := filepath.Join(nested, "missing")
	if record, ok := files[missing]; !ok || record.Present {
		t.Fatalf("optional file absence missing from capture: %+v", record)
	}
	changed := bytes.Repeat([]byte{'x'}, len(secret))
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if files[path].matchesSandboxFiles() {
		t.Fatal("verification accepted same-size substituted bytes")
	}
	if err := os.WriteFile(missing, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if files[missing].matchesSandboxFiles() {
		t.Fatal("verification accepted a formerly absent file")
	}
}

func TestOpenCodeSnapshotProjectsTUIConfiguration(t *testing.T) {
	for _, current := range []bool{false, true} {
		name := "legacy"
		if current {
			name = "current"
		}
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			modern, legacy := filepath.Join(directory, "cli.json"), filepath.Join(directory, "tui.json")
			legacyBytes := []byte(`{"plugin":["file:///fixture/ignored-legacy-plugin"]}`)
			if current {
				if err := os.WriteFile(modern, []byte(`{"plugins":["opencode.*"]}`), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				legacyBytes = []byte(`{"theme":"opencode"}`)
			}
			if err := os.WriteFile(legacy, legacyBytes, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", "")
			digest := sha256.New()
			launch := &openCodeSnapshotLaunch{Root: t.TempDir()}
			proof := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest),
				systemGit: &openCodeGitSystemSelection{capture: launch}, startupRoots: []string{directory}}
			roots, err := proof.addTUIConfiguration(directory, directory)
			if err != nil || len(roots) != 0 {
				t.Fatalf("verified viewer settings rejected: %v, %v", roots, err)
			}
			inputs := launch.StartupInputs
			if len(inputs) == 0 || inputs[0].Path != modern || inputs[0].Present != current || !inputs[0].matchesLaunchFiles() {
				t.Fatalf("incorrect modern configuration view: %+v", inputs)
			}
			if current && len(inputs) != 1 {
				t.Fatalf("legacy settings were read alongside current settings: %+v", inputs)
			}
			if !current && (len(inputs) != 2 || inputs[1].Path != legacy || !bytes.Equal(inputs[1].Content, legacyBytes)) {
				t.Fatalf("legacy settings are missing from the protected view: %+v", inputs)
			}
			if err := os.WriteFile(modern, []byte(`{"plugins":["file:///fixture/unverified"]}`), 0600); err != nil {
				t.Fatal(err)
			}
			if inputs[0].matchesLaunchFiles() {
				t.Fatal("changed viewer settings passed final verification")
			}
		})
	}
}

func TestOpenCodeSnapshotProjectsSkillAssets(t *testing.T) {
	directory := t.TempDir()
	skills := filepath.Join(directory, ".opencode", "skills")
	assets := filepath.Join(skills, "fixture")
	if err := os.MkdirAll(assets, 0700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(assets, "helper")
	original := []byte("#!/bin/sh\nprintf original")
	if err := os.WriteFile(script, original, 0700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.New()
	launch := &openCodeSnapshotLaunch{Root: directory}
	proof := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest),
		systemGit: &openCodeGitSystemSelection{capture: launch}}
	if err := proof.addStartupTree(skills); err != nil {
		t.Fatal(err)
	}
	if len(launch.StartupInputs) != 3 || !launch.StartupInputs[0].Directory || !launch.StartupInputs[1].Directory {
		t.Fatalf("skill tree was not captured: %+v", launch.StartupInputs)
	}
	file := launch.StartupInputs[2]
	node := &gitViewFile{input: file}
	if file.Path != script || !bytes.Equal(file.Content, original) || node.mode()&0111 != 0100 || !file.matchesLaunchFiles() {
		t.Fatalf("invalid executable asset view: %+v", file)
	}
	if err := os.Chmod(script, 0600); err != nil {
		t.Fatal(err)
	}
	if file.matchesLaunchFiles() {
		t.Fatal("the executable asset changed mode after capture")
	}
}

func TestOpenCodeSnapshotCapturesMarkdownCatalogs(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".opencode")
	name := filepath.Join(root, "agents", "review.md")
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("verified agent"), 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.New()
	launch := &openCodeSnapshotLaunch{}
	proof := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest),
		systemGit: &openCodeGitSystemSelection{capture: launch}}
	if err := proof.addMarkdownCatalogs(root); err != nil {
		t.Fatal(err)
	}
	inputs := make(map[string]openCodeLocalInput)
	for _, input := range launch.StartupInputs {
		inputs[input.Path] = input
	}
	agent, ok := inputs[name]
	if !ok || !agent.Present || string(agent.Content) != "verified agent" {
		t.Fatalf("captured agent: %+v", agent)
	}
	commands, ok := inputs[filepath.Join(root, "commands")]
	if !ok || commands.Present {
		t.Fatalf("missing command directory was not pinned: %+v", commands)
	}
	if err := os.WriteFile(name, []byte("modified agent"), 0600); err != nil {
		t.Fatal(err)
	}
	if agent.matchesLaunchFiles() || string(agent.Content) != "verified agent" {
		t.Fatal("a late change replaced the verified agent input")
	}
}

func TestOpenCodeSnapshotProjectsConfiguredSkillRoot(t *testing.T) {
	space := t.TempDir()
	project := filepath.Join(space, "project")
	config := filepath.Join(space, "config")
	overlay := filepath.Join(config, "project", "fixture")
	parent := filepath.Join(overlay, "custom")
	for _, dir := range []string{project, parent} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(parent, "skills")
	alias := filepath.Join(space, "alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Fatal(err)
	}
	launch := &openCodeSnapshotLaunch{Root: space}
	digest := sha256.New()
	proof := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest),
		workdir: project, projectRoot: project, startupRoots: []string{config},
		systemGit: &openCodeGitSystemSelection{capture: launch}}
	if err := proof.addConfiguredSkillTrees([]string{filepath.Join(alias, "skills")}, config); !errors.Is(err, ErrOpenCodeNotDispatched) {
		t.Fatalf("aliased source received a launch proof: %v", err)
	}
	if err := proof.addConfiguredSkillTrees([]string{space}, config); !errors.Is(err, ErrOpenCodeNotDispatched) {
		t.Fatalf("source covering the working directory received a launch proof: %v", err)
	}
	if err := proof.addConfiguredSkillTrees([]string{root}, config); err != nil {
		t.Fatal(err)
	}
	inputs := launch.StartupInputs
	if len(inputs) != 3 || inputs[0].Path != parent || !inputs[0].Directory || inputs[1].Path != overlay ||
		!inputs[1].Directory || inputs[2].Path != root || inputs[2].Present || !inputs[2].matchesLaunchFiles() {
		t.Fatalf("missing skill root did not retain its overlay path: %+v", inputs)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if inputs[2].matchesLaunchFiles() {
		t.Fatal("a skill root created during startup passed verification")
	}
}
