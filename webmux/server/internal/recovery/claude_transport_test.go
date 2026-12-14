package recovery

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeTransportProofRequiresMatchingPromptAndEnvironment(t *testing.T) {
	environment := map[string]string{
		"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST": "1",
		"ANTHROPIC_BASE_URL":                   "https://provider.invalid/mock",
		"ANTHROPIC_AUTH_TOKEN":                 "fixture-api-token",
		"HTTPS_PROXY":                          "http://proxy.invalid:8080",
		"NO_PROXY":                             "localhost",
	}
	read := func(values map[string]string) claudeTransportInputs {
		return readClaudeTransportInputs(func(name string) (string, bool) {
			value, ok := values[name]
			return value, ok
		})
	}
	event := claudeSessionObservation{SessionID: "8e412a5f-2930-4f0d-ab35-36bb4518fbd3", PromptID: "prompt-1"}
	token := strings.Repeat("a", 32)
	launch := read(environment)
	hookEnvironment := maps.Clone(environment)
	delete(hookEnvironment, "ANTHROPIC_AUTH_TOKEN")
	witness := read(hookEnvironment).witness(token, event)
	proof := launch.attest("fixture-key", "session-one", token, witness, event)
	if !validBootDigest(witness) || !validBootDigest(proof) || proof == witness {
		t.Fatal("matching launch and hook did not produce distinct proofs")
	}
	if launch.attest("fixture-key", "session-two", token, witness, event) == proof {
		t.Fatal("proof could be reused by another WebMux session")
	}
	event.PromptID = "prompt-2"
	if launch.attest("fixture-key", "session-one", token, witness, event) != "" {
		t.Fatal("received a proof for a different prompt")
	}
	event.PromptID = "prompt-1"

	for _, input := range []string{
		"ANTHROPIC_BASE_URL", "ANTHROPIC_CUSTOM_HEADERS",
		"HTTPS_PROXY", "http_proxy", "ALL_PROXY", "NO_PROXY", "no_proxy",
	} {
		t.Run(input, func(t *testing.T) {
			changed := maps.Clone(environment)
			changed[input] += "changed"
			got := launch.attest("fixture-key", "session-one", token, read(changed).witness(token, event), event)
			if got != "" {
				t.Fatal("received a proof with a different transport input")
			}
		})
	}
	changedCredential := maps.Clone(environment)
	changedCredential["ANTHROPIC_AUTH_TOKEN"] = "replacement-fixture-token"
	if different := read(changedCredential).attest("fixture-key", "session-one", token, witness, event); different == "" || different == proof {
		t.Fatal("the launch credential was not bound to the checkpoint")
	}
	if read(hookEnvironment).attest("fixture-key", "session-one", token, witness, event) != "" {
		t.Fatal("issued a checkpoint proof without a launch credential")
	}
	for _, input := range []string{"CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_CLIENT_KEY", "NODE_EXTRA_CA_CERTS"} {
		changed := maps.Clone(environment)
		changed[input] = "unsupported-input"
		if got := read(changed); len(got.route) != 0 {
			t.Fatalf("unsupported connection input accepted: %s", input)
		}
	}

	before := &TaskCheckpoint{Provider: "claude", Scope: "turn", Status: "in-progress",
		Reason: claudePromptPendingReason, ClaudeTransportProof: proof}
	signed := sealTaskCheckpoint(before, "fixture-key")
	raw, err := json.Marshal(signed)
	if err != nil || !authenticTaskCheckpoint(signed, "fixture-key") || !strings.Contains(string(raw), proof) {
		t.Fatal("checkpoint did not retain the authenticated proof")
	}
	for _, value := range environment {
		if len(value) > 1 && strings.Contains(string(raw), value) {
			t.Fatal("checkpoint contains a raw transport input")
		}
	}
	signed.ClaudeTransportProof = strings.Repeat("f", 64)
	if authenticTaskCheckpoint(signed, "fixture-key") {
		t.Fatal("changing the transport proof preserved the signature")
	}
}

func TestClaudeTaskPreflightChecksTransportBeforeNativeLaunch(t *testing.T) {
	for _, name := range []string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_MANTLE",
		"CLAUDE_CODE_CLIENT_CERT", "CLAUDE_CODE_CLIENT_KEY", "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE",
		"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_TLS_REJECT_UNAUTHORIZED", "ANTHROPIC_API_KEY",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "1")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:32080/provider")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "fixture-credential")
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("WEBMUX_RECOVERY_SESSION", "fixture-webmux-session")
	t.Setenv("WEBMUX_RECOVERY_KEY", "fixture-key")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := readNativeExecutable(t.Context(), binary)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	session := "8e412a5f-2930-4f0d-ab35-36bb4518fbd3"
	source := filepath.Join(cwd, session+".jsonl")
	activity := Activity{CLI: "claude", CLIVersion: claudeTaskObservationVersion,
		NativeSessionID: session, NativeStateFile: source, NativeEvidence: "native-hook", Cwd: cwd,
		Configuration: &NativeConfiguration{Version: 2, Roots: map[string]string{"HOME": cwd}, Executable: identity}}
	checkpoint := &TaskCheckpoint{Provider: "claude", NativeSessionID: session, TaskID: "prompt-1",
		Status: "in-progress", Scope: "turn", Reason: claudePromptPendingReason, SourceFile: source,
		SourceBytes: 100, BoundaryOffset: 50, Sequence: 1, SourceDigest: strings.Repeat("a", 64)}
	key, id := os.Getenv("WEBMUX_RECOVERY_KEY"), os.Getenv("WEBMUX_RECOVERY_SESSION")
	checkpoint.ClaudeTransportProof = readClaudeTransportInputs(os.LookupEnv).checkpointProof(key, id, session, checkpoint.TaskID)
	request := NativeResume{Activity: activity, Task: sealTaskCheckpoint(checkpoint, key)}
	assertRefusal := func(want error) {
		t.Helper()
		if args, err := prepareNativeResumeContext(t.Context(), request); len(args) != 0 || !errors.Is(err, want) {
			t.Fatalf("preflight returned %v, %v; want refusal %v", args, err, want)
		}
	}
	// A matching route alone cannot authorize launch.
	assertRefusal(errClaudeLaunchPolicy)
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:32081")
	assertRefusal(errClaudeTransportChanged)
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "different-fixture-credential")
	assertRefusal(errClaudeTransportChanged)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "fixture-credential")
	t.Setenv("WEBMUX_RECOVERY_SESSION", "another-webmux-session")
	assertRefusal(errClaudeTransportChanged)
	t.Setenv("WEBMUX_RECOVERY_SESSION", id)
	request.Task.Signature = "untrusted"
	assertRefusal(errClaudeTransportUnavailable)
	checkpoint.ClaudeTransportProof = ""
	request.Task = sealTaskCheckpoint(checkpoint, key)
	assertRefusal(errClaudeTransportUnavailable)
}
