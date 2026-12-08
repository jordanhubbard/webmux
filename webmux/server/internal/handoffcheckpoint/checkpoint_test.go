package handoffcheckpoint

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func allow() error { return nil }
func sourceFixture(t *testing.T) (Source, string, string) {
	t.Helper()
	if !platformSupported {
		t.Skip("filesystem checkpoint capture requires POSIX durability")
	}
	work, home, store, destination := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{store, destination} {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	budget := int64(1000)
	goal := Goal{Thread: "native-thread-one", Created: 1000, Objective: "Continue the original task, retaining required review and tests.", Status: "paused", Tokens: 120, Seconds: 30, Budget: &budget}
	raw, _ := json.Marshal([]any{goal.Thread, goal.id(), digest([]byte(goal.Objective))})
	source := Source{Directory: work, NativeHome: home, Rollout: "sessions/2026/12/08/rollout-source.jsonl", Binding: Binding{Task: strings.Repeat("a", 64), Owner: "owner", SourceNode: strings.Repeat("b", 32), Thread: goal.Thread, OriginalGoal: goal.id(), CurrentGoal: goal.id(), NativeRevision: digest(raw), NativeIncarnation: strings.Repeat("c", 64), ScopeSHA256: strings.Repeat("d", 64)}, Accounting: Accounting{Original: goal, Current: goal}}
	write := func(root, name, data string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(home, source.Rollout, "{\"type\":\"session_meta\",\"payload\":{\"id\":\"native-thread-one\",\"cwd\":\"/old/source\"}}\n{\"type\":\"event_msg\",\"payload\":{\"type\":\"user_message\",\"message\":\"Original task input\"}}\n", 0600)
	write(home, "auth.json", "unrelated-credential-fixture", 0600)
	write(home, "sessions/2026/12/08/unrelated.jsonl", "UNRELATED_NATIVE_HISTORY", 0600)
	write(work, "src/main.txt", "unfinished original work\n", 0640)
	write(work, "run.sh", "#!/bin/sh\nprintf done\n", 0750)
	write(work, "untracked.txt", "untracked progress\n", 0600)
	if err := os.Mkdir(filepath.Join(work, "empty-directory"), 0750); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 123456000)
	if err := os.Chtimes(filepath.Join(work, "src/main.txt"), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	var err error
	source.ExpectedDirectory, err = os.Stat(work)
	if err != nil {
		t.Fatal(err)
	}
	return source, store, destination
}

func captureFixture(t *testing.T) (Source, Capsule, string, []byte) {
	t.Helper()
	source, store, destination := sourceFixture(t)
	capsule, err := Capture(context.Background(), store, source, allow)
	if err != nil {
		t.Fatal("capture", err)
	}
	raw, err := os.ReadFile(capsule.Path)
	if err != nil {
		t.Fatal(err)
	}
	return source, capsule, destination, raw
}

func TestCheckpointPreservesNonGitWorkAndNativeAccounting(t *testing.T) {
	source, capsule, destination, raw := captureFixture(t)
	if bytes.Contains(raw, []byte("unrelated-credential-fixture")) || bytes.Contains(raw, []byte("UNRELATED_NATIVE_HISTORY")) {
		t.Fatal("capsule copied unrelated native account state")
	}
	imported, err := Import(context.Background(), destination, capsule.Receipt, bytes.NewReader(raw), Limits{}, allow)
	if err != nil {
		t.Fatal("import", err)
	}
	for _, name := range []string{"src/main.txt", "run.sh", "untracked.txt", "empty-directory"} {
		before, err := os.Stat(filepath.Join(source.Directory, name))
		if err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(filepath.Join(imported.Workspace, name))
		if err != nil {
			t.Fatal(err)
		}
		if before.Mode().Perm() != after.Mode().Perm() || !before.ModTime().Equal(after.ModTime()) {
			t.Fatal("lost mode or mtime", name, before, after)
		}
		if !before.IsDir() {
			a, _ := os.ReadFile(filepath.Join(source.Directory, name))
			b, _ := os.ReadFile(filepath.Join(imported.Workspace, name))
			if !bytes.Equal(a, b) {
				t.Fatal("lost unfinished file", name)
			}
		}
	}
	goalData, err := os.ReadFile(filepath.Join(imported.Context, "accounting.json"))
	if err != nil {
		t.Fatal(err)
	}
	var goal Accounting
	if err = json.Unmarshal(goalData, &goal); err != nil || !reflect.DeepEqual(goal, source.Accounting) {
		t.Fatal("goal identity/scope/accounting changed", err)
	}
	if goal.RemainingBudget() == nil || *goal.RemainingBudget() != 880 {
		t.Fatal("original allowance reset", goal.RemainingBudget())
	}
	if imported.Receipt != capsule.Receipt {
		t.Fatal("import changed original task binding")
	}
	recovered, err := VerifyImported(context.Background(), destination, capsule.Receipt, Limits{}, allow)
	if err != nil || !reflect.DeepEqual(recovered, imported) {
		t.Fatal("lost prepare reply could not be reconciled from disk", recovered, err)
	}
	entries, err := os.ReadDir(destination)
	if err != nil || len(entries) != 1 || entries[0].Name() != capsule.Receipt.SHA256 {
		t.Fatal("partial import was published", entries, err)
	}
	// Retrying an import cannot overwrite a workspace that might already be used.
	if err = os.WriteFile(filepath.Join(imported.Workspace, "untracked.txt"), []byte("destination progress"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Import(context.Background(), destination, capsule.Receipt, bytes.NewReader(raw), Limits{}, allow); !errors.Is(err, os.ErrExist) {
		t.Fatal("retry replaced an existing execution workspace", err)
	}
	after, _ := os.ReadFile(filepath.Join(imported.Workspace, "untracked.txt"))
	if string(after) != "destination progress" {
		t.Fatal("import retry lost destination work")
	}
	if _, err = VerifyImported(context.Background(), destination, capsule.Receipt, Limits{}, allow); err == nil {
		t.Fatal("changed execution workspace looked like untouched pre-start context")
	}
}

func TestCheckpointPreservesStagedDirtyIgnoredAndUntrackedGitFiles(t *testing.T) {
	source, store, destination := sourceFixture(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-C", source.Directory}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return string(out)
	}
	run("init")
	run("add", ".")
	run("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "initial")
	if err = os.WriteFile(filepath.Join(source.Directory, "src/main.txt"), []byte("staged change\n"), 0640); err != nil {
		t.Fatal(err)
	}
	run("add", "src/main.txt")
	if err = os.WriteFile(filepath.Join(source.Directory, "src/main.txt"), []byte("staged plus unfinished dirty change\n"), 0640); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source.Directory, ".gitignore"), []byte("ignored-progress.bin\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source.Directory, "ignored-progress.bin"), []byte{0, 1, 2, 255}, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source.Directory, "new-file.txt"), []byte("new work"), 0600); err != nil {
		t.Fatal(err)
	}
	before := run("status", "--porcelain=v1", "--untracked-files=all")
	source.ExpectedDirectory, _ = os.Stat(source.Directory)
	capsule, err := Capture(context.Background(), store, source, allow)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(capsule.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	imported, err := Import(context.Background(), destination, capsule.Receipt, file, Limits{}, allow)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(git, "-C", imported.Workspace, "status", "--porcelain=v1", "--untracked-files=all")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	after, err := cmd.CombinedOutput()
	if err != nil || string(after) != before {
		t.Fatal("copied clean commit instead of actual Git work/index", before, string(after), err)
	}
	ignored, err := os.ReadFile(filepath.Join(imported.Workspace, "ignored-progress.bin"))
	if err != nil || !bytes.Equal(ignored, []byte{0, 1, 2, 255}) {
		t.Fatal("ignored unfinished artifact lost", err)
	}
}

func TestCheckpointRefusesChangedSourceMissingAuthorityAndAccountHomeOverlap(t *testing.T) {
	for _, kind := range []string{"changed-file", "new-file", "wrong-root", "revoked", "native-home", "store-overlap", "budget-change", "objective-change", "wrong-thread", "partial-rollout", "entry-limit", "byte-limit"} {
		t.Run(kind, func(t *testing.T) {
			source, store, _ := sourceFixture(t)
			guardErr := errors.New("source freeze revoked")
			changed := false
			assert := func() error {
				if kind == "revoked" {
					return guardErr
				}
				files, _ := filepath.Glob(filepath.Join(store, ".capture-*"))
				if len(files) > 0 && !changed {
					changed = true
					if kind == "changed-file" {
						if err := os.WriteFile(filepath.Join(source.Directory, "untracked.txt"), []byte("changed behind checkpoint"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if kind == "new-file" {
						if err := os.WriteFile(filepath.Join(source.Directory, "appeared.txt"), []byte("late write"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
				return nil
			}
			switch kind {
			case "wrong-root":
				source.ExpectedDirectory, _ = os.Stat(t.TempDir())
			case "native-home":
				source.NativeHome = source.Directory
			case "store-overlap":
				store = filepath.Join(source.Directory, "checkpoints")
				if err := os.Mkdir(store, 0700); err != nil {
					t.Fatal(err)
				}
			case "budget-change":
				source.Accounting.Current.Budget = new(int64)
				*source.Accounting.Current.Budget = 5000
			case "objective-change":
				source.Accounting.Current.Objective = "Replace the task"
			case "wrong-thread":
				source.Binding.Thread = "another-thread"
			case "partial-rollout":
				if err := os.WriteFile(filepath.Join(source.NativeHome, filepath.FromSlash(source.Rollout)), []byte(`{"type":"session_meta","payload":`), 0600); err != nil {
					t.Fatal(err)
				}
			case "entry-limit":
				source.Limits.Entries = 1
			case "byte-limit":
				source.Limits = Limits{Bytes: 32, FileBytes: 32, Entries: 100}
			}
			if _, err := Capture(context.Background(), store, source, assert); err == nil {
				t.Fatal("invalid source was sealed", kind)
			}
			files, err := os.ReadDir(store)
			if err != nil || len(files) != 0 {
				t.Fatal("failed capture left a published/partial capsule", files, err)
			}
		})
	}
}

type archiveItem struct {
	header tar.Header
	data   []byte
}

func unpackTest(t *testing.T, raw []byte) []archiveItem {
	t.Helper()
	reader := tar.NewReader(bytes.NewReader(raw))
	var result []archiveItem
	for {
		h, err := reader.Next()
		if err == io.EOF {
			return result
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, archiveItem{*h, b})
	}
}
func repackTest(t *testing.T, items []archiveItem, receipt Receipt) ([]byte, Receipt) {
	t.Helper()
	var data bytes.Buffer
	writer := tar.NewWriter(&data)
	for _, item := range items {
		h := item.header
		h.Size = int64(len(item.data))
		if err := writer.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(item.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	receipt.SHA256 = digest(data.Bytes())
	receipt.Bytes = int64(data.Len())
	receipt.ManifestSHA256 = digest(items[0].data)
	return data.Bytes(), receipt
}

func TestCheckpointImportRejectsTamperingTraversalLinksAndScopeSubstitution(t *testing.T) {
	_, capsule, _, raw := captureFixture(t)
	for _, kind := range []string{"corrupt-body", "truncate", "trailing", "scope", "manifest", "file-digest", "traversal", "absolute", "symlink", "hardlink", "duplicate", "unknown-goal-field", "changed-goal", "changed-budget", "wrong-rollout"} {
		t.Run(kind, func(t *testing.T) {
			items := unpackTest(t, raw)
			expected := capsule.Receipt
			input := append([]byte(nil), raw...)
			var manifest Manifest
			if err := json.Unmarshal(items[0].data, &manifest); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "corrupt-body":
				input[len(input)/2] ^= 1
			case "truncate":
				input = input[:len(input)-700]
			case "trailing":
				input = append(input, []byte("unexpected trailing data")...)
			case "scope":
				expected.Binding.ScopeSHA256 = strings.Repeat("f", 64)
			case "manifest":
				items[0].data = append(items[0].data, []byte(` {}`)...)
			case "file-digest":
				items[len(items)-1].data = bytes.Repeat([]byte("x"), len(items[len(items)-1].data))
			case "traversal", "absolute", "symlink", "hardlink", "duplicate":
				i := len(items) - 1
				switch kind {
				case "traversal":
					manifest.Entries[i-1].Name = "workspace/../../escaped"
					items[i].header.Name = manifest.Entries[i-1].Name
				case "absolute":
					manifest.Entries[i-1].Name = "/escaped"
					items[i].header.Name = "/escaped"
				case "symlink":
					items[i].header.Typeflag = tar.TypeSymlink
					items[i].header.Linkname = "../../outside"
					items[i].data = nil
				case "hardlink":
					items[i].header.Typeflag = tar.TypeLink
					items[i].header.Linkname = "../../outside"
					items[i].data = nil
				case "duplicate":
					manifest.Entries[i-1].Name = manifest.Entries[i-2].Name
					items[i].header.Name = manifest.Entries[i-1].Name
				}
				items[0].data, _ = json.Marshal(manifest)
			case "unknown-goal-field", "changed-goal", "changed-budget":
				var goal map[string]any
				if err := json.Unmarshal(items[1].data, &goal); err != nil {
					t.Fatal(err)
				}
				current := goal["current"].(map[string]any)
				if kind == "unknown-goal-field" {
					goal["overwrite_original_task"] = true
				}
				if kind == "changed-goal" {
					current["objective"] = "Drop required tests"
				}
				if kind == "changed-budget" {
					current["tokenBudget"] = float64(999999)
				}
				items[1].data, _ = json.Marshal(goal)
				manifest.AccountingSHA256 = digest(items[1].data)
				manifest.Entries[0].SHA256 = manifest.AccountingSHA256
				manifest.Entries[0].Bytes = int64(len(items[1].data))
				expected.AccountingSHA256 = manifest.AccountingSHA256
				items[0].data, _ = json.Marshal(manifest)
			case "wrong-rollout":
				items[2].data = []byte("{\"type\":\"session_meta\",\"payload\":{\"id\":\"wrong-thread\"}}\n")
				manifest.Entries[1].Bytes = int64(len(items[2].data))
				manifest.Entries[1].SHA256 = digest(items[2].data)
				items[0].data, _ = json.Marshal(manifest)
			}
			if kind != "corrupt-body" && kind != "truncate" && kind != "trailing" && kind != "scope" {
				input, expected = repackTest(t, items, expected)
			}
			destination := t.TempDir()
			if err := os.Chmod(destination, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := Import(context.Background(), destination, expected, bytes.NewReader(input), Limits{}, allow); err == nil {
				t.Fatal("invalid capsule was admitted", kind)
			}
			files, err := os.ReadDir(destination)
			if err != nil || len(files) != 0 {
				t.Fatal("failed import published or retained partial work", files, err)
			}
		})
	}
}

func TestOriginalBudgetAccountingAcrossContinuationAndExhaustion(t *testing.T) {
	source, _, _ := sourceFixture(t)
	a := source.Accounting
	b := source.Binding
	a.PriorTokens, a.PriorSeconds = a.Current.Tokens, a.Current.Seconds
	a.Generation = 1
	a.PreviousCheckpoint = strings.Repeat("e", 64)
	a.Current.Created++
	a.Current.Tokens = 200
	a.Current.Seconds = 50
	remaining := *a.Original.Budget - a.PriorTokens
	a.Current.Budget = &remaining
	b.CurrentGoal = a.Current.id()
	raw, _ := json.Marshal([]any{b.Thread, b.CurrentGoal, digest([]byte(a.Current.Objective))})
	b.NativeRevision = digest(raw)
	if !a.valid(b) || a.RemainingBudget() == nil || *a.RemainingBudget() != 680 {
		t.Fatal("continuation reset original accounting", a)
	}
	wrong := int64(1000)
	a.Current.Budget = &wrong
	if a.valid(b) {
		t.Fatal("destination got another full budget")
	}
	a.Current.Budget = &remaining
	a.Current.Tokens = 10000
	if !a.valid(b) || *a.RemainingBudget() != 0 {
		t.Fatal("exhausted native usage became a fresh allowance")
	}
	a.PriorTokens = math.MaxInt64
	a.Current.Tokens = math.MaxInt64
	if a.valid(b) || *a.RemainingBudget() != 0 {
		t.Fatal("usage overflow produced available budget")
	}
}

func TestContinuationLineageDoesNotInferIdentityFromHostClock(t *testing.T) {
	source, _, _ := sourceFixture(t)
	for _, created := range []int64{source.Accounting.Original.Created, source.Accounting.Original.Created - 2} {
		a := source.Accounting
		b := source.Binding
		a.Generation = 1
		a.PreviousCheckpoint = strings.Repeat("e", 64)
		a.PriorTokens = a.Current.Tokens
		a.PriorSeconds = a.Current.Seconds
		a.Current.Created = created
		a.Current.Tokens = 10
		a.Current.Seconds = 3
		remaining := *a.Original.Budget - a.PriorTokens
		a.Current.Budget = &remaining
		b.CurrentGoal = a.Current.id()
		raw, _ := json.Marshal([]any{b.Thread, b.CurrentGoal, digest([]byte(a.Current.Objective))})
		b.NativeRevision = digest(raw)
		if !a.valid(b) || *a.RemainingBudget() != 870 {
			t.Fatal("same-second/skewed native goal lost prior usage", created, a)
		}
		a.PreviousCheckpoint = ""
		if a.valid(b) {
			t.Fatal("continuation accepted without retained checkpoint linkage")
		}
	}
}

func TestReadinessReconciliationRefusesTamperingAndRevocation(t *testing.T) {
	_, capsule, _, raw := captureFixture(t)
	for _, kind := range []string{"manifest", "receipt", "goal", "rollout", "new-file", "extra-context", "extra-root", "workspace-link", "context-link", "mode", "mtime", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			destination := t.TempDir()
			if err := os.Chmod(destination, 0700); err != nil {
				t.Fatal(err)
			}
			imported, err := Import(context.Background(), destination, capsule.Receipt, bytes.NewReader(raw), Limits{}, allow)
			if err != nil {
				t.Fatal(err)
			}
			assert := allow
			switch kind {
			case "manifest", "receipt":
				if err = os.WriteFile(filepath.Join(imported.Directory, kind+".json"), []byte(`{}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "goal":
				if err = os.WriteFile(filepath.Join(imported.Context, "accounting.json"), []byte(`{}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "rollout":
				if err = os.WriteFile(filepath.Join(imported.Context, "rollout.jsonl"), []byte("wrong"), 0600); err != nil {
					t.Fatal(err)
				}
			case "new-file":
				if err = os.WriteFile(filepath.Join(imported.Workspace, "appeared"), []byte("new"), 0600); err != nil {
					t.Fatal(err)
				}
			case "extra-context", "extra-root":
				dir := imported.Directory
				if kind == "extra-context" {
					dir = imported.Context
				}
				if err = os.WriteFile(filepath.Join(dir, "unexpected"), []byte("extra"), 0600); err != nil {
					t.Fatal(err)
				}
			case "workspace-link", "context-link":
				dir := imported.Workspace
				if kind == "context-link" {
					dir = imported.Context
				}
				if err = os.Rename(dir, dir+"-retained"); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink(dir+"-retained", dir); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err = os.Chmod(filepath.Join(imported.Workspace, "run.sh"), 0600); err != nil {
					t.Fatal(err)
				}
			case "mtime":
				if err = os.Chtimes(filepath.Join(imported.Workspace, "run.sh"), time.Unix(1, 0), time.Unix(1, 0)); err != nil {
					t.Fatal(err)
				}
			case "revoked":
				assert = func() error { return errors.New("handoff fence revoked") }
			}
			if _, err = VerifyImported(context.Background(), destination, capsule.Receipt, Limits{}, assert); err == nil {
				t.Fatal("tampered/revoked prepared input was accepted", kind)
			}
		})
	}
}
