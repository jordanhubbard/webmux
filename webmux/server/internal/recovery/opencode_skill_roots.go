package recovery

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const maxOpenCodeSkillRoots = 16

// Native skill paths are relative to the active Location, including paths
// supplied in user and managed configuration documents.
func configuredOpenCodeSkillRoots(entries []any, cwd string) ([]string, error) {
	var roots []string
	for _, row := range entries {
		entry, ok := row.(map[string]any)
		if !ok {
			return nil, ErrOpenCodeNotDispatched
		}
		if entry["type"] != "document" {
			continue
		}
		info, _ := entry["info"].(map[string]any)
		raw, present := info["skills"]
		if !present {
			continue
		}
		if err := verifyOpenCodeSkillSources(raw); err != nil {
			return nil, err
		}
		for _, item := range raw.([]any) {
			path := item.(string)
			if relative, expand := strings.CutPrefix(path, "~/"); expand {
				home, err := os.UserHomeDir()
				if err != nil || !filepath.IsAbs(home) {
					return nil, ErrOpenCodeNotDispatched
				}
				path = filepath.Join(home, relative)
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(cwd, path)
			}
			path = filepath.Clean(path)
			if !slices.Contains(roots, path) {
				roots = append(roots, path)
			}
			if len(roots) > maxOpenCodeSkillRoots {
				return nil, ErrOpenCodeNotDispatched
			}
		}
	}
	slices.Sort(roots)
	if !validOpenCodeSkillRoots(roots) {
		return nil, ErrOpenCodeNotDispatched
	}
	return roots, nil
}

func validOpenCodeSkillRoots(roots []string) bool {
	if len(roots) > maxOpenCodeSkillRoots {
		return false
	}
	size := 0
	for i, root := range roots {
		size += len(root)
		if !filepath.IsAbs(root) || filepath.Clean(root) != root || filepath.Dir(root) == root ||
			strings.ContainsFunc(root, unicode.IsControl) || i > 0 && roots[i-1] >= root {
			return false
		}
	}
	return size <= 4096
}
