//go:build linux || darwin

package recovery

import (
	"os"
	"path/filepath"
)

// The native profile lists the skill text. Its run-time file list and
// supporting assets are read from disk, independently of that profile.
func (p *openCodeInputProof) addDefaultSkillTrees(config, system string, projects []string, projectDisabled, claude bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	add := func(path string) error {
		if seen[path] {
			return nil
		}
		seen[path] = true
		return p.addStartupTree(path)
	}
	addNative := func(directory string) error {
		for _, name := range []string{"skill", "skills"} {
			if err := add(filepath.Join(directory, name)); err != nil {
				return err
			}
		}
		return nil
	}
	addCompatibility := func(directory string) error {
		if claude {
			if err := add(filepath.Join(directory, ".claude", "skills")); err != nil {
				return err
			}
		}
		return add(filepath.Join(directory, ".agents", "skills"))
	}
	if err := addNative(config); err != nil {
		return err
	}
	if err := addNative(system); err != nil {
		return err
	}
	if err := addCompatibility(home); err != nil {
		return err
	}
	if !projectDisabled {
		for _, directory := range projects {
			if err := addNative(directory); err != nil {
				return err
			}
			if err := addCompatibility(filepath.Dir(directory)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *openCodeInputProof) addStartupTree(path string) error {
	p.startupFiles = append(p.startupFiles, path)
	capture := p.capturesStartupPath(path)
	parent, err := os.OpenRoot(filepath.Dir(path))
	if os.IsNotExist(err) {
		return p.addAbsentStartupTree(path, capture)
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	return p.addRootedTreeWithView(parent, filepath.Base(path), false, capture)
}

func (p *openCodeInputProof) addAbsentStartupTree(path string, capture bool) error {
	if err := p.addAbsentStartupPath(path); err != nil || !capture {
		return err
	}
	return p.recordStartupPath(path, false, false, false, nil)
}

// A declared skill directory can be pinned without replacing the working
// directory or the profile directory with a read-only tree.
func (p *openCodeInputProof) addConfiguredSkillTrees(roots []string, configRoot string) error {
	if !validOpenCodeSkillRoots(roots) {
		return ErrOpenCodeNotDispatched
	}
	for _, root := range roots {
		for _, protected := range []string{p.workdir, p.projectRoot, configRoot} {
			relative, err := filepath.Rel(root, protected)
			if err != nil || filepath.IsLocal(relative) {
				return ErrOpenCodeNotDispatched
			}
		}
		// Refuse alias paths. The namespace must protect the same name
		// that OpenCode resolves before loading any supporting file.
		for ancestor := root; ; ancestor = filepath.Dir(ancestor) {
			resolved, err := filepath.EvalSymlinks(ancestor)
			if os.IsNotExist(err) && filepath.Dir(ancestor) != ancestor {
				continue
			}
			if err != nil || resolved != ancestor {
				return ErrOpenCodeNotDispatched
			}
			break
		}
		if p.capturesStartupPath(root) {
			if err := p.recordOverlayParents(root); err != nil {
				return err
			}
		}
		if err := p.addStartupTree(root); err != nil {
			return err
		}
	}
	return nil
}
