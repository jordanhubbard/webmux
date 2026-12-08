package recovery

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

//go:embed pi_extension.mjs
var piExtension string

// PiStatus describes a native observation, not a task, goal or stop permit.
// Queued/journaled custom messages do not establish model execution or success.
type PiStatus struct {
	Session    string `json:"session"`
	File       string `json:"file"`
	Directory  string `json:"directory"`
	Generation string `json:"generation"`
	Run        string `json:"run"`
	Phase      string `json:"phase"`
}

type piObserver struct {
	extension string
	read      func(int) (PiStatus, error)
	close     func()
}

func piObserverEligible(version string, args []string) bool {
	if version != "0.84.2" {
		return false
	}
	for _, arg := range args {
		key, _, _ := strings.Cut(arg, "=")
		switch key {
		case "--no-extensions", "-ne", "--no-session", "--print", "-p", "--mode", "--export":
			return false
		}
	}
	return true
}

func (s PiStatus) valid() bool {
	if !nativeUUID.MatchString(s.Session) || !nativeUUID.MatchString(s.Generation) || s.Run != "" && !nativeUUID.MatchString(s.Run) {
		return false
	}
	if s.Phase != "idle" && s.Phase != "waiting" && s.Phase != "active" || s.Phase == "active" && s.Run == "" {
		return false
	}
	for _, path := range []string{s.File, s.Directory} {
		if !filepath.IsAbs(path) || len(path) > 4096 || strings.ContainsFunc(path, unicode.IsControl) {
			return false
		}
	}
	return true
}

func piObservedStateFile(s PiStatus, cwd string) string {
	if !s.valid() || !sameDirectory(s.Directory, cwd) {
		return ""
	}
	info, err := os.Lstat(s.File)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(s.File)
	if err != nil {
		return ""
	}
	defer f.Close()
	header, err := bufio.NewReaderSize(f, 16<<10).ReadSlice('\n')
	if err != nil {
		return ""
	}
	var row struct {
		Type    string `json:"type"`
		ID      string `json:"id"`
		Cwd     string `json:"cwd"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(header, &row) != nil || row.Type != "session" || row.Version != 3 || row.ID != s.Session || !sameDirectory(row.Cwd, cwd) {
		return ""
	}
	return s.File
}
