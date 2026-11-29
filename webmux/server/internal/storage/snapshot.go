package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

const MaxConfigSnapshotBytes = 512 * 1024

type configSnapshotVersion struct {
	info     os.FileInfo
	digest   [32]byte
	revision uint64
}
type configSnapshotRead struct {
	name   string
	info   os.FileInfo
	raw    []byte
	digest [32]byte
}

func sameSnapshotFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime())
}

// Called only under Store.mu. Only files enrolled by ReadConfigSnapshot are
// tracked; unrelated writes do not change their observations.
func (s *Store) advanceConfigSnapshotLocked(name string) {
	state, ok := s.configSnapshots[name]
	if !ok {
		return
	}
	if state.revision == ^uint64(0) {
		s.configSnapshotFailed = true
		return
	}
	state.revision++
	state.info = nil
	s.configSnapshots[name] = state
}

// ReadConfigSnapshot decodes related fixed-name configurations from the exact
// bytes whose private fingerprint it returns. No raw contents are cached.
// It follows operator-owned config symlinks, like ReadConfig. It detects
// observed physical/content changes and all in-process writes after enrollment,
// including ABA writes. It does not claim to observe external edits that occur
// and are wholly restored between reads.
func (s *Store) ReadConfigSnapshot(outputs map[string]any) (fingerprint string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := errors.New("configuration snapshot unavailable")
	if s.configSnapshotFailed || len(outputs) == 0 || len(outputs) > 16 {
		return "", fail
	}
	if s.configSnapshots == nil {
		s.configSnapshots = map[string]configSnapshotVersion{}
	}
	names := make([]string, 0, len(outputs))
	newNames := 0
	pointers := map[uintptr]bool{}
	for name, out := range outputs {
		value := reflect.ValueOf(out)
		if name == "" || name == "." || name == ".." || len(name) > 128 || filepath.Base(name) != name ||
			strings.ContainsAny(name, "/\\:\x00") || !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
			return "", fail
		}
		if pointers[value.Pointer()] {
			return "", fail
		}
		pointers[value.Pointer()] = true
		if _, ok := s.configSnapshots[name]; !ok {
			newNames++
		}
		names = append(names, name)
	}
	if len(s.configSnapshots)+newNames > 32 {
		return "", fail
	}
	sort.Strings(names)
	defer func() {
		if err != nil {
			for _, name := range names {
				s.advanceConfigSnapshotLocked(name)
			}
		}
	}()

	captures := make([]configSnapshotRead, 0, len(names))
	for _, name := range names {
		path := s.ConfigPath(name)
		before, err := os.Stat(path)
		if err != nil || !before.Mode().IsRegular() || before.Size() > MaxConfigSnapshotBytes {
			return "", fail
		}
		f, err := os.Open(path)
		if err != nil {
			return "", fail
		}
		raw, readErr := io.ReadAll(io.LimitReader(f, MaxConfigSnapshotBytes+1))
		after, statErr := f.Stat()
		closeErr := f.Close()
		current, pathErr := os.Stat(path)
		if readErr != nil || statErr != nil || closeErr != nil || pathErr != nil || len(raw) > MaxConfigSnapshotBytes ||
			int64(len(raw)) != before.Size() || !sameSnapshotFile(before, after) || !sameSnapshotFile(after, current) {
			return "", fail
		}
		reflect.ValueOf(outputs[name]).Elem().SetZero()
		decoder := yaml.NewDecoder(bytes.NewReader(raw))
		if decoder.Decode(outputs[name]) != nil {
			return "", fail
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			return "", fail
		}
		captures = append(captures, configSnapshotRead{name: name, info: after, digest: sha256.Sum256(raw)})
	}
	// Internal writes cannot interleave. Check every external path again before
	// accepting the multi-file view.
	for _, item := range captures {
		info, err := os.Stat(s.ConfigPath(item.name))
		if err != nil || !sameSnapshotFile(item.info, info) {
			return "", fail
		}
	}
	type version struct {
		Name     string
		Revision uint64
		Digest   string
	}
	versions := make([]version, 0, len(captures))
	for _, item := range captures {
		state := s.configSnapshots[item.name]
		if state.revision == 0 {
			state.revision = 1
		} else if state.info != nil && (!sameSnapshotFile(state.info, item.info) || state.digest != item.digest) {
			if state.revision == ^uint64(0) {
				s.configSnapshotFailed = true
				return "", fail
			}
			state.revision++
		}
		state.info = item.info
		state.digest = item.digest
		s.configSnapshots[item.name] = state
		versions = append(versions, version{item.name, state.revision, hex.EncodeToString(item.digest[:])})
	}
	encoded, _ := json.Marshal(versions)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
