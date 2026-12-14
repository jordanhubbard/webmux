//go:build linux || darwin

package recovery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestClaudePolicyInputsCompareTheActiveModeAndSettings(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	project := t.TempDir()
	cwd := filepath.Join(project, "work", "nested")
	projectSettings := filepath.Join(project, ".claude")
	for _, directory := range []string{cwd, projectSettings} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	user := filepath.Join(config, "settings.json")
	original := []byte(`{"permissions":{"deny":["Bash(echo unit-protected)"]}}`)
	if err := os.WriteFile(user, original, 0600); err != nil {
		t.Fatal(err)
	}
	activity := Activity{Cwd: cwd, Argv: []string{"claude", "--permission-mode", "acceptEdits"}}
	task := &TaskCheckpoint{NativeSessionID: "fixture-native", TaskID: "fixture-prompt", ClaudePermissionMode: "acceptEdits"}
	digest := readClaudeSettingsInputs(cwd, activity.Argv).digest
	if digest == "" {
		t.Fatal("could not capture the fixture settings")
	}
	task.ClaudeSettingsProof = claudeSettingsProof("fixture-key", "fixture-session", task.NativeSessionID, task.TaskID, digest)
	check := func(want error) {
		t.Helper()
		if err := verifyClaudePolicyInputs("fixture-session", "fixture-key", activity, task); !errors.Is(err, want) {
			t.Fatalf("policy comparison returned %v, want %v", err, want)
		}
	}
	check(nil)
	task.ClaudePermissionMode = "plan"
	check(errClaudePermissionModeChanged)
	task.ClaudePermissionMode = "acceptEdits"
	local := filepath.Join(projectSettings, "settings.local.json")
	if err := os.WriteFile(local, original, 0600); err != nil {
		t.Fatal(err)
	}
	check(errClaudeSettingsChanged)
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	check(nil)
	if err := os.Rename(user, user+".retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(user+".retained", user); err != nil {
		t.Fatal(err)
	}
	check(errClaudeSettingsChanged)
}

func TestClaudeSettingsFileDigestTracksManagedFiles(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	cwd, managed := t.TempDir(), t.TempDir()
	digest := func() string { return readClaudeSettingsFileInputs(cwd, managed, nil).digest }
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"permissions":{"deny":["Bash(echo fixture)"]}}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dropins := filepath.Join(managed, "managed-settings.d")
	if err := os.Mkdir(dropins, 0700); err != nil {
		t.Fatal(err)
	}
	original := digest()
	if original == "" {
		t.Fatal("could not capture an empty managed directory")
	}
	write(filepath.Join(dropins, ".hidden.json"))
	write(filepath.Join(dropins, "notes.txt"))
	if digest() != original {
		t.Fatal("ignored files altered the fingerprint")
	}
	for _, path := range []string{
		filepath.Join(managed, "managed-settings.json"),
		filepath.Join(managed, "managed-mcp.json"),
		filepath.Join(dropins, "10-site.json"),
	} {
		write(path)
		if got := digest(); got == "" || got == original {
			t.Fatalf("managed file %s did not alter the fingerprint", filepath.Base(path))
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if digest() != original {
			t.Fatalf("removing %s did not restore the initial fingerprint", filepath.Base(path))
		}
	}
	if err := os.Symlink(filepath.Join(dropins, ".hidden.json"), filepath.Join(dropins, "20-linked.json")); err != nil {
		t.Fatal(err)
	}
	if digest() != "" {
		t.Fatal("a symlinked managed input was treated as verified")
	}
}

func TestClaudeSettingsMCPProofIgnoresUnrelatedProfileActivity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "custom"))
	cwd, managed := t.TempDir(), t.TempDir()
	profile := filepath.Join(home, ".claude.json")
	projectMCP := filepath.Join(cwd, ".mcp.json")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	digest := func() string { return readClaudeSettingsFileInputs(cwd, managed, nil).digest }
	write(profile, `{"numStartups":5,"projects":{"/test":{"hasTrustDialogAccepted":true,"lastCost":4}}}`)
	original := digest()
	if original == "" {
		t.Fatal("could not fingerprint the fixture profile")
	}
	write(profile, `{"numStartups":6,"projects":{"/test":{"hasTrustDialogAccepted":true,"lastCost":12}}}`)
	if digest() != original {
		t.Fatal("unrelated profile activity changed the settings fingerprint")
	}
	write(projectMCP, `{"mcpServers":{"fixture":{"type":"http","url":"http://127.0.0.1"}}}`)
	if got := digest(); got == original || got == "" {
		t.Fatal("adding project MCP configuration did not change the settings fingerprint")
	}
	if err := os.Remove(projectMCP); err != nil {
		t.Fatal(err)
	}
	write(profile, `{"numStartups":6,"projects":{"/test":{"hasTrustDialogAccepted":true,"enabledMcpjsonServers":["fixture"]}}}`)
	if got := digest(); got == original || got == "" {
		t.Fatal("a project MCP approval change did not change the settings fingerprint")
	}
	write(profile, `{"projects":[]}`)
	if digest() != "" {
		t.Fatal("a malformed project profile was treated as verified")
	}
}

func TestClaudeManagedPolicyHelperIsDetectedOnlyInSettings(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	cwd, managed := t.TempDir(), t.TempDir()
	dropins := filepath.Join(managed, "managed-settings.d")
	if err := os.Mkdir(dropins, 0700); err != nil {
		t.Fatal(err)
	}
	set := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const helper = `{"policyHelper":{"path":"/private/fixture-policy"}}`
	set(filepath.Join(managed, "managed-mcp.json"), helper)
	inputs := readClaudeSettingsFileInputs(cwd, managed, nil)
	if inputs.digest == "" || inputs.policyHelper {
		t.Fatal("an MCP file was interpreted as a managed settings helper declaration")
	}
	settings := filepath.Join(dropins, "10-policy.json")
	set(settings, helper)
	inputs = readClaudeSettingsFileInputs(cwd, managed, nil)
	if inputs.digest == "" || !inputs.policyHelper {
		t.Fatal("the managed helper declaration was not recorded")
	}
	set(settings, `{"policyHelper":null}`)
	inputs = readClaudeSettingsFileInputs(cwd, managed, nil)
	if inputs.digest == "" || inputs.policyHelper {
		t.Fatal("an unset managed helper was treated as active")
	}
	set(settings, "null")
	if inputs = readClaudeSettingsFileInputs(cwd, managed, nil); inputs.digest != "" {
		t.Fatal("a non-object managed settings input was treated as verified")
	}
}
