package recovery

import (
	"crypto/hmac"
	"net/url"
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
	return workSourceMAC(key, []any{"webmux/claude-transport-checkpoint/v1", hostSession, event.SessionID, event.PromptID,
		inputs.route, inputs.authToken, inputs.apiKey})
}
