package recovery

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func sameDirectory(a, b string) bool {
	left, err := filepath.EvalSymlinks(a)
	if err != nil {
		return false
	}
	right, err := filepath.EvalSymlinks(b)
	return err == nil && left == right
}

func codexMeta(file, cwd string) (string, bool) {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		userHome, _ := os.UserHomeDir()
		home = filepath.Join(userHome, ".codex")
	}
	return codexMetaIn(home, file, cwd)
}

func codexMetaIn(home, file, cwd string) (string, bool) {
	root, err := filepath.EvalSymlinks(filepath.Join(home, "sessions"))
	if err != nil {
		return "", false
	}
	real, err := filepath.EvalSymlinks(file)
	if err != nil || !strings.HasPrefix(real, root+string(os.PathSeparator)) || !strings.HasSuffix(real, ".jsonl") {
		return "", false
	}
	f, err := os.Open(real)
	if err != nil {
		return "", false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	if !scanner.Scan() {
		return "", false
	}
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(scanner.Bytes(), &meta) != nil || meta.Type != "session_meta" || !ValidNativeID("codex", meta.Payload.ID) || !sameDirectory(meta.Payload.Cwd, cwd) {
		return "", false
	}
	return meta.Payload.ID, true
}

// The owning process's open rollout file is authoritative. Searching for the
// latest file by directory or timestamp can select another concurrent agent.
func codexSessionForProcess(pid int, cwd string) (string, string) {
	return codexSessionForProcessTraced(pid, cwd, nil)
}

func codexSessionForProcessTraced(pid int, cwd string, trace *processObservation) (string, string) {
	return codexSessionFromFiles(processTreeOpenFilesTraced(pid, func(file string) bool { return strings.HasSuffix(file, ".jsonl") }, nil, trace), cwd)
}

func codexSessionFromFiles(files []string, cwd string) (string, string) {
	id, path := "", ""
	for _, file := range files {
		if candidate, ok := codexMeta(file, cwd); ok {
			if id != "" && candidate != id {
				return "", ""
			}
			id, path = candidate, file
		}
	}
	return id, path
}

// processTreeOpenFiles lists bounded open-file paths accepted by keep for pid
// and its descendants. It returns nothing where open files cannot be observed.
func processTreeOpenFiles(pid int, keep func(string) bool) []string {
	return processTreeOpenFilesWithOwner(pid, keep, nil)
}

func processTreeOpenFilesWithOwner(pid int, keep func(string) bool, found func(int, string)) []string {
	return processTreeOpenFilesTraced(pid, keep, found, nil)
}

// processObservation is bounded per-phase evidence for one process-tree file
// observation, so a missing native state names where it was lost and how long
// each phase took instead of only reporting an empty result.
type processObservation struct {
	Inventory      time.Duration
	InventoryError string
	Processes      int
	Method         string
	Files          time.Duration
	FilesError     string
	FilesBytes     int
	Kept           int
	Refusal        string
}

func (o processObservation) String() string {
	return fmt.Sprintf("inventory=%s inventory_error=%q processes=%d method=%s files=%s files_error=%q files_bytes=%d kept=%d refusal=%q",
		o.Inventory.Round(time.Microsecond), o.InventoryError, o.Processes, o.Method, o.Files.Round(time.Microsecond), o.FilesError, o.FilesBytes, o.Kept, o.Refusal)
}

func boundedObservationError(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}

// observeOpenFilesWithLsof selects the lsof observer on Linux so tests can
// qualify the macOS/BSD path without native hardware.
var observeOpenFilesWithLsof = runtime.GOOS != "linux"

func processTreeOpenFilesTraced(pid int, keep func(string) bool, found func(int, string), trace *processObservation) []string {
	if trace == nil {
		trace = &processObservation{}
	}
	if runtime.GOOS == "windows" {
		trace.Refusal = "unsupported-platform"
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pids := []int{pid}
	started := time.Now()
	inventory := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=")
	output, err := inventory.Output()
	trace.Inventory, trace.InventoryError = time.Since(started), boundedObservationError(err)
	if err == nil && len(output) < 1<<20 {
		children := map[int][]int{}
		for _, line := range strings.Split(string(output), "\n") {
			parts := strings.Fields(line)
			if len(parts) != 2 {
				continue
			}
			child, e1 := strconv.Atoi(parts[0])
			parent, e2 := strconv.Atoi(parts[1])
			// The census may list itself under the observed process. It
			// has already exited and cannot own provider state.
			if e1 == nil && e2 == nil && child != inventory.Process.Pid {
				children[parent] = append(children[parent], child)
			}
		}
		const maxProcesses = 32
		for i := 0; i < len(pids); i++ {
			descendants := children[pids[i]]
			if len(descendants) > maxProcesses-len(pids) {
				// An omitted process could own another matching journal.
				trace.Processes, trace.Refusal = len(pids)+len(descendants), "process-limit"
				return nil
			}
			pids = append(pids, descendants...)
		}
	} else if found != nil {
		// Recovery ownership cannot be inferred from a partial tree census.
		trace.Refusal = "partial-inventory"
		return nil
	}
	trace.Processes = len(pids)
	var files []string
	started = time.Now()
	defer func() { trace.Files, trace.Kept = time.Since(started), len(files) }()
	if !observeOpenFilesWithLsof {
		trace.Method = "proc"
		for _, child := range pids {
			dir := "/proc/" + strconv.Itoa(child) + "/fd"
			entries, err := os.ReadDir(dir)
			if err != nil {
				if found != nil && !os.IsNotExist(err) {
					trace.FilesError, trace.Refusal = boundedObservationError(err), "descriptor-list"
					return nil
				}
				continue
			}
			if found != nil && len(entries) > 256 {
				trace.Refusal = "descriptor-limit"
				return nil
			}
			for i, entry := range entries {
				if i >= 256 {
					break
				}
				descriptor := filepath.Join(dir, entry.Name())
				if file, err := os.Readlink(descriptor); err == nil && keep(file) {
					files = append(files, file)
					if found != nil {
						found(child, descriptor)
					}
				}
			}
		}
		return files
	}
	trace.Method = "lsof"
	selected := make([]string, len(pids))
	for i, child := range pids {
		selected[i] = strconv.Itoa(child)
	}
	output, err = exec.CommandContext(ctx, "lsof", "-a", "-p", strings.Join(selected, ","), "-Fn").Output()
	trace.FilesError, trace.FilesBytes = boundedObservationError(err), len(output)
	if ctx.Err() != nil {
		trace.Refusal = "deadline"
		return nil
	}
	if len(output) > 1<<20 {
		trace.Refusal = "output-limit"
		return nil
	}
	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, "n") && keep(line[1:]) {
			files = append(files, line[1:])
		}
	}
	return files
}

// Absence of an owned native state file is not evidence that a previously
// selected conversation disappeared. A shared Codex daemon owns those files
// instead of the TUI, and a new Cursor chat has no store until its first turn.
// Keep the last reliable reference for an explicit choice, while removing
// current-process confidence as soon as ownership can no longer be observed.
func observeProcessState(event *Event, id, file string) {
	if id != "" {
		event.SessionID, event.StateFile, event.NativeEvidence = id, file, "process-state"
	} else if event.NativeEvidence == "process-state" {
		event.NativeEvidence = "unavailable"
	}
}
