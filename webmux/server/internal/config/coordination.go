package config

// Saved preferences are migration input only. WebMux is the sole coordination
// provider; an unknown old selection never enables an external launcher.
func normalizeCoordination(c Object) (Object, error) {
	for _, key := range []string{"default_launch_provider", "default_view"} {
		if value, exists := c[key]; exists {
			if _, ok := value.(string); !ok {
				return nil, invalid("Invalid coordination." + key)
			}
		}
	}
	if raw, exists := c["enabled_providers"]; exists {
		switch values := raw.(type) {
		case []string:
		case []any:
			for _, value := range values {
				if _, ok := value.(string); !ok {
					return nil, invalid("coordination.enabled_providers contains a non-string entry")
				}
			}
		default:
			return nil, invalid("coordination.enabled_providers must be a list")
		}
	}
	view := "all"
	if c["default_view"] == "webmux" {
		view = "webmux"
	}
	return Object{"enabled_providers": []string{}, "default_launch_provider": "webmux", "default_view": view}, nil
}

// Runtime settings accept only the current contract. Migration of saved data
// must not make unsupported provider choices appear to succeed through the API.
func validateCoordinationUpdate(c Object) error {
	for key, value := range c {
		switch key {
		case "default_launch_provider":
			if value != "webmux" {
				return invalid("Only WebMux coordination is supported")
			}
		case "default_view":
			if value != "all" && value != "webmux" {
				return invalid("Invalid coordination.default_view")
			}
		case "enabled_providers":
			switch values := value.(type) {
			case []string:
				if len(values) != 0 {
					return invalid("External coordination providers are not supported")
				}
			case []any:
				if len(values) != 0 {
					return invalid("External coordination providers are not supported")
				}
			default:
				return invalid("coordination.enabled_providers must be a list")
			}
		default:
			return invalid("Unsupported coordination setting: " + key)
		}
	}
	return nil
}
