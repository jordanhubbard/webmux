package recovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

var errOpenCodeAutomaticMCP = errors.New("automatic continuation cannot verify an enabled OpenCode MCP server")
var errOpenCodeAutomaticPlugin = errors.New("automatic continuation cannot verify the active OpenCode plugins")
var errOpenCodeAutomaticProvider = errors.New("automatic continuation cannot verify an external OpenCode provider package")
var errOpenCodeAutomaticSkill = errors.New("automatic continuation cannot verify a remote OpenCode skill source")
var errOpenCodeAutomaticInstruction = errors.New("automatic continuation cannot verify configured OpenCode instruction sources")
var errOpenCodeAutomaticLoader = errors.New("automatic continuation cannot verify OpenCode dynamic loader overrides")

func verifyOpenCodeLoaderEnvironment() error {
	var names []string
	switch runtime.GOOS {
	case "linux":
		names = []string{"LD_PRELOAD", "LD_AUDIT", "LD_LIBRARY_PATH"}
	case "darwin":
		names = []string{
			"LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "DYLD_ROOT_PATH",
			"DYLD_LIBRARY_PATH", "DYLD_FALLBACK_LIBRARY_PATH", "DYLD_VERSIONED_LIBRARY_PATH",
			"DYLD_FRAMEWORK_PATH", "DYLD_FALLBACK_FRAMEWORK_PATH", "DYLD_VERSIONED_FRAMEWORK_PATH",
		}
	}
	for _, name := range names {
		if os.Getenv(name) != "" {
			return errOpenCodeAutomaticLoader
		}
	}
	return nil
}

const openCodeProfilePrefix = "v9:"

func currentOpenCodeProfile(proof string) bool {
	digest, ok := strings.CutPrefix(proof, openCodeProfilePrefix)
	return ok && validBootDigest(digest)
}

func validStoredOpenCodeProfile(proof string) bool {
	if currentOpenCodeProfile(proof) {
		return true
	}
	if prefix, digest, ok := strings.Cut(proof, ":"); ok {
		return (prefix == "v6" || prefix == "v7" || prefix == "v8") && validBootDigest(digest)
	}
	return validBootDigest(proof)
}

type openCodeStartupPaths struct {
	plugins []string
	skills  []string
}

func (o *openCodeObserver) profile(ctx context.Context, key, expected string, activity Activity, startup *openCodeStartupPaths) (string, error) {
	if key == "" {
		return "", ErrOpenCodeNotDispatched
	}
	proof := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(proof, "webmux-opencode-profile/v9\n")
	withoutExtraDenials := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(withoutExtraDenials, "webmux-opencode-profile/v9\n")
	extraDenials := false
	var providers []any
	for _, path := range []string{"/api/config", "/api/agent", "/api/plugin", "/api/provider", "/api/model", "/api/skill", "/api/integration"} {
		// Keep list order and canonicalize object keys before hashing. The
		// config includes native substitutions, which can contain credentials
		// and must never be saved.
		payload, entries, err := o.readProfileRoute(ctx, path)
		if path == "/api/config" && err == nil {
			if err := verifyOpenCodeStartupConfiguration(entries); err != nil {
				return "", err
			}
			if startup != nil {
				startup.plugins, err = openCodeWorkspacePluginRoots(entries, activity.Cwd)
				if err == nil {
					startup.skills, err = configuredOpenCodeSkillRoots(entries, activity.Cwd)
				}
			} else if expected != "" && activity.Configuration != nil {
				skills, err := configuredOpenCodeSkillRoots(entries, activity.Cwd)
				if err != nil || !slices.Equal(skills, activity.Configuration.OpenCodeSkillRoots) {
					return "", errOpenCodeStartupChanged
				}
			}
		}
		if path != "/api/config" && path != "/api/provider" && path != "/api/skill" && path != "/api/integration" && err == nil && len(entries) == 0 {
			// The native backend can answer before it loads its catalogs.
			// An empty available-provider or registered-skill list is valid.
			readyContext, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
			for err == nil && len(entries) == 0 {
				select {
				case <-readyContext.Done():
					err = readyContext.Err()
				case <-time.After(25 * time.Millisecond):
					payload, entries, err = o.readProfileRoute(readyContext, path)
				}
			}
			cancel()
		}
		if err != nil {
			return "", err
		}
		if path == "/api/provider" || path == "/api/model" {
			if err := verifyOpenCodeProviderPackages(entries); err != nil {
				return "", err
			}
		}
		if path == "/api/provider" {
			providers = entries
		}
		if path == "/api/integration" {
			connections, err := o.profileConnections(providers, entries, key)
			if err != nil {
				return "", err
			}
			if err := bindOpenCodeStoredKeys(ctx, activity, connections, key); err != nil {
				return "", err
			}
			payload = connections
		}
		if path == "/api/plugin" {
			for _, row := range entries {
				entry := row.(map[string]any)
				state, _ := entry["state"].(map[string]any)
				id, _ := entry["id"].(string)
				source, _ := entry["source"].(map[string]any)
				// The inventory proves a plugin loaded, but does not attest
				// external code or its dependencies before the next launch.
				if state["status"] != "active" || id == "" || source["type"] != "builtin" {
					return "", errOpenCodeAutomaticPlugin
				}
			}
		}
		_, _ = io.WriteString(proof, path+"\n")
		if err := json.NewEncoder(proof).Encode(payload); err != nil {
			return "", ErrOpenCodeDeliveryUnknown
		}
		if expected != "" {
			if path == "/api/agent" {
				extraDenials = removeExtraOpenCodeBrowserDenials(entries)
			}
			_, _ = io.WriteString(withoutExtraDenials, path+"\n")
			if err := json.NewEncoder(withoutExtraDenials).Encode(payload); err != nil {
				return "", ErrOpenCodeDeliveryUnknown
			}
		}
	}
	if extraDenials && hmac.Equal([]byte(expected), []byte(openCodeProfilePrefix+hex.EncodeToString(withoutExtraDenials.Sum(nil)))) {
		return expected, nil
	}
	return openCodeProfilePrefix + hex.EncodeToString(proof.Sum(nil)), nil
}

type openCodeProfileConnection struct {
	Kind      string
	Reference string
	Method    string
	KeyProof  string
}

// Stock OpenCode 2.4.1 resolves a model's credential from the first connection
// of its integration. The catalog can stay identical when that account changes.
// Only the session-keyed profile leaves this process.
func (o *openCodeObserver) profileConnections(providers, integrations []any, key string) (map[string]openCodeProfileConnection, error) {
	wanted := make(map[string]bool, len(providers))
	for _, raw := range providers {
		row := raw.(map[string]any)
		id := row["id"].(string)
		if value, present := row["integrationID"]; present {
			var ok bool
			id, ok = value.(string)
			if !ok || id == "" {
				return nil, ErrOpenCodeNotDispatched
			}
		}
		wanted[id] = true
	}
	result := make(map[string]openCodeProfileConnection)
	for _, raw := range integrations {
		row := raw.(map[string]any)
		id, ok := row["id"].(string)
		if !ok || id == "" {
			return nil, ErrOpenCodeNotDispatched
		}
		if !wanted[id] {
			continue
		}
		if _, duplicate := result[id]; duplicate {
			return nil, ErrOpenCodeNotDispatched
		}
		rows, ok := row["connections"].([]any)
		if !ok {
			return nil, ErrOpenCodeNotDispatched
		}
		if len(rows) == 0 {
			result[id] = openCodeProfileConnection{}
			continue
		}
		active, ok := rows[0].(map[string]any)
		if !ok {
			return nil, ErrOpenCodeNotDispatched
		}
		kind, _ := active["type"].(string)
		binding := openCodeProfileConnection{Kind: kind}
		switch kind {
		case "credential":
			binding.Reference, _ = active["id"].(string)
			binding.Method, _ = active["method"].(string)
			if binding.Reference == "" || (binding.Method != "key" && binding.Method != "oauth" && binding.Method != "external") {
				return nil, ErrOpenCodeNotDispatched
			}
		case "env":
			binding.Reference, _ = active["name"].(string)
			if binding.Reference == "" || strings.ContainsAny(binding.Reference, "=\x00") {
				return nil, ErrOpenCodeNotDispatched
			}
			for _, entry := range slices.Backward(o.env) {
				if value, found := strings.CutPrefix(entry, binding.Reference+"="); found {
					if value != "" {
						binding.KeyProof = openCodeConnectionKeyProof(key, kind, []byte(value))
					}
					break
				}
			}
			if binding.KeyProof == "" {
				return nil, ErrOpenCodeNotDispatched
			}
		default:
			return nil, ErrOpenCodeNotDispatched
		}
		result[id] = binding
	}
	return result, nil
}

func openCodeConnectionKeyProof(key, kind string, value []byte) string {
	proof := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(proof, "webmux-opencode-connection/v1/"+kind+"\n")
	_, _ = proof.Write(value)
	return hex.EncodeToString(proof.Sum(nil))
}

func verifyOpenCodeProviderPackages(entries []any) error {
	for _, entry := range entries {
		row := entry.(map[string]any)
		if err := verifyOpenCodeProviderPackage(row); err != nil {
			return err
		}
		rawVariants := row["variants"]
		variants, ok := rawVariants.([]any)
		if rawVariants != nil && !ok {
			return ErrOpenCodeNotDispatched
		}
		for _, entry := range variants {
			variant, ok := entry.(map[string]any)
			if !ok {
				return ErrOpenCodeNotDispatched
			}
			if err := verifyOpenCodeProviderPackage(variant); err != nil {
				return err
			}
		}
	}
	return nil
}

func verifyOpenCodeProviderPackage(route map[string]any) error {
	value, present := route["package"]
	if !present {
		return nil
	}
	specifier, ok := value.(string)
	if !ok {
		return ErrOpenCodeNotDispatched
	}
	// Mirror the native package-name normalization and exact built-in lookup.
	// Other names can execute from files or resolve through the npm cache,
	// whose active package generation is absent from the inventory.
	if legacy, ok := strings.CutPrefix(specifier, "@opencode-ai/ai/"); ok {
		specifier = "@opencode/ai/" + legacy
	} else {
		specifier = strings.TrimPrefix(specifier, "aisdk:")
	}
	name, bundled := strings.CutPrefix(specifier, openCodeProviderPackagePrefix)
	_, known := slices.BinarySearch(openCodeBuiltinProviderPackages, name)
	if !bundled || !known {
		return errOpenCodeAutomaticProvider
	}
	return nil
}

func verifyOpenCodeStartupConfiguration(entries []any) error {
	// Stock 2.4.1 loads config documents from lowest to highest priority.
	// Each later server definition replaces the whole earlier entry.
	servers := make(map[string]bool)
	for _, row := range entries {
		entry := row.(map[string]any)
		if entry["type"] != "document" {
			continue
		}
		info, ok := entry["info"].(map[string]any)
		if !ok {
			return ErrOpenCodeNotDispatched
		}
		if raw, present := info["skills"]; present {
			if err := verifyOpenCodeSkillSources(raw); err != nil {
				return err
			}
		}
		if raw, present := info["instructions"]; present {
			// The config route lists sources, not the instruction content.
			// The native backend also fetches URL sources during startup.
			sources, ok := raw.([]any)
			if !ok {
				return ErrOpenCodeNotDispatched
			}
			if len(sources) != 0 {
				return errOpenCodeAutomaticInstruction
			}
		}
		raw, present := info["mcp"]
		if !present {
			continue
		}
		mcp, ok := raw.(map[string]any)
		if !ok {
			return ErrOpenCodeNotDispatched
		}
		raw, present = mcp["servers"]
		if !present {
			continue
		}
		definitions, ok := raw.(map[string]any)
		if !ok {
			return ErrOpenCodeNotDispatched
		}
		for name, raw := range definitions {
			definition, ok := raw.(map[string]any)
			if !ok {
				return ErrOpenCodeNotDispatched
			}
			value, present := definition["disabled"]
			disabled, boolean := value.(bool)
			if present && !boolean {
				return ErrOpenCodeNotDispatched
			}
			servers[name] = disabled
		}
	}
	// A configured path or URL does not pin the code the native wake runs.
	// Leave such profiles available for user-initiated recovery.
	for _, disabled := range servers {
		if !disabled {
			return errOpenCodeAutomaticMCP
		}
	}
	return nil
}

// Stock OpenCode loads URL skill sources when it initializes the location.
// An effective profile comparison alone runs after those network requests.
func verifyOpenCodeSkillSources(raw any) error {
	sources, ok := raw.([]any)
	if !ok {
		return ErrOpenCodeNotDispatched
	}
	for _, value := range sources {
		source, ok := value.(string)
		if !ok || strings.ContainsFunc(source, func(r rune) bool { return r < ' ' }) {
			return ErrOpenCodeNotDispatched
		}
		kind, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(source)), ":")
		if kind == "http" || kind == "https" {
			return errOpenCodeAutomaticSkill
		}
	}
	return nil
}

func (o *openCodeObserver) readProfileRoute(ctx context.Context, path string) (any, []any, error) {
	response, err := o.openRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	limit := int64(128 << 10)
	if path == "/api/provider" || path == "/api/model" {
		// Effective routes can come from the bundled, cached or fetched catalog
		// even when the configuration documents and selected model ID are unchanged.
		limit = 16 << 20
	} else if path == "/api/skill" {
		// The native inventory includes full skill text. Hash it in memory
		// with the rest of the profile and never persist the raw response.
		limit = 16 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || int64(len(raw)) > limit {
		return nil, nil, ErrOpenCodeDeliveryUnknown
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var payload any
	var extra any
	if decoder.Decode(&payload) != nil || decoder.Decode(&extra) != io.EOF {
		return nil, nil, ErrOpenCodeDeliveryUnknown
	}
	list := payload
	if path != "/api/config" {
		envelope, ok := payload.(map[string]any)
		if !ok {
			return nil, nil, ErrOpenCodeDeliveryUnknown
		}
		list = envelope["data"]
	}
	entries, ok := list.([]any)
	if !ok {
		return nil, nil, ErrOpenCodeDeliveryUnknown
	}
	for _, entry := range entries {
		row, ok := entry.(map[string]any)
		if !ok {
			return nil, nil, ErrOpenCodeDeliveryUnknown
		}
		if path == "/api/provider" || path == "/api/model" {
			id, _ := row["id"].(string)
			if id == "" {
				return nil, nil, ErrOpenCodeNotDispatched
			}
		}
		if path == "/api/skill" {
			id, _ := row["id"].(string)
			name, _ := row["name"].(string)
			file, _ := row["path"].(string)
			_, content := row["content"].(string)
			embedded := file == "skill://"+id+"/SKILL.md"
			if id == "" || name == "" || (!embedded && !filepath.IsAbs(file)) || !content {
				return nil, nil, ErrOpenCodeNotDispatched
			}
		}
		if path == "/api/model" {
			model, _ := row["modelID"].(string)
			provider, _ := row["providerID"].(string)
			if model == "" || provider == "" {
				return nil, nil, ErrOpenCodeNotDispatched
			}
		}
	}
	return payload, entries, nil
}

func removeExtraOpenCodeBrowserDenials(entries []any) bool {
	// The official runtime appends this pair when its browser capability
	// becomes unavailable. Accept only the stricter direction: the signed
	// original must match exactly after removing the added terminal denies.
	changed := false
	for _, entry := range entries {
		agent := entry.(map[string]any)
		permissions, ok := agent["permissions"].([]any)
		if !ok || len(permissions) < 2 {
			continue
		}
		last := len(permissions) - 1
		if openCodeDenial(permissions[last-1], "browser", "*") && openCodeDenial(permissions[last], "skill", "browser") {
			agent["permissions"] = permissions[:last-1]
			changed = true
		}
	}
	return changed
}

func openCodeDenial(value any, action, resource string) bool {
	rule, ok := value.(map[string]any)
	return ok && len(rule) == 3 && rule["action"] == action && rule["resource"] == resource && rule["effect"] == "deny"
}
