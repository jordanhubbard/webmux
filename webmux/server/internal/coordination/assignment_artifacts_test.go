package coordination

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/gitobserve"
)

func artifactRepositoryFixture(t *testing.T) (string, MemberInput, []byte) {
	t.Helper()
	repo := repositoryFixture(t)
	// Match the inspector's isolated Git environment on every platform, even
	// when the runner's global config would check text out with CRLF endings.
	gitFixture(t, repo, "config", "core.autocrlf", "false")
	data := []byte("explicitly provisioned work input\n")
	manifest, err := json.Marshal(map[string]any{"contract": "webmux-work-inputs/v1", "files": []any{map[string]any{"path": "artifacts/input.dat", "bytes": len(data), "sha256": digest(data)}}})
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{".gitignore": []byte("artifacts/\n"), ".webmux/work-inputs.json": manifest} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	gitFixture(t, repo, "add", ".gitignore", ".webmux/work-inputs.json")
	gitFixture(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-m", "Declare required local artifact")
	binding, err := InspectRepository(repositoryContext(t), repo)
	if err != nil {
		t.Fatal(err)
	}
	input := membersFixture()[0]
	input.Project = binding
	return repo, input, data
}

func TestWorkArtifactManifestUsesFrozenCommitAndSeparatesLegacyProof(t *testing.T) {
	repo, input, data := artifactRepositoryFixture(t)
	provisionArtifact(t, repo, data)
	initial, err := InspectWorkContext(repositoryContext(t), input, repo, true)
	if err != nil {
		t.Fatal(err)
	}
	commit := strings.TrimSpace(gitFixture(t, repo, "rev-parse", "HEAD"))
	legacy := digest([]byte("webmux-committed-input/v1\n" + input.Project.ID + "\n" + commit))
	if legacy == initial.ContextDigest {
		t.Fatal("old artifact-unaware worker can match declared-input proof")
	}
	// Subsequent local build output and edits must not rewrite frozen input
	// requirements. A destination still has to verify the committed declaration.
	if err := os.WriteFile(filepath.Join(repo, workInputManifest), []byte("invalid local draft"), 0600); err != nil {
		t.Fatal(err)
	}
	provisionArtifact(t, repo, []byte("new local build output"))
	frozen, err := InspectSourceWorkContext(repositoryContext(t), input, repo, true)
	if err != nil || frozen.ContextDigest != initial.ContextDigest {
		t.Fatal("source progress replaced frozen artifact declaration", frozen, err)
	}
	// Satisfy the committed artifact requirements so they cannot also cause
	// the destination refusal. The tracked manifest edit remains dirty.
	provisionArtifact(t, repo, data)
	var lastGit atomic.Pointer[gitobserve.Event]
	ctx := gitobserve.WithAdditionalTrace(repositoryContext(t), func(event gitobserve.Event) {
		lastGit.Store(&event)
	})
	if _, err := InspectWorkContext(ctx, input, repo, true); err == nil {
		t.Fatal("dirty destination qualified")
	} else if last := lastGit.Load(); last == nil || last.Phase != "assignment.context-clean" || last.Outcome != "ok" {
		t.Fatalf("destination refusal did not follow a successful status check: %v (last Git event: %+v)", err, last)
	}
}

func TestWorkArtifactManifestRejectsAmbiguousOrUnboundedRequirements(t *testing.T) {
	valid := `{"contract":"webmux-work-inputs/v1","files":[{"path":"input.dat","bytes":0,"sha256":"` + digest(nil) + `"}]}`
	files := []map[string]any{}
	for i := range 33 {
		files = append(files, map[string]any{"path": fmt.Sprintf("file-%d", i), "bytes": 0, "sha256": digest(nil)})
	}
	tooMany, _ := json.Marshal(map[string]any{"contract": "webmux-work-inputs/v1", "files": files})
	total, _ := json.Marshal(map[string]any{"contract": "webmux-work-inputs/v1", "files": []any{
		map[string]any{"path": "first", "bytes": 20 << 20, "sha256": digest(nil)},
		map[string]any{"path": "second", "bytes": 20 << 20, "sha256": digest(nil)},
	}})
	collision, _ := json.Marshal(map[string]any{"contract": "webmux-work-inputs/v1", "files": []any{
		map[string]any{"path": "Input.dat", "bytes": 0, "sha256": digest(nil)},
		map[string]any{"path": "input.dat", "bytes": 0, "sha256": digest(nil)},
	}})
	for name, raw := range map[string]string{
		"file count":            string(tooMany),
		"total bytes":           string(total),
		"case collision":        string(collision),
		"duplicate key":         strings.Replace(valid, `"bytes":0`, `"bytes":1,"bytes":0`, 1),
		"case alias":            strings.Replace(valid, `"bytes":0`, `"Bytes":0`, 1),
		"unknown field":         strings.Replace(valid, `"bytes":0`, `"bytes":0,"download":"https://example.invalid"`, 1),
		"wrong version":         strings.Replace(valid, "inputs/v1", "inputs/v2", 1),
		"trailing data":         valid + `{}`,
		"missing size":          strings.Replace(valid, `"bytes":0,`, "", 1),
		"negative size":         strings.Replace(valid, `"bytes":0`, `"bytes":-1`, 1),
		"large file":            strings.Replace(valid, `"bytes":0`, `"bytes":33554433`, 1),
		"bad hash":              strings.Replace(valid, digest(nil), "wrong", 1),
		"escape":                strings.Replace(valid, "input.dat", "../input.dat", 1),
		"metadata":              strings.Replace(valid, "input.dat", ".git/config", 1),
		"empty list":            `{"contract":"webmux-work-inputs/v1","files":[]}`,
		"oversized declaration": valid + strings.Repeat(" ", 32<<10),
	} {
		t.Run(name, func(t *testing.T) {
			run := func(phase string, _ ...string) (string, error) {
				if phase == "assignment.context-artifact-entry" {
					return "100644 blob " + strings.Repeat("a", 40) + "\t" + workInputManifest, nil
				}
				return raw, nil
			}
			if _, err := inspectWorkArtifacts(context.Background(), t.TempDir(), strings.Repeat("b", 40), false, nil, run); err == nil {
				t.Fatal("unsupported declaration accepted")
			}
		})
	}
}

func TestWorkArtifactFileReadRefusesEscapesSymlinksMutationAndCancellation(t *testing.T) {
	directory := t.TempDir()
	data := []byte("expected input")
	size := int64(len(data))
	file := declaredWorkInput{Path: "input.dat", Bytes: &size, SHA256: digest(data)}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := os.WriteFile(filepath.Join(directory, file.Path), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyWorkInput(context.Background(), root, file); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := verifyWorkInput(ctx, root, file); err == nil {
		t.Fatal("cancelled artifact verification succeeded")
	}
	if err := os.WriteFile(filepath.Join(directory, file.Path), []byte("changed! input"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyWorkInput(context.Background(), root, file); err == nil {
		t.Fatal("same-length corrupt content accepted")
	}
	if err := os.Remove(filepath.Join(directory, file.Path)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(directory, file.Path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := verifyWorkInput(context.Background(), root, file); err == nil {
		t.Fatal("directory accepted as file")
	}
}

func TestWorkArtifactRootAndCommittedEntryMustMatch(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "empty"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	expected, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	other, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"contract":"webmux-work-inputs/v1","files":[{"path":"empty","bytes":0,"sha256":"` + digest(nil) + `"}]}`
	mode := "100644"
	run := func(phase string, _ ...string) (string, error) {
		if phase == "assignment.context-artifact-entry" {
			return mode + " blob " + strings.Repeat("a", 40) + "\t" + workInputManifest, nil
		}
		return raw, nil
	}
	if _, err := inspectWorkArtifacts(context.Background(), directory, strings.Repeat("b", 40), true, expected, run); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectWorkArtifacts(context.Background(), directory, strings.Repeat("b", 40), true, other, run); err == nil {
		t.Fatal("different opened worktree satisfied original root observation")
	}
	mode = "120000"
	if _, err := inspectWorkArtifacts(context.Background(), directory, strings.Repeat("b", 40), false, nil, run); err == nil {
		t.Fatal("committed symlink declaration accepted")
	}
}

func TestWorkArtifactManifestByteLimitIncludesCommittedWhitespace(t *testing.T) {
	repo, input, data := artifactRepositoryFixture(t)
	provisionArtifact(t, repo, data)
	file := filepath.Join(repo, workInputManifest)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, []byte(strings.Repeat("\n", 32<<10))...)
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, repo, "add", workInputManifest)
	gitFixture(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-m", "Oversized padded declaration")
	if _, err := InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("committed declaration exceeded its byte limit through trimmed whitespace")
	}
}

func provisionArtifact(t *testing.T, repo string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(repo, "artifacts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "artifacts/input.dat"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestWorkContextRequiresDeclaredArtifactOnEachExecutionHost(t *testing.T) {
	// A native Windows runner can normalize checkout text through global Git
	// configuration. Fixture construction must agree with sterile inspection.
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, []byte("[core]\n\tautocrlf = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	repo, input, data := artifactRepositoryFixture(t)
	if _, err := InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("missing declared artifact was treated as ready")
	}
	provisionArtifact(t, repo, data)
	source, err := InspectWorkContext(repositoryContext(t), input, repo, true)
	if err != nil {
		t.Fatal(err)
	}
	worker := t.TempDir()
	gitFixture(t, repo, "worktree", "add", "--detach", worker, "HEAD")
	input.Project, err = InspectRepository(repositoryContext(t), worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("same commit on another host implied artifact readiness")
	}
	provisionArtifact(t, worker, []byte("wrong local artifact"))
	if _, err := InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("wrong artifact bytes were accepted")
	}
	provisionArtifact(t, worker, data)
	ready, err := InspectWorkContext(repositoryContext(t), input, repo, true)
	if err != nil || ready.ContextDigest != source.ContextDigest {
		t.Fatal("matching provisioned input did not qualify", ready, err)
	}
}
