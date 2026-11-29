package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type snapshotTestValue struct {
	Value    int    `yaml:"value"`
	Optional string `yaml:"optional,omitempty"`
}

func snapshotTestStore(t *testing.T) *Store {
	t.Helper()
	s := &Store{Home: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(s.Home, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	return s
}
func snapshotTestRead(t *testing.T, s *Store) (string, snapshotTestValue) {
	t.Helper()
	var out snapshotTestValue
	stamp, err := s.ReadConfigSnapshot(map[string]any{"a.yaml": &out})
	if err != nil {
		t.Fatal(err)
	}
	return stamp, out
}
func TestConfigSnapshotIsStableAndBindsNoopAndABAWrites(t *testing.T) {
	s := snapshotTestStore(t)
	if s.WriteConfig("a.yaml", snapshotTestValue{Value: 1}) != nil {
		t.Fatal("write failed")
	}
	first, out := snapshotTestRead(t, s)
	second, _ := snapshotTestRead(t, s)
	if first != second || out.Value != 1 {
		t.Fatal("unchanged snapshot was unstable")
	}
	if s.WriteConfig("a.yaml", snapshotTestValue{Value: 2}) != nil || s.WriteConfig("a.yaml", snapshotTestValue{Value: 1}) != nil {
		t.Fatal("ABA write failed")
	}
	third, _ := snapshotTestRead(t, s)
	if third == first {
		t.Fatal("ABA restored old selection identity")
	}
	if err := UpdateConfig[snapshotTestValue](s, "a.yaml", func(v *snapshotTestValue) error { return nil }); err != nil {
		t.Fatal(err)
	}
	fourth, _ := snapshotTestRead(t, s)
	if fourth == third {
		t.Fatal("no-op write restored old selection identity")
	}
	refused := errors.New("controlled no write")
	if !errors.Is(UpdateConfig[snapshotTestValue](s, "a.yaml", func(v *snapshotTestValue) error { return refused }), refused) {
		t.Fatal("failed update was accepted")
	}
	fifth, _ := snapshotTestRead(t, s)
	if fifth != fourth {
		t.Fatal("failed update advanced the observed version")
	}
}
func TestConfigSnapshotDetectsExternalReplacementAndClearsReusedDestinations(t *testing.T) {
	s := snapshotTestStore(t)
	_ = s.WriteConfig("a.yaml", snapshotTestValue{Value: 1, Optional: "old"})
	first, _ := snapshotTestRead(t, s)
	info, err := os.Stat(s.ConfigPath("a.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	temporary := filepath.Join(s.Home, "replacement")
	raw, err := os.ReadFile(s.ConfigPath("a.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if os.WriteFile(temporary, raw, 0600) != nil || os.Chtimes(temporary, info.ModTime(), info.ModTime()) != nil || os.Rename(temporary, s.ConfigPath("a.yaml")) != nil {
		t.Fatal("replacement failed")
	}
	second, _ := snapshotTestRead(t, s)
	if second == first {
		t.Fatal("physical replacement aliased previous identity")
	}
	out := snapshotTestValue{Optional: "stale"}
	if os.WriteFile(s.ConfigPath("a.yaml"), []byte("value: 2\n"), 0600) != nil {
		t.Fatal("external write failed")
	}
	third, err := s.ReadConfigSnapshot(map[string]any{"a.yaml": &out})
	if err != nil || third == second || out.Value != 2 || out.Optional != "" {
		t.Fatal("reused output retained old fields", err)
	}
}
func TestConfigSnapshotReadsRelatedFilesUnderOneWriterLock(t *testing.T) {
	s := snapshotTestStore(t)
	_ = s.WriteConfig("a.yaml", snapshotTestValue{})
	_ = s.WriteConfig("b.yaml", snapshotTestValue{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 1; i <= 100; i++ {
			s.mu.Lock()
			e1 := writeYAML(s.ConfigPath("a.yaml"), snapshotTestValue{Value: i})
			s.advanceConfigSnapshotLocked("a.yaml")
			e2 := writeYAML(s.ConfigPath("b.yaml"), snapshotTestValue{Value: i})
			s.advanceConfigSnapshotLocked("b.yaml")
			s.mu.Unlock()
			if e1 != nil || e2 != nil {
				t.Error("writer failed")
				return
			}
		}
	}()
	for i := 0; i < 100; i++ {
		var a, b snapshotTestValue
		if _, err := s.ReadConfigSnapshot(map[string]any{"a.yaml": &a, "b.yaml": &b}); err != nil {
			t.Error(err)
			break
		}
		if a.Value != b.Value {
			t.Error("torn related configuration snapshot")
			break
		}
	}
	wg.Wait()
}
func TestConfigSnapshotRejectsUnboundedMalformedOrAliasedInputs(t *testing.T) {
	s := snapshotTestStore(t)
	_ = s.WriteConfig("a.yaml", snapshotTestValue{})
	var a snapshotTestValue
	var nilPointer *snapshotTestValue
	for _, inputs := range []map[string]any{
		{}, {"../a.yaml": &a}, {"a.yaml": nilPointer}, {"a.yaml": a}, {"a.yaml": &a, "b.yaml": &a},
	} {
		if _, err := s.ReadConfigSnapshot(inputs); err == nil {
			t.Fatal("invalid snapshot request accepted")
		}
	}
	if os.WriteFile(s.ConfigPath("a.yaml"), []byte(strings.Repeat("x", MaxConfigSnapshotBytes+1)), 0600) != nil {
		t.Fatal("fixture write failed")
	}
	if _, err := s.ReadConfigSnapshot(map[string]any{"a.yaml": &a}); err == nil {
		t.Fatal("oversize snapshot accepted")
	}
	if os.WriteFile(s.ConfigPath("a.yaml"), []byte("value: 1\n---\nvalue: 2\n"), 0600) != nil {
		t.Fatal("fixture write failed")
	}
	if _, err := s.ReadConfigSnapshot(map[string]any{"a.yaml": &a}); err == nil {
		t.Fatal("multiple YAML documents accepted")
	}
}
func TestConfigSnapshotBoundsVersionCacheAndKeepsOtherConfigWritesAvailable(t *testing.T) {
	s := snapshotTestStore(t)
	for i := 0; i < 33; i++ {
		name := fmt.Sprintf("file-%d.yaml", i)
		if s.WriteConfig(name, snapshotTestValue{Value: i}) != nil {
			t.Fatal("ordinary config write failed")
		}
		var value snapshotTestValue
		_, err := s.ReadConfigSnapshot(map[string]any{name: &value})
		if i < 32 && err != nil || i == 32 && err == nil {
			t.Fatal("snapshot cache bound not enforced", i, err)
		}
	}
	if s.WriteConfig("ordinary.yaml", snapshotTestValue{}) != nil {
		t.Fatal("snapshot cache blocked unrelated config writes")
	}
}
func TestConfigSnapshotPreservesOperatorSymlinkPolicy(t *testing.T) {
	s := snapshotTestStore(t)
	target := filepath.Join(s.Home, "owned-target.yaml")
	if os.WriteFile(target, []byte("value: 7\n"), 0600) != nil {
		t.Fatal("fixture write failed")
	}
	if err := os.Symlink(target, s.ConfigPath("a.yaml")); err != nil {
		t.Skip("symlink unavailable on this worker")
	}
	_, value := snapshotTestRead(t, s)
	if value.Value != 7 {
		t.Fatal("operator config symlink was not followed")
	}
}

func TestConfigSnapshotObservedUnavailabilityCannotRestoreAnOldVersion(t *testing.T) {
	s := snapshotTestStore(t)
	if s.WriteConfig("a.yaml", snapshotTestValue{Value: 1}) != nil {
		t.Fatal("fixture write failed")
	}
	first, _ := snapshotTestRead(t, s)
	aside := filepath.Join(s.Home, "saved-original")
	if os.Rename(s.ConfigPath("a.yaml"), aside) != nil {
		t.Fatal("fixture move failed")
	}
	var value snapshotTestValue
	if _, err := s.ReadConfigSnapshot(map[string]any{"a.yaml": &value}); err == nil {
		t.Fatal("missing config was accepted")
	}
	if os.Rename(aside, s.ConfigPath("a.yaml")) != nil {
		t.Fatal("fixture restoration failed")
	}
	second, _ := snapshotTestRead(t, s)
	if first == second {
		t.Fatal("observed missing evidence restored an old selection version")
	}
}
