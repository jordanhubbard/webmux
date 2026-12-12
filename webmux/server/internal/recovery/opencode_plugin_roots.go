package recovery

import (
	"context"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

func validOpenCodePluginRoot(path string) bool {
	return path != "." && len(path) <= 512 && fs.ValidPath(path) && !strings.ContainsFunc(path, unicode.IsControl)
}

// configuredPluginRoots is called only on an already authorized native
// invocation. The running backend may import code while serving /api/config.
func (o *openCodeObserver) configuredPluginRoots(ctx context.Context, cwd string) ([]string, error) {
	_, rows, err := o.readProfileRoute(ctx, "/api/config")
	if err != nil {
		return nil, err
	}
	return openCodeWorkspacePluginRoots(rows, cwd)
}

func openCodeWorkspacePluginRoots(rows []any, cwd string) ([]string, error) {
	var roots []string
	for _, row := range rows {
		entry, ok := row.(map[string]any)
		if !ok {
			return nil, ErrOpenCodeNotDispatched
		}
		info, _ := entry["info"].(map[string]any)
		raw, present := info["plugins"]
		if !present {
			continue
		}
		operations, ok := raw.([]any)
		if !ok {
			return nil, ErrOpenCodeNotDispatched
		}
		for _, operation := range operations {
			target, ok := operation.(string)
			if options, object := operation.(map[string]any); object {
				target, ok = options["package"].(string)
			}
			if !ok || target == "" {
				return nil, ErrOpenCodeNotDispatched
			}
			if _, plain := operation.(string); plain && strings.HasPrefix(target, "-") {
				continue
			}
			doc, _ := entry["path"].(string)
			if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") {
				if !filepath.IsAbs(doc) {
					return nil, ErrOpenCodeNotDispatched
				}
				target = filepath.Join(filepath.Dir(doc), target)
			} else if !filepath.IsAbs(target) {
				return nil, ErrOpenCodeNotDispatched
			}
			relative, err := filepath.Rel(cwd, target)
			if err != nil || !validOpenCodePluginRoot(relative) {
				return nil, ErrOpenCodeNotDispatched
			}
			if !slices.Contains(roots, relative) {
				roots = append(roots, relative)
				if len(roots) > 16 {
					return nil, ErrOpenCodeNotDispatched
				}
			}
		}
	}
	slices.Sort(roots)
	return roots, nil
}
