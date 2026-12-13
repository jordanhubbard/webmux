//go:build darwin || linux

package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

var openCodeEnvironmentReference = regexp.MustCompile(`\{env:[^}]+\}`)
var openCodeFileReference = regexp.MustCompile(`\{file:[^}]+\}`)

// OpenCode's macOS managed settings can affect plugin admission before the
// ordinary configuration is loaded. Convert the same bytes that were hashed.
func (p *openCodeInputProof) addManagedPreferences(path string) error {
	var plist bytes.Buffer
	present, err := p.addStandaloneFileWithPresence(path, &plist)
	if err != nil || !present {
		return err
	}
	// The native reader runs plutil by name, including for an empty plist.
	if converter, err := exec.LookPath("plutil"); err != nil || converter != "/usr/bin/plutil" {
		return ErrOpenCodeNotDispatched
	}
	if plist.Len() == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
	cmd.Stdin = &plist
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(stdout, maxOpenCodeProofBytes+1))
	if err != nil || len(data) > maxOpenCodeProofBytes {
		cancel()
		_ = cmd.Wait()
		return ErrOpenCodeNotDispatched
	}
	if err := cmd.Wait(); err != nil {
		return ErrOpenCodeNotDispatched
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(data, &config); err != nil || config == nil {
		return ErrOpenCodeNotDispatched
	}
	for _, key := range []string{"PayloadDisplayName", "PayloadIdentifier", "PayloadType", "PayloadUUID", "PayloadVersion", "_manualProfile"} {
		delete(config, key)
	}
	text, err := json.Marshal(config)
	if err != nil {
		return err
	}
	return p.addConfigReferences(filepath.Dir(path), string(text), nil)
}

// Default instructions are part of the native context even when the
// authenticated config and agent inventory is otherwise unchanged.
func (p *openCodeInputProof) addDefaultInstructions(configRoot string, projectDisabled, claudePrompt bool) error {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ErrOpenCodeNotDispatched
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	add := func(primary, fallback string) error {
		present, err := p.addCapturedStartupFile(primary, nil)
		if err != nil || present || !claudePrompt {
			return err
		}
		_, err = p.addCapturedStartupFile(fallback, nil)
		return err
	}
	globalFallback := filepath.Join(home, ".claude", "CLAUDE.md")
	p.startupFiles = append(p.startupFiles, globalFallback)
	if err := add(filepath.Join(configRoot, "AGENTS.md"), globalFallback); err != nil {
		return err
	}
	if projectDisabled {
		return nil
	}
	stop := p.projectRoot
	if p.workdir == home || strings.HasPrefix(p.workdir, home+string(filepath.Separator)) {
		stop = home
	}
	for dir := p.workdir; ; dir = filepath.Dir(dir) {
		instructions, fallback := filepath.Join(dir, "AGENTS.md"), filepath.Join(dir, "CLAUDE.md")
		p.startupFiles = append(p.startupFiles, instructions, fallback)
		if err := add(instructions, fallback); err != nil {
			return err
		}
		if dir == stop || filepath.Dir(dir) == dir {
			return nil
		}
	}
}

// OpenCode expands environment references before resolving file references.
// Match both the raw and JSON-escaped forms it can use, without running its
// config loader. Only the session-keyed proof leaves this process.
func (p *openCodeInputProof) addConfigReferences(directory, text string, root *os.Root) error {
	values := map[string]string{}
	escapedValues := map[string]string{}
	rawBytes, escapedBytes := len(text), len(text)
	tokens := openCodeEnvironmentReference.FindAllString(text, 257)
	if len(tokens) > 256 {
		return ErrOpenCodeNotDispatched
	}
	for _, token := range tokens {
		value, seen := values[token]
		if !seen {
			name := token[len("{env:") : len(token)-1]
			value = os.Getenv(name)
			if err := p.addEnvironment(token, value); err != nil {
				return err
			}
			values[token] = value
			escapedValues[token] = openCodeJSONStringContents(value)
		}
		rawBytes += len(value) - len(token)
		escapedBytes += len(escapedValues[token]) - len(token)
		if rawBytes > maxOpenCodeProofBytes || escapedBytes > maxOpenCodeProofBytes {
			return ErrOpenCodeNotDispatched
		}
	}
	raw := openCodeEnvironmentReference.ReplaceAllStringFunc(text, func(token string) string { return values[token] })
	escaped := openCodeEnvironmentReference.ReplaceAllStringFunc(text, func(token string) string {
		return escapedValues[token]
	})
	files := map[string]bool{}
	for _, candidate := range []string{raw, escaped} {
		references := openCodeFileReference.FindAllStringIndex(candidate, 257)
		if len(references) > 256 {
			return ErrOpenCodeNotDispatched
		}
		for _, match := range references {
			line := strings.LastIndexByte(candidate[:match[0]], '\n') + 1
			if strings.HasPrefix(strings.TrimSpace(candidate[line:match[0]]), "//") {
				continue
			}
			path := candidate[match[0]+len("{file:") : match[1]-1]
			if relative, ok := strings.CutPrefix(path, "~/"); ok {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				path = filepath.Join(home, relative)
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(directory, path)
			}
			path = filepath.Clean(path)
			if files[path] {
				continue
			}
			files[path] = true
			if err := p.captureConfigReference(directory, path, root); err != nil {
				return err
			}
		}
	}
	return nil
}

// File substitutions are resolved before OpenCode parses its effective
// configuration. Projecting just the referencing JSON leaves a way to
// change that configuration after preflight.
func (p *openCodeInputProof) captureConfigReference(directory, path string, root *os.Root) error {
	p.startupFiles = append(p.startupFiles, path)
	var contents bytes.Buffer
	capture := p.capturesStartupPath(path)
	var output io.Writer
	if capture {
		output = &contents
	}
	var present bool
	var err error
	if root != nil {
		name, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}
		if filepath.IsLocal(name) {
			present, err = p.addRootedStartupFile(root, name, output)
			if err != nil {
				return err
			}
			if capture {
				return p.recordConfigReference(path, present, contents.Bytes())
			}
			return nil
		}
	}
	present, err = p.addStandaloneFileWithPresence(path, output)
	if err != nil || !capture {
		return err
	}
	return p.recordConfigReference(path, present, contents.Bytes())
}

func (p *openCodeInputProof) recordConfigReference(path string, present bool, content []byte) error {
	if err := p.recordOverlayParents(path); err != nil {
		return err
	}
	return p.recordStartupPath(path, present, false, false, content)
}

func (p *openCodeInputProof) recordOverlayParents(path string) error {
	if len(p.startupRoots) > 0 {
		// Personal overlays are projected as read-only directory trees.
		// Keep the path to a referenced file when it lives below them.
		overlays := filepath.Join(p.startupRoots[0], "project")
		relative, err := filepath.Rel(overlays, path)
		if err == nil && relative != "." && filepath.IsLocal(relative) {
			for dir := filepath.Dir(path); dir != overlays; dir = filepath.Dir(dir) {
				var observed unix.Stat_t
				if err := unix.Lstat(dir, &observed); errors.Is(err, unix.ENOENT) {
					continue
				} else if err != nil || observed.Mode&unix.S_IFMT != unix.S_IFDIR {
					return ErrOpenCodeNotDispatched
				}
				p.observeNamedInput(dir, &observed)
				if err := p.recordStartupPath(dir, true, true, false, nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (p *openCodeInputProof) addEnvironment(input, value string) error {
	p.entries++
	p.bytes += int64(len(value))
	if p.entries > 256 || p.bytes > maxOpenCodeProofBytes || !utf8.ValidString(value) {
		return ErrOpenCodeNotDispatched
	}
	_ = p.encoder.Encode(input)
	return p.encoder.Encode(value)
}

// JSON.stringify preserves Unicode characters and escapes JSON control
// characters, quotation marks and backslashes.
func openCodeJSONStringContents(value string) string {
	var out strings.Builder
	out.Grow(len(value))
	for _, ch := range value {
		if ch < ' ' || ch == '"' || ch == '\\' {
			encoded, _ := json.Marshal(string(ch))
			out.Write(encoded[1 : len(encoded)-1])
		} else {
			out.WriteRune(ch)
		}
	}
	return out.String()
}
