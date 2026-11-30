package session

import "encoding/json"

// HasSavedFields quarantines records with metadata this version does not
// understand. Dropping it could turn an old attachment into an ordinary launch.
// Persist the data for its owner, but never expose it as current API authority.
func (s Session) HasSavedFields() bool { return len(s.SavedFields) != 0 }

func (s Session) reviewableSavedFields() bool {
	if len(s.SavedFields) != 1 {
		return false
	}
	for _, value := range s.SavedFields {
		_, ok := value.(map[string]any)
		if !ok || !stringKeyedSavedValue(value) {
			return false
		}
	}
	_, err := json.Marshal(s.SavedFields)
	return err == nil
}

// YAML can contain non-string mapping keys. They are retained on disk, but
// must not be coerced into potentially colliding JSON route-selection keys.
func stringKeyedSavedValue(value any) bool {
	switch value := value.(type) {
	case map[any]any:
		return false
	case map[string]any:
		for _, child := range value {
			if !stringKeyedSavedValue(child) {
				return false
			}
		}
	case []any:
		for _, child := range value {
			if !stringKeyedSavedValue(child) {
				return false
			}
		}
	}
	return true
}

func (s Session) MarshalJSON() ([]byte, error) {
	type fields Session
	return json.Marshal(struct {
		fields
		ExternalAttachment bool `json:"external_attachment,omitempty"`
	}{fields: fields(s), ExternalAttachment: s.HasSavedFields()})
}

func cloneSavedFields(values map[string]any) map[string]any {
	if values == nil {
		return nil
	}
	copy := make(map[string]any, len(values))
	for key, value := range values {
		copy[key] = cloneSavedValue(value)
	}
	return copy
}

func cloneSavedValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		return cloneSavedFields(value)
	case map[any]any:
		copy := make(map[any]any, len(value))
		for key, entry := range value {
			copy[key] = cloneSavedValue(entry)
		}
		return copy
	case []any:
		copy := make([]any, len(value))
		for index, entry := range value {
			copy[index] = cloneSavedValue(entry)
		}
		return copy
	default:
		return value
	}
}
