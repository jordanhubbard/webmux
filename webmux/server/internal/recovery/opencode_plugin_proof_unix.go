//go:build darwin || linux

package recovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// openCodePluginProof covers conventional startup files and discovery inputs.
// External plugin code and its dependency graph are not attested by them.
func openCodePluginProof(cwd, key string, configured []string, systemGit *openCodeGitSystemSelection, skillRoots ...string) (string, error) {
	if key == "" || !filepath.IsAbs(cwd) {
		return "", ErrOpenCodeNotDispatched
	}
	if err := verifyOpenCodeLoaderEnvironment(); err != nil {
		return "", err
	}
	if len(configured) != 0 {
		return "", errOpenCodeAutomaticPlugin
	}
	configRoot := os.Getenv("OPENCODE_CONFIG_DIR")
	if configRoot == "" {
		xdg := os.Getenv("XDG_CONFIG_HOME")
		if xdg == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			xdg = filepath.Join(home, ".config")
		}
		configRoot = filepath.Join(xdg, "opencode")
	}
	if !filepath.IsAbs(configRoot) {
		return "", ErrOpenCodeNotDispatched
	}
	systemRoot := "/etc/opencode"
	if runtime.GOOS == "darwin" {
		systemRoot = "/Library/Application Support/opencode"
	}
	digest := hmac.New(sha256.New, []byte(key))
	// Earlier receipts could authorize a launch with unattested extensions.
	_, _ = io.WriteString(digest, "webmux-opencode-startup/v19\n")
	inputs := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest), systemGit: systemGit,
		startupRoots: []string{configRoot, systemRoot}}
	// Native launch settings can change which files run during startup even
	// when all of those files are unchanged.
	for _, name := range []string{"OPENCODE_CHANNEL", "OPENCODE_TUI_CHANNEL", "OPENCODE_FLAGS"} {
		if err := inputs.addEnvironment(name, os.Getenv(name)); err != nil {
			return "", err
		}
	}
	// OpenCode 2.4.1 gives the newer name precedence even when it is empty.
	projectDisable, set := os.LookupEnv("OPENCODE_CONFIG_PROJECT_DISABLE")
	if !set {
		projectDisable = os.Getenv("OPENCODE_DISABLE_PROJECT_CONFIG")
	}
	projectDisabled := openCodeTruthy(projectDisable)
	claudeDisabled := openCodeTruthy(os.Getenv("OPENCODE_DISABLE_CLAUDE_CODE"))
	claudePrompt := !claudeDisabled && !openCodeTruthy(os.Getenv("OPENCODE_DISABLE_CLAUDE_CODE_PROMPT"))
	claudeSkills := !claudeDisabled && !openCodeTruthy(os.Getenv("OPENCODE_DISABLE_CLAUDE_CODE_SKILLS"))
	// The native server selects a separate backend service graph for simulation.
	simulation := openCodeTruthy(os.Getenv("OPENCODE_SIMULATE"))
	if err := inputs.encoder.Encode([]bool{projectDisabled, claudePrompt, claudeSkills, simulation}); err != nil {
		return "", err
	}
	// OpenCode's native HTTP client can route a model request through an
	// inherited proxy that does not appear in /api/config. Bind the transport
	// inputs without persisting endpoints, credentials, or exclusion lists.
	for _, name := range []string{
		"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy",
		"ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy",
	} {
		if err := inputs.addEnvironment(name, os.Getenv(name)); err != nil {
			return "", err
		}
	}
	// A local catalog can supply a provider endpoint alongside the project
	// configuration. Capture the bytes the backend will use for recovery.
	if catalogPath := os.Getenv("OPENCODE_MODELS_PATH"); catalogPath != "" {
		if err := inputs.addEnvironment("OPENCODE_MODELS_PATH", catalogPath); err != nil {
			return "", err
		}
		if !filepath.IsAbs(catalogPath) {
			// Resolve symlinks before cleaning a relative parent component.
			catalogPath = cwd + string(filepath.Separator) + catalogPath
		}
		resolved, err := filepath.EvalSymlinks(catalogPath)
		if err != nil {
			return "", err
		}
		var catalog bytes.Buffer
		if err := inputs.addStandaloneFile(resolved, &catalog); err != nil {
			return "", err
		}
		data := bytes.TrimLeft(catalog.Bytes(), " \t\r\n")
		if len(data) == 0 || data[0] != '{' || !json.Valid(data) {
			return "", ErrOpenCodeNotDispatched
		}
		if systemGit != nil && systemGit.capture != nil {
			// Pass the same bytes that contributed to the proof.
			systemGit.capture.ModelCatalog = catalog.Bytes()
		}
	} else {
		// OpenCode keys its cached catalog by source, even with fetching disabled.
		// Its local-file path skips that cache entirely.
		if err := inputs.addEnvironment("OPENCODE_MODELS_URL", openCodeCatalogSource()); err != nil {
			return "", err
		}
	}
	if err := inputs.addProjectIdentity(cwd); err != nil {
		return "", err
	}
	if err := inputs.addDefaultInstructions(configRoot, projectDisabled, claudePrompt); err != nil {
		return "", err
	}
	tuiRoots, err := inputs.addTUIConfiguration(configRoot, cwd)
	if err != nil {
		return "", err
	}
	if len(tuiRoots) != 0 {
		return "", errOpenCodeAutomaticPlugin
	}
	if err := inputs.addPersonalProjectOverlays(filepath.Join(configRoot, "project")); err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		account, err := user.Current()
		if err != nil || account.Username == "" || filepath.Base(account.Username) != account.Username {
			return "", ErrOpenCodeNotDispatched
		}
		const preferences = "/Library/Managed Preferences"
		const profile = "ai.opencode.managed.plist"
		for _, directory := range []string{filepath.Join(preferences, account.Username), preferences} {
			if err := inputs.addManagedPreferences(filepath.Join(directory, profile)); err != nil {
				return "", err
			}
		}
	}
	configDirs := []string{configRoot, systemRoot}
	pluginDirs := make([]string, 0, len(configDirs))
	pluginDirs = append(pluginDirs, configDirs...)
	for directory := cwd; ; directory = filepath.Dir(directory) {
		pluginRoot := filepath.Join(directory, ".opencode")
		configDirs = append(configDirs, directory, pluginRoot)
		pluginDirs = append(pluginDirs, pluginRoot)
		if filepath.Dir(directory) == directory {
			break
		}
	}
	for _, dir := range configDirs {
		for _, name := range []string{"opencode.json", "opencode.jsonc"} {
			path := filepath.Join(dir, name)
			inputs.startupFiles = append(inputs.startupFiles, path)
			if err := inputs.addConfig(path); err != nil {
				return "", err
			}
		}
	}
	if explicit := os.Getenv("OPENCODE_CONFIG"); explicit != "" {
		if !filepath.IsAbs(explicit) {
			explicit = filepath.Join(cwd, explicit)
		}
		inputs.startupFiles = append(inputs.startupFiles, explicit)
		if err := inputs.addConfig(explicit); err != nil {
			return "", err
		}
	}
	if err := inputs.addDefaultSkillTrees(configRoot, systemRoot, pluginDirs[2:], projectDisabled, claudeSkills); err != nil {
		return "", err
	}
	catalogDirs := pluginDirs
	if projectDisabled {
		catalogDirs = pluginDirs[:2]
	}
	for _, dir := range catalogDirs {
		if err := inputs.addMarkdownCatalogs(dir); err != nil {
			return "", err
		}
	}
	for _, dir := range pluginDirs {
		for _, name := range []string{"plugin", "plugins"} {
			path := filepath.Join(dir, name)
			inputs.startupFiles = append(inputs.startupFiles, path)
			if err := inputs.addTree(path, name == "plugins" && dir != systemRoot); err != nil {
				return "", err
			}
			if err := inputs.capturePluginDirectory(path); err != nil {
				return "", err
			}
		}
	}
	if err := inputs.addConfiguredSkillTrees(skillRoots, configRoot); err != nil {
		return "", err
	}
	if err := inputs.verifyNamedInputs(); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

type openCodeInputProof struct {
	digest       hash.Hash
	encoder      *json.Encoder
	entries      int
	bytes        int64
	systemGit    *openCodeGitSystemSelection
	workdir      string
	projectRoot  string
	namedInputs  []openCodeNamedInput
	startupRoots []string
	startupFiles []string
}

type openCodeNamedInput struct {
	path       string
	stat       *unix.Stat_t // nil records an absent optional input.
	fileDigest []byte
	directory  *[]fs.DirEntry
}

func (p *openCodeInputProof) observeNamedInput(path string, stat *unix.Stat_t) *openCodeNamedInput {
	p.namedInputs = append(p.namedInputs, openCodeNamedInput{path: path, stat: stat})
	return &p.namedInputs[len(p.namedInputs)-1]
}

// An individually verified input can still change while later inputs are
// collected. Check the names again before authorizing the capture as a whole.
func (p *openCodeInputProof) verifyNamedInputs() error {
	for _, input := range p.namedInputs {
		if !input.unchanged() {
			return ErrOpenCodeNotDispatched
		}
	}
	return nil
}

func (input openCodeNamedInput) unchanged() bool {
	var named unix.Stat_t
	err := unix.Lstat(input.path, &named)
	if input.stat == nil {
		return err == unix.ENOENT
	}
	if err != nil || !sameOpenCodeInputStat(*input.stat, named) {
		return false
	}
	flags := unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if input.directory != nil {
		flags |= unix.O_DIRECTORY
	} else if input.fileDigest == nil {
		return true
	}
	fd, err := unix.Open(input.path, flags, 0)
	if err != nil {
		return false
	}
	file := os.NewFile(uintptr(fd), input.path)
	defer file.Close()
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || !sameOpenCodeInputStat(named, opened) {
		return false
	}
	if input.directory != nil {
		if verifyOpenCodeDirectoryEntries(fd, input.path, *input.directory) != nil {
			return false
		}
	} else {
		digest := sha256.New()
		size, err := io.Copy(digest, io.LimitReader(file, opened.Size+1))
		if err != nil || size != opened.Size || !bytes.Equal(input.fileDigest, digest.Sum(nil)) {
			return false
		}
	}
	return unix.Lstat(input.path, &named) == nil && sameOpenCodeInputStat(opened, named)
}

func openCodeTruthy(value string) bool {
	return value == "1" || strings.EqualFold(value, "true")
}

func (p *openCodeInputProof) addConfig(path string) error {
	var text bytes.Buffer
	if _, err := p.addCapturedStartupFile(path, &text); err != nil {
		return err
	}
	return p.addConfigReferences(filepath.Dir(path), text.String(), nil)
}

// A cached OpenCode project ID can choose a directory under the global
// project's overlay root. Prove that it cannot address a different root.
func (p *openCodeInputProof) addProjectIdentity(cwd string) error {
	if os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" {
		return ErrOpenCodeNotDispatched
	}
	base, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	p.workdir, p.projectRoot = base, base
	for dir := base; ; dir = filepath.Dir(dir) {
		for _, marker := range []string{".git", ".hg"} {
			path := filepath.Join(dir, marker)
			info, err := os.Lstat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			var gitDir string
			if marker == ".git" {
				gitDir, path, err = p.openCodeGitDirectories(path, info)
				if err != nil {
					return err
				}
			} else if !info.IsDir() {
				return ErrOpenCodeNotDispatched
			}
			p.projectRoot = dir
			helper := "git"
			if marker == ".hg" {
				helper = "hg"
			}
			executable, err := p.addProjectHelper(helper)
			if err != nil {
				return err
			}
			if marker == ".git" {
				if p.systemGit != nil && p.systemGit.capture != nil {
					p.systemGit.capture.Git.Executable = executable
				}
				if err := p.addGitSystemConfig(executable.Path); err != nil {
					return err
				}
				if err := p.addGitUserConfig(); err != nil {
					return err
				}
				if err := p.addGitLocalConfig(gitDir, path); err != nil {
					return err
				}
			}
			readIdentity := p.startupInputText
			if marker == ".git" {
				readIdentity = p.gitLocalStartupText
			}
			cached, err := readIdentity(filepath.Join(path, "opencode"))
			if err != nil || !openCodeOverlayLeaf(strings.TrimSpace(cached)) {
				return ErrOpenCodeNotDispatched
			}
			return nil
		}
		if filepath.Dir(dir) == dir {
			return p.encoder.Encode(nil)
		}
	}
}

var errOpenCodeGitLocalConfig = errors.New("automatic continuation cannot verify repository-local Git configuration")
var errOpenCodeGitUserConfig = errors.New("automatic continuation cannot verify executable Git user configuration")
var errOpenCodeGitSystemConfig = errors.New("automatic continuation cannot verify Git system configuration")

var openCodeGitExternalConfig = regexp.MustCompile(`(?mi)^[\t ]*\[[\t ]*(?:filter|includeif|include)(?:[.\t "\]]|$)`)

// OpenCode's snapshot Git process reads the user's Git configuration before
// the next model request. Keep its effective search paths in the startup proof
// and leave external filter programs and included configuration for manual use.
func (p *openCodeInputProof) addGitUserConfig() error {
	override, explicit := os.LookupEnv("GIT_CONFIG_GLOBAL")
	paths := []string{override}
	if !explicit {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return errOpenCodeGitUserConfig
		}
		config := os.Getenv("XDG_CONFIG_HOME")
		if config == "" {
			config = filepath.Join(home, ".config")
		}
		paths = []string{filepath.Join(config, "git", "config"), filepath.Join(home, ".gitconfig")}
	}
	if err := p.encoder.Encode([]any{"git-user-config", explicit}); err != nil {
		return err
	}
	for _, path := range paths {
		var text string
		if path == "" || path == "/dev/null" {
			if err := p.encoder.Encode(path); err != nil {
				return err
			}
		} else {
			if !filepath.IsAbs(path) {
				return errOpenCodeGitUserConfig
			}
			var err error
			text, err = p.startupInputText(path)
			if err != nil {
				return err
			}
			if openCodeGitExternalConfig.MatchString(strings.TrimPrefix(text, "\ufeff")) {
				return errOpenCodeGitUserConfig
			}
		}
		if p.systemGit != nil && p.systemGit.capture != nil {
			p.systemGit.capture.Git.Global = append(p.systemGit.capture.Git.Global, text)
		}
	}
	return nil
}

// Bind the project's VCS helper without running it. OpenCode can invoke Git
// during project discovery even when it has a cached project ID.
func (p *openCodeInputProof) addProjectHelper(name string) (*NativeExecutable, error) {
	path, err := exec.LookPath(name)
	if err != nil || !filepath.IsAbs(path) {
		return nil, ErrOpenCodeNotDispatched
	}
	if runtime.GOOS == "darwin" && path == "/usr/bin/git" {
		// OpenCode bypasses the system Git shim and searches the selected
		// developer directory, Xcode and Command Line Tools in that order.
		dirs := []string{"/Applications/Xcode.app/Contents/Developer", "/Library/Developer/CommandLineTools"}
		if override := strings.TrimSpace(os.Getenv("DEVELOPER_DIR")); override != "" {
			dirs = []string{override}
		} else if selected, err := filepath.EvalSymlinks("/var/db/xcode_select_link"); err == nil {
			dirs = append([]string{selected}, dirs...)
		}
		path = ""
		for _, dir := range dirs {
			if filepath.IsAbs(dir) {
				candidate := filepath.Join(dir, "usr/bin/git")
				if _, err := os.Stat(candidate); err == nil && candidate != "/usr/bin/git" {
					path = candidate
					break
				}
			}
		}
		if path == "" {
			return nil, ErrOpenCodeNotDispatched
		}
	}
	identity, err := readNativeExecutable(context.Background(), path)
	if err != nil || runtime.GOOS == "darwin" && identity.Path == "/usr/bin/git" {
		return nil, ErrOpenCodeNotDispatched
	}
	// A script can source code outside the observed file on startup.
	if runtime.GOOS == "linux" {
		file, err := elf.Open(identity.Path)
		if err != nil {
			return nil, ErrOpenCodeNotDispatched
		}
		_ = file.Close()
	} else if file, err := macho.Open(identity.Path); err == nil {
		_ = file.Close()
	} else {
		fat, err := macho.OpenFat(identity.Path)
		if err != nil {
			return nil, ErrOpenCodeNotDispatched
		}
		_ = fat.Close()
	}
	return identity, p.encoder.Encode([]any{"vcs", name, path, identity})
}

// Replay uses the default path measured during the explicit launch. It never
// executes a Git command to discover which system file it should verify.
func (p *openCodeInputProof) addGitSystemConfig(git string) error {
	disabled := strings.ToLower(os.Getenv("GIT_CONFIG_NOSYSTEM"))
	switch disabled {
	case "true", "yes", "on":
		return p.encoder.Encode([]any{"git-system-config", false})
	case "", "false", "no", "off":
	default:
		value, err := strconv.Atoi(disabled)
		if err != nil {
			return errOpenCodeGitSystemConfig
		}
		if value != 0 {
			return p.encoder.Encode([]any{"git-system-config", false})
		}
	}
	path, explicit := os.LookupEnv("GIT_CONFIG_SYSTEM")
	if !explicit && p.systemGit != nil {
		if p.systemGit.observe {
			p.systemGit.path = detectOpenCodeGitSystemPath(git)
		}
		path = p.systemGit.path
		if path == "" {
			return errOpenCodeGitSystemConfig
		}
	}
	if err := p.encoder.Encode([]any{"git-system-config", true, explicit}); err != nil {
		return err
	}
	if path == "" || path == "/dev/null" {
		return p.encoder.Encode(path)
	}
	if !filepath.IsAbs(path) {
		return errOpenCodeGitSystemConfig
	}
	config, err := p.startupInputText(path)
	// A sealed filter declaration still invokes code from outside the file.
	if err != nil || openCodeGitExternalConfig.MatchString(strings.TrimPrefix(config, "\ufeff")) {
		return errOpenCodeGitSystemConfig
	}
	if p.systemGit != nil && p.systemGit.capture != nil {
		p.systemGit.capture.Git.System = config
	}
	return nil
}

// Called during an explicit launch. Older Git builds can report the source
// through config --show-origin, or in the error for an absent default file.
func detectOpenCodeGitSystemPath(git string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	probe := func(args ...string) (string, string, error) {
		cmd := exec.CommandContext(ctx, git, args...)
		cmd.Dir = "/"
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/var/empty", "GIT_CONFIG_GLOBAL=/dev/null"}
		var output, diagnostic boundedCLIOutput
		cmd.Stdout, cmd.Stderr = &output, &diagnostic
		err := cmd.Run()
		if output.exceeded || diagnostic.exceeded {
			return "", "", errOpenCodeGitSystemConfig
		}
		return output.buffer.String(), diagnostic.buffer.String(), err
	}
	valid := func(path string) bool {
		return filepath.IsAbs(path) && len(path) <= 4096 && !strings.ContainsAny(path, "\r\n\t\x00")
	}
	output, _, err := probe("--no-pager", "var", "GIT_CONFIG_SYSTEM")
	if path := strings.TrimSuffix(output, "\n"); err == nil && valid(path) {
		return path
	}
	output, diagnostic, err := probe("--no-pager", "config", "--system", "--no-includes", "--null", "--list", "--show-origin")
	if err == nil {
		first, _, _ := strings.Cut(output, "\x00")
		path, ok := strings.CutPrefix(first, "file:")
		if ok && valid(path) {
			return path
		}
	} else {
		path, ok := strings.CutPrefix(strings.TrimSuffix(diagnostic, "\n"), "fatal: unable to read config file '")
		path, missing := strings.CutSuffix(path, "': No such file or directory")
		if ok && missing && valid(path) {
			return path
		}
	}
	return ""
}

func openCodeOverlayLeaf(id string) bool {
	return id != "." && id != ".." && strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
	}) < 0
}

func (p *openCodeInputProof) openCodeGitDirectories(dotGit string, info fs.FileInfo) (string, string, error) {
	gitDir := dotGit
	if info.Mode().IsRegular() {
		pointer, err := p.gitLocalStartupText(dotGit)
		target, ok := strings.CutPrefix(strings.TrimRight(pointer, "\r\n"), "gitdir: ")
		if err != nil || !ok || target == "" || strings.ContainsAny(target, "\r\n\x00") {
			return "", "", ErrOpenCodeNotDispatched
		}
		gitDir = openCodeRelativePath(filepath.Dir(dotGit), target)
	} else if !info.IsDir() {
		return "", "", ErrOpenCodeNotDispatched
	}
	canonical, err := filepath.EvalSymlinks(gitDir)
	if err != nil || canonical != gitDir {
		return "", "", ErrOpenCodeNotDispatched
	}
	if common := os.Getenv("GIT_COMMON_DIR"); common != "" {
		if !filepath.IsAbs(common) {
			return "", "", ErrOpenCodeNotDispatched
		}
		if err := p.addEnvironment("GIT_COMMON_DIR", common); err != nil {
			return "", "", err
		}
		return gitDir, filepath.Clean(common), nil
	}
	common, err := p.gitLocalStartupText(filepath.Join(gitDir, "commondir"))
	common = strings.TrimRight(common, "\r\n")
	if err != nil || common == "" {
		return gitDir, gitDir, err
	}
	if strings.ContainsAny(common, "\r\n\x00") {
		return "", "", ErrOpenCodeNotDispatched
	}
	return gitDir, openCodeRelativePath(gitDir, common), nil
}

// Discovering a project can read both the common repository configuration and
// the configuration of the specific worktree, including in linked worktrees.
func (p *openCodeInputProof) addGitLocalConfig(gitDir, commonDir string) error {
	for _, path := range []string{filepath.Join(commonDir, "config"), filepath.Join(gitDir, "config.worktree")} {
		text, err := p.gitLocalStartupText(path)
		if err != nil || openCodeGitExternalConfig.MatchString(strings.TrimPrefix(text, "\ufeff")) {
			return errOpenCodeGitLocalConfig
		}
	}
	return nil
}

// Keep the verified bytes and parent identity with the private launch plan.
// The backend supervisor can recheck them after receiving the sealed plan.
func (p *openCodeInputProof) gitLocalStartupText(path string) (string, error) {
	if p.systemGit == nil || p.systemGit.capture == nil {
		return p.startupInputText(path)
	}
	parent := filepath.Dir(path)
	var before, after unix.Stat_t
	if err := unix.Stat(parent, &before); err != nil || before.Mode&unix.S_IFMT != unix.S_IFDIR {
		return "", errOpenCodeGitLocalConfig
	}
	var data bytes.Buffer
	present, err := p.addStandaloneFileWithPresence(path, &data)
	if err != nil {
		return "", err
	}
	if err := unix.Stat(parent, &after); err != nil || before.Dev != after.Dev || before.Ino != after.Ino {
		return "", errOpenCodeGitLocalConfig
	}
	git := &p.systemGit.capture.Git
	git.Local = append(git.Local, openCodeLocalInput{
		Path: path, Present: present, Content: data.Bytes(), ParentDevice: uint64(before.Dev), ParentInode: before.Ino,
	})
	return data.String(), nil
}

func (p *openCodeInputProof) capturesStartupPath(path string) bool {
	if runtime.GOOS != "linux" || p.systemGit == nil || p.systemGit.capture == nil {
		return false
	}
	if slices.Contains(p.startupFiles, path) {
		return true
	}
	return slices.ContainsFunc(append(slices.Clone(p.startupRoots), p.projectRoot), func(root string) bool {
		if root == "" || root == "/" {
			return false
		}
		relative, err := filepath.Rel(root, path)
		return err == nil && filepath.IsLocal(relative)
	})
}

func (p *openCodeInputProof) addCapturedStartupFile(path string, content io.Writer) (bool, error) {
	if !p.capturesStartupPath(path) {
		return p.addStandaloneFileWithPresence(path, content)
	}
	var capture bytes.Buffer
	present, err := p.addStandaloneFileWithPresence(path, &capture)
	if err != nil {
		return false, err
	}
	if content != nil {
		if _, err := content.Write(capture.Bytes()); err != nil {
			return false, err
		}
	}
	return present, p.recordStartupPath(path, present, false, false, capture.Bytes())
}

func (p *openCodeInputProof) capturePluginDirectory(path string) error {
	if !p.capturesStartupPath(path) {
		return nil
	}
	for i := len(p.namedInputs) - 1; i >= 0; i-- {
		input := p.namedInputs[i]
		if input.path != path {
			continue
		}
		if input.stat == nil {
			return p.recordStartupPath(path, false, false, false, nil)
		}
		// An executable plugin with a mutable dependency graph remains
		// manual. Pin the empty directory so later code cannot appear.
		if input.directory == nil || len(*input.directory) != 0 {
			return errOpenCodeAutomaticPlugin
		}
		return p.recordStartupPath(path, true, true, true, nil)
	}
	return ErrOpenCodeNotDispatched
}

func (p *openCodeInputProof) recordStartupPath(path string, present, directory, empty bool, content []byte) error {
	return p.recordStartupInput(path, present, directory, empty, content, nil)
}

func (p *openCodeInputProof) recordStartupInput(path string, present, directory, empty bool, content []byte, mode *uint32) error {
	var parent unix.Stat_t
	for {
		err := unix.Lstat(filepath.Dir(path), &parent)
		if err == nil && parent.Mode&unix.S_IFMT == unix.S_IFDIR {
			break
		}
		if present || !errors.Is(err, unix.ENOENT) || filepath.Dir(path) == "/" {
			return ErrOpenCodeNotDispatched
		}
		// Bind an absent ancestor when the native loader could later
		// discover a directory and all of its descendants at once.
		path = filepath.Dir(path)
		p.observeNamedInput(path, nil)
	}
	inputs := &p.systemGit.capture.StartupInputs
	for i := range *inputs {
		input := &(*inputs)[i]
		if input.Path == path {
			if input.Present != present || input.Directory != directory || input.Empty != empty || !bytes.Equal(input.Content, content) ||
				input.ExecuteMode != nil && mode != nil && *input.ExecuteMode != *mode {
				return ErrOpenCodeNotDispatched
			}
			if mode != nil {
				input.ExecuteMode = mode
			}
			return nil
		}
	}
	if len(*inputs) >= 256 {
		return ErrOpenCodeNotDispatched
	}
	*inputs = append(*inputs, openCodeLocalInput{
		Path: path, Present: present, Directory: directory, Empty: empty, Content: content, ExecuteMode: mode,
		ParentDevice: uint64(parent.Dev), ParentInode: parent.Ino,
	})
	return nil
}

func openCodeRelativePath(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

func (p *openCodeInputProof) startupInputText(path string) (string, error) {
	var text bytes.Buffer
	err := p.addStandaloneFile(path, &text)
	return text.String(), err
}

// The selected ID can change with Git origin or history, so cover every
// eligible personal overlay inside the verified root.
func (p *openCodeInputProof) addPersonalProjectOverlays(path string) error {
	observed, err := os.Lstat(path)
	if os.IsNotExist(err) {
		p.observeNamedInput(path, nil)
		if p.capturesStartupPath(path) {
			if err := p.recordStartupPath(path, false, false, false, nil); err != nil {
				return err
			}
		}
		return p.encoder.Encode([]any{path, nil})
	}
	if err != nil {
		return err
	}
	if !observed.IsDir() {
		return ErrOpenCodeNotDispatched
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	opened, err := directory.Stat()
	if err != nil || !os.SameFile(observed, opened) {
		return ErrOpenCodeNotDispatched
	}
	var before unix.Stat_t
	if err := unix.Fstat(int(directory.Fd()), &before); err != nil {
		return err
	}
	entries, err := readOpenCodeDirectoryEntries(int(directory.Fd()), path)
	if err != nil {
		return err
	}
	_ = p.encoder.Encode([]any{path, len(entries)})
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			return ErrOpenCodeNotDispatched
		}
		if !entry.IsDir() {
			continue
		}
		if err := p.addPersonalProjectOverlay(root, entry.Name()); err != nil {
			return err
		}
	}
	if err := verifyOpenCodeDirectoryEntries(int(directory.Fd()), path, entries); err != nil {
		return err
	}
	var after unix.Stat_t
	if err := unix.Lstat(path, &after); err != nil || !sameOpenCodeInputStat(before, after) {
		return ErrOpenCodeNotDispatched
	}
	p.observeNamedInput(path, &after).directory = &entries
	if p.capturesStartupPath(path) {
		return p.recordStartupPath(path, true, true, false, nil)
	}
	return nil
}

func (p *openCodeInputProof) addPersonalProjectOverlay(parent *os.Root, name string) error {
	observed, err := parent.Lstat(name)
	if err != nil || !observed.IsDir() {
		return ErrOpenCodeNotDispatched
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return ErrOpenCodeNotDispatched
	}
	defer root.Close()
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	opened, err := directory.Stat()
	if err != nil || !os.SameFile(observed, opened) {
		return ErrOpenCodeNotDispatched
	}
	fd := int(directory.Fd())
	var before unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return err
	}
	entries, err := readOpenCodeOverlayInputs(fd)
	if err != nil {
		return err
	}
	for _, file := range []string{"opencode.json", "opencode.jsonc"} {
		var text bytes.Buffer
		present, err := p.addRootedStartupFile(root, file, &text)
		if err != nil {
			return err
		}
		path := filepath.Join(root.Name(), file)
		if p.capturesStartupPath(path) {
			if err := p.recordStartupPath(path, present, false, false, text.Bytes()); err != nil {
				return err
			}
		}
		if err := p.addConfigReferences(root.Name(), text.String(), root); err != nil {
			return err
		}
	}
	for _, tree := range []string{"plugin", "plugins"} {
		if err := p.addRootedTree(root, tree, false); err != nil {
			return err
		}
		if err := p.capturePluginDirectory(filepath.Join(root.Name(), tree)); err != nil {
			return err
		}
	}
	for _, tree := range []string{"skill", "skills"} {
		if err := p.addStartupTree(filepath.Join(root.Name(), tree)); err != nil {
			return err
		}
	}
	if err := p.addMarkdownCatalogs(root.Name()); err != nil {
		return err
	}
	if current, err := readOpenCodeOverlayInputs(fd); err != nil || current != entries {
		return ErrOpenCodeNotDispatched
	}
	var after unix.Stat_t
	named, err := parent.Lstat(name)
	if err != nil || !os.SameFile(opened, named) || unix.Fstat(fd, &after) != nil ||
		!sameOpenCodeInputStat(before, after) {
		return ErrOpenCodeNotDispatched
	}
	p.observeNamedInput(root.Name(), &after)
	if p.capturesStartupPath(root.Name()) {
		return p.recordStartupPath(root.Name(), true, true, false, nil)
	}
	return nil
}

type openCodeOverlayInput struct {
	device uint64
	inode  uint64
	mode   uint32
}

// OpenCode 2.4.1 watches these directories and can reload them while the
// backend is alive. Pin the same catalog generation used by the startup proof.
func (p *openCodeInputProof) addMarkdownCatalogs(root string) error {
	for _, directory := range openCodeMarkdownCatalogDirectories {
		if err := p.addStartupTree(filepath.Join(root, directory)); err != nil {
			return err
		}
	}
	return nil
}

var openCodeMarkdownCatalogDirectories = [...]string{"agent", "agents", "mode", "modes", "command", "commands"}

func readOpenCodeOverlayInputs(fd int) ([4 + len(openCodeMarkdownCatalogDirectories)]openCodeOverlayInput, error) {
	var inputs [4 + len(openCodeMarkdownCatalogDirectories)]openCodeOverlayInput
	names := append([]string{"opencode.json", "opencode.jsonc", "plugin", "plugins"}, openCodeMarkdownCatalogDirectories[:]...)
	for i, name := range names {
		var stat unix.Stat_t
		err := unix.Fstatat(fd, name, &stat, unix.AT_SYMLINK_NOFOLLOW)
		if err != nil && err != unix.ENOENT {
			return inputs, err
		}
		inputs[i] = openCodeOverlayInput{device: uint64(stat.Dev), inode: stat.Ino, mode: uint32(stat.Mode)}
	}
	return inputs, nil
}

// A fresh directory stream avoids reusing buffered entries from the first
// read. Multiple changes can share the same filesystem timestamp.
func readOpenCodeDirectoryEntries(fd int, path string) ([]fs.DirEntry, error) {
	listFD, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(listFD), path)
	defer directory.Close()
	const maxEntries = 256
	entries, err := directory.ReadDir(maxEntries + 1)
	if err != nil && err != io.EOF || len(entries) > maxEntries {
		return nil, ErrOpenCodeNotDispatched
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}

func verifyOpenCodeDirectoryEntries(fd int, path string, before []fs.DirEntry) error {
	after, err := readOpenCodeDirectoryEntries(fd, path)
	if err != nil || !slices.EqualFunc(before, after, func(a, b fs.DirEntry) bool {
		return a.Name() == b.Name() && a.Type() == b.Type()
	}) {
		return ErrOpenCodeNotDispatched
	}
	return nil
}

func (p *openCodeInputProof) addStandaloneFile(path string, content io.Writer) error {
	_, err := p.addStandaloneFileWithPresence(path, content)
	return err
}

func (p *openCodeInputProof) addStandaloneFileWithPresence(path string, content io.Writer) (bool, error) {
	_ = p.encoder.Encode(path)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		p.observeNamedInput(path, nil)
		return false, p.encoder.Encode(nil)
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, ErrOpenCodeNotDispatched
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	defer parent.Close()
	return true, p.addFile(parent, filepath.Base(path), info, content)
}

func (p *openCodeInputProof) addRootedStartupFile(root *os.Root, name string, content io.Writer) (bool, error) {
	path := filepath.Join(root.Name(), name)
	if dir := filepath.Dir(name); dir != "." {
		parent, err := root.OpenRoot(dir)
		if os.IsNotExist(err) {
			return false, p.addAbsentStartupPath(path)
		}
		if err != nil {
			return false, err
		}
		defer parent.Close()
		root, name = parent, filepath.Base(name)
	}
	info, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return false, p.addAbsentStartupPath(path)
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, ErrOpenCodeNotDispatched
	}
	_ = p.encoder.Encode(path)
	return true, p.addFile(root, name, info, content)
}

func (p *openCodeInputProof) addAbsentStartupPath(path string) error {
	_ = p.encoder.Encode(path)
	p.observeNamedInput(path, nil)
	return p.encoder.Encode(nil)
}

func (p *openCodeInputProof) addTree(path string, discoversTUI bool) error {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if os.IsNotExist(err) {
		return p.addAbsentStartupPath(path)
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	return p.addRootedTree(parent, filepath.Base(path), discoversTUI)
}

func (p *openCodeInputProof) addRootedTree(parent *os.Root, tree string, discoversTUI bool) error {
	return p.addRootedTreeWithView(parent, tree, discoversTUI, false)
}

func (p *openCodeInputProof) addRootedTreeWithView(parent *os.Root, tree string, discoversTUI, capture bool) error {
	path := filepath.Join(parent.Name(), tree)
	info, err := parent.Lstat(tree)
	if os.IsNotExist(err) {
		return p.addAbsentStartupTree(path, capture)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrOpenCodeNotDispatched
	}
	root, err := parent.OpenRoot(tree)
	if err != nil {
		return err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return ErrOpenCodeNotDispatched
	}
	_ = p.encoder.Encode(path)
	directories := make(map[string]*openCodeTreeDirectory)
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." {
			parent := directories[filepath.Dir(name)]
			parent.entries = append(parent.entries, entry)
		}
		if entry.IsDir() {
			// A directory here can supply a TUI-only plugin that is
			// invisible to the backend's authenticated plugin inventory.
			if discoversTUI && name != "." {
				return errOpenCodeAutomaticPlugin
			}
			p.entries++
			if p.entries > 256 {
				return ErrOpenCodeNotDispatched
			}
			observed, err := entry.Info()
			if err != nil {
				return err
			}
			directories[name] = &openCodeTreeDirectory{identity: observed}
			_ = p.encoder.Encode(name)
			if capture {
				if err := p.recordStartupPath(filepath.Join(path, name), true, true, false, nil); err != nil {
					return err
				}
			}
			return p.encoder.Encode("directory")
		}
		if !entry.Type().IsRegular() {
			return ErrOpenCodeNotDispatched
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !capture {
			return p.addFile(root, name, info, nil)
		}
		var content bytes.Buffer
		if err := p.addFile(root, name, info, &content); err != nil {
			return err
		}
		mode := uint32(info.Mode().Perm() & 0111)
		return p.recordStartupInput(filepath.Join(path, name), true, false, false, content.Bytes(), &mode)
	})
	if err != nil {
		return err
	}
	// WalkDir enumerates each directory once. Verify the children it actually
	// visited, including directories with no files, before accepting the proof.
	for name, observed := range directories {
		stat, err := observed.verify(root, name)
		if err != nil {
			return err
		}
		p.observeNamedInput(filepath.Join(path, name), &stat).directory = &observed.entries
	}
	named, err := parent.Lstat(tree)
	if err != nil || !os.SameFile(info, named) {
		return ErrOpenCodeNotDispatched
	}
	return nil
}

type openCodeTreeDirectory struct {
	identity fs.FileInfo
	entries  []fs.DirEntry
}

func (directory *openCodeTreeDirectory) verify(root *os.Root, name string) (unix.Stat_t, error) {
	var before unix.Stat_t
	file, err := root.Open(name)
	if err != nil {
		return before, ErrOpenCodeNotDispatched
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(directory.identity, opened) || unix.Fstat(int(file.Fd()), &before) != nil {
		return before, ErrOpenCodeNotDispatched
	}
	if err := verifyOpenCodeDirectoryEntries(int(file.Fd()), filepath.Join(root.Name(), name), directory.entries); err != nil {
		return before, err
	}
	named, err := root.Lstat(name)
	var after unix.Stat_t
	if err != nil || !os.SameFile(opened, named) || unix.Fstat(int(file.Fd()), &after) != nil ||
		!sameOpenCodeInputStat(before, after) {
		return after, ErrOpenCodeNotDispatched
	}
	return after, nil
}

const maxOpenCodeProofBytes = 16 << 20

func (p *openCodeInputProof) addFile(root *os.Root, path string, observed fs.FileInfo, content io.Writer) error {
	p.entries++
	if p.entries > 256 {
		return ErrOpenCodeNotDispatched
	}
	_ = p.encoder.Encode(path)
	// Root.OpenFile can follow an in-root symlink even with O_NOFOLLOW.
	// Keep the parent rooted and open the leaf relative to its descriptor.
	parent, err := root.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	fd, err := unix.Openat(int(parent.Fd()), filepath.Base(path), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return &fs.PathError{Op: "openat", Path: filepath.Join(root.Name(), path), Err: err}
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(observed, current) ||
		current.Size() > maxOpenCodeProofBytes-p.bytes {
		return ErrOpenCodeNotDispatched
	}
	var before unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil || before.Size != current.Size() {
		return ErrOpenCodeNotDispatched
	}
	_ = p.encoder.Encode(current.Size())
	_ = p.encoder.Encode(current.Mode().Perm() & 0111)
	captured := sha256.New()
	writer := io.MultiWriter(p.digest, captured)
	if content != nil {
		writer = io.MultiWriter(writer, content)
	}
	n, err := io.Copy(writer, io.LimitReader(file, current.Size()+1))
	if err != nil || n != current.Size() {
		return ErrOpenCodeNotDispatched
	}
	// Re-read even when the filesystem reports identical timestamps for
	// multiple writes within the same clock tick.
	verified := sha256.New()
	size, err := io.Copy(verified, io.NewSectionReader(file, 0, current.Size()+1))
	capturedDigest := captured.Sum(nil)
	if err != nil || size != n || !bytes.Equal(capturedDigest, verified.Sum(nil)) {
		return ErrOpenCodeNotDispatched
	}
	// Bytes read through the descriptor are only a valid observation of the
	// startup namespace if the same file still occupies the discovered name.
	// A same-size in-place edit must also invalidate the capture.
	var after unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), filepath.Base(path), &after, unix.AT_SYMLINK_NOFOLLOW); err != nil ||
		!sameOpenCodeInputStat(before, after) {
		return ErrOpenCodeNotDispatched
	}
	named, err := root.Lstat(path)
	if err != nil || !named.Mode().IsRegular() || !os.SameFile(current, named) {
		return ErrOpenCodeNotDispatched
	}
	p.observeNamedInput(filepath.Join(root.Name(), path), &after).fileDigest = capturedDigest
	p.bytes += n
	return nil
}

func sameOpenCodeInputStat(before, after unix.Stat_t) bool {
	return after.Dev == before.Dev && after.Ino == before.Ino && after.Mode == before.Mode &&
		after.Size == before.Size && after.Mtim == before.Mtim && after.Ctim == before.Ctim
}
