package recovery

import (
	"crypto/hmac"
	"errors"
	"net/url"
	"os"
	"strings"
)

// Only the explicitly host-managed HTTP API transport can be compared using
// these inputs. TLS files and cloud-provider credentials need separate evidence.
type claudeTransportInputs struct {
	route     map[string]string
	authToken string
	apiKey    string
}

func readClaudeTransportInputs(lookup func(string) (string, bool)) claudeTransportInputs {
	route := make(map[string]string)
	total := 0
	for _, name := range []string{
		"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST",
		"ANTHROPIC_BASE_URL", "ANTHROPIC_CUSTOM_HEADERS",
		"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy",
		"CLAUDE_CODE_PROXY_RESOLVES_HOSTS",
	} {
		value, present := lookup(name)
		if present {
			total += len(value)
			if total > 32<<10 {
				return claudeTransportInputs{}
			}
			route[name] = value
		}
	}
	if route["CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST"] != "1" {
		return claudeTransportInputs{}
	}
	endpoint, err := url.Parse(route["ANTHROPIC_BASE_URL"])
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Hostname() == "" ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return claudeTransportInputs{}
	}
	for _, name := range []string{
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_MANTLE",
		"CLAUDE_CODE_CLIENT_CERT", "CLAUDE_CODE_CLIENT_KEY", "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE",
		"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_TLS_REJECT_UNAUTHORIZED",
	} {
		if value, _ := lookup(name); value != "" {
			return claudeTransportInputs{}
		}
	}
	authToken, _ := lookup("ANTHROPIC_AUTH_TOKEN")
	apiKey, _ := lookup("ANTHROPIC_API_KEY")
	if total+len(authToken)+len(apiKey) > 32<<10 {
		return claudeTransportInputs{}
	}
	return claudeTransportInputs{route: route, authToken: authToken, apiKey: apiKey}
}

func (inputs claudeTransportInputs) canAttest() bool {
	return len(inputs.route) != 0 && (inputs.authToken == "") != (inputs.apiKey == "")
}

// The stock hook environment omits the provider credentials. It independently
// witnesses the route, while the wrapper binds the credential it supplied.
func (inputs claudeTransportInputs) witness(token string, event claudeSessionObservation) string {
	if len(inputs.route) == 0 || !sourceOpaque(token) {
		return ""
	}
	return workSourceMAC(token, []any{"webmux/claude-transport-witness/v1", event.SessionID, event.PromptID, inputs.route})
}

func (inputs claudeTransportInputs) attest(key, hostSession, token, witness string, event claudeSessionObservation) string {
	if !inputs.canAttest() || key == "" || hostSession == "" || !validBootDigest(witness) ||
		!hmac.Equal([]byte(witness), []byte(inputs.witness(token, event))) {
		return ""
	}
	return inputs.checkpointProof(key, hostSession, event.SessionID, event.PromptID)
}

func (inputs claudeTransportInputs) checkpointProof(key, hostSession, nativeSession, prompt string) string {
	if !inputs.canAttest() || key == "" || hostSession == "" {
		return ""
	}
	return workSourceMAC(key, []any{"webmux/claude-transport-checkpoint/v1", hostSession, nativeSession, prompt,
		inputs.route, inputs.authToken, inputs.apiKey})
}

var (
	errClaudeTransportUnavailable = errors.New("Claude continuation requires an authenticated original transport checkpoint")
	errClaudeTransportChanged     = errors.New("Claude provider transport changed or could not be verified; recover manually")
	errClaudeLaunchPolicy         = errors.New("Claude launch policy could not be verified for automatic continuation; recover manually")
)

func verifyClaudeLaunchTransport(hostSession, key string, activity Activity, task *TaskCheckpoint) error {
	version, _, _ := strings.Cut(activity.CLIVersion, " ")
	if task == nil || hostSession == "" || key == "" || activity.CLI != "claude" || activity.NativeEvidence != "native-hook" ||
		version != claudeTaskObservationVersion || activity.Configuration == nil || activity.Configuration.Version != 2 ||
		activity.Configuration.Validate("claude") != nil || activity.Configuration.ManualReason != "" ||
		task.ClaudeTransportProof == "" || task.Validate() != nil || task.NativeSessionID != activity.NativeSessionID ||
		task.SourceFile != activity.NativeStateFile || !authenticTaskCheckpoint(task, key) {
		return errClaudeTransportUnavailable
	}
	expected := readClaudeTransportInputs(os.LookupEnv).checkpointProof(key, hostSession, task.NativeSessionID, task.TaskID)
	if !hmac.Equal([]byte(task.ClaudeTransportProof), []byte(expected)) {
		return errClaudeTransportChanged
	}
	return nil
}

// A matching transport does not verify the settings, extensions or permissions
// that the replacement CLI would load. Keep this check ahead of native probes.
func preflightClaudeTask(hostSession, key string, activity Activity, task *TaskCheckpoint) error {
	if err := verifyClaudeLaunchTransport(hostSession, key, activity, task); err != nil {
		return err
	}
	if err := verifyClaudePolicyInputs(hostSession, key, activity, task); err != nil {
		return err
	}
	return errClaudeLaunchPolicy
}
