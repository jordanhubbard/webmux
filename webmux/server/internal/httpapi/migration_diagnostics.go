package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Only these public prerequisite codes may cross a peer boundary. Never return
// raw filesystem, provider, credential or foreign-owner error messages.
type migrationPrerequisiteError struct{ code string }

func (e migrationPrerequisiteError) Error() string {
	switch e.code {
	case "project_authority_required":
		return "The destination project must be explicitly pinned to the source authority; no pin was changed"
	case "private_worker_paths_required":
		return "The destination worker, runtime and template directories require private owner-controlled paths; check their parent permissions"
	case "execution_manager_unavailable":
		return "The destination execution manager is unavailable; check the service account's user systemd and cgroup support"
	case "native_worker_unavailable":
		return "The destination requires an enabled managed Codex profile for its service account"
	case "retained_identity_conflict":
		return "The destination has conflicting retained migration identity or configuration; inspect the existing proposal before retrying"
	default:
		return "Migration prerequisites unavailable"
	}
}
func validMigrationPrerequisite(code string) bool {
	switch code {
	case "project_authority_required", "private_worker_paths_required", "execution_manager_unavailable", "native_worker_unavailable", "retained_identity_conflict":
		return true
	}
	return false
}
func writeMigrationPrerequisite(w http.ResponseWriter, err error) bool {
	var prerequisite migrationPrerequisiteError
	if !errors.As(err, &prerequisite) || !validMigrationPrerequisite(prerequisite.code) {
		return false
	}
	writeJSON(w, http.StatusConflict, map[string]string{"error": prerequisite.Error(), "prerequisite": prerequisite.code})
	return true
}
func readMigrationPrerequisite(body io.Reader) string {
	raw, err := io.ReadAll(io.LimitReader(body, 4097))
	if err != nil || len(raw) > 4096 {
		return ""
	}
	var reply struct {
		Code string `json:"prerequisite"`
	}
	if json.Unmarshal(raw, &reply) != nil || !validMigrationPrerequisite(reply.Code) {
		return ""
	}
	return reply.Code
}

// Advisory only: no retry permission, fencing or task state comes from this
// bounded, process-local cache. Fresh failures replace prior diagnostics.
func (s *Server) rememberMigrationDiagnostic(owner, id string, err error) {
	var prerequisite migrationPrerequisiteError
	code := ""
	if errors.As(err, &prerequisite) && validMigrationPrerequisite(prerequisite.code) {
		code = prerequisite.code
	}
	s.migrations.mu.Lock()
	defer s.migrations.mu.Unlock()
	if len(s.migrations.diagnostics) >= 128 {
		s.migrations.diagnostics = nil
	}
	if s.migrations.diagnostics == nil {
		s.migrations.diagnostics = map[string]string{}
	}
	key := owner + "\x00" + id
	if code == "" {
		delete(s.migrations.diagnostics, key)
	} else {
		s.migrations.diagnostics[key] = code
	}
}
