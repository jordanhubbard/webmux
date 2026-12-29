//go:build darwin || linux

package recovery

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Keep quoted strings intact while removing the two JSONC extensions the
// native CLI config parser accepts. The authenticated proof covers raw bytes.
var openCodeJSONCComments = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|//[^\r\n]*|/\*[\s\S]*?\*/`)
var openCodeJSONCTrailingComma = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|,[ \t\r\n]*[}\]]`)

func openCodeTUIConfig(text string) (map[string]any, error) {
	clean := openCodeJSONCComments.ReplaceAllStringFunc(text, func(token string) string {
		if token[0] == '/' {
			return " "
		}
		return token
	})
	clean = openCodeJSONCTrailingComma.ReplaceAllStringFunc(clean, func(token string) string {
		if token[0] == ',' {
			return token[1:]
		}
		return token
	})
	var config map[string]any
	if json.Unmarshal([]byte(clean), &config) != nil || config == nil {
		return nil, ErrOpenCodeNotDispatched
	}
	return config, nil
}

// TUI-only plugins are loaded by the attached CLI and are absent from the
// private server's plugin catalog. Bind its config and the local package roots
// before starting either native process during automatic continuation.
func (p *openCodeInputProof) addTUIConfiguration(directory, cwd string) ([]string, error) {
	modern := filepath.Join(directory, "cli.json")
	legacy := filepath.Join(directory, "tui.json")
	var documents []any
	var cli bytes.Buffer
	present, err := p.addCapturedStartupFile(modern, &cli)
	if err != nil {
		return nil, err
	}
	if present && cli.Len() != 0 {
		config, err := openCodeTUIConfig(cli.String())
		if err != nil {
			return nil, err
		}
		documents = append(documents, openCodeTUIPluginDocument(modern, config))
	} else if !present {
		var old bytes.Buffer
		if _, err := p.addCapturedStartupFile(legacy, &old); err != nil {
			return nil, err
		}
		if old.Len() != 0 {
			config, err := openCodeTUIConfig(old.String())
			if err != nil {
				return nil, err
			}
			operations, err := openCodeLegacyTUIPlugins(config)
			if err != nil {
				return nil, err
			}
			documents = append(documents, openCodeTUIPluginDocument(modern, map[string]any{"plugins": operations}))
		}
	}
	const inlineKey = "OPENCODE_CLI_CONFIG_CONTENT"
	if inline := os.Getenv(inlineKey); inline != "" {
		if err := p.addEnvironment(inlineKey, inline); err != nil {
			return nil, err
		}
		config, err := openCodeTUIConfig(inline)
		if err != nil {
			return nil, err
		}
		documents = append(documents, openCodeTUIPluginDocument(modern, config))
	}
	return openCodeWorkspacePluginRoots(documents, cwd)
}

func openCodeTUIPluginDocument(path string, config map[string]any) map[string]any {
	if operations, ok := config["plugins"].([]any); ok {
		kept := make([]any, 0, len(operations))
		for _, operation := range operations {
			target, _ := operation.(string)
			if options, ok := operation.(map[string]any); ok {
				target, _ = options["package"].(string)
			}
			// These selectors toggle plugins that already exist. The native
			// TUI never resolves a package for one of these directives.
			if strings.HasPrefix(target, "-") || strings.HasPrefix(target, "opencode.") || target == "*" || strings.HasSuffix(target, ".*") {
				continue
			}
			kept = append(kept, operation)
		}
		config["plugins"] = kept
	}
	return map[string]any{"path": path, "info": config}
}

func openCodeLegacyTUIPlugins(config map[string]any) ([]any, error) {
	var operations []any
	if raw, present := config["plugin"]; present {
		list, ok := raw.([]any)
		if !ok {
			return nil, ErrOpenCodeNotDispatched
		}
		for _, operation := range list {
			if tuple, ok := operation.([]any); ok && len(tuple) == 2 {
				operation = tuple[0]
			}
			operations = append(operations, operation)
		}
	}
	if raw, present := config["plugin_enabled"]; present {
		flags, ok := raw.(map[string]any)
		if !ok {
			return nil, ErrOpenCodeNotDispatched
		}
		for id, value := range flags {
			enabled, ok := value.(bool)
			if !ok {
				return nil, ErrOpenCodeNotDispatched
			}
			if enabled {
				operations = append(operations, id)
			}
		}
	}
	return operations, nil
}
