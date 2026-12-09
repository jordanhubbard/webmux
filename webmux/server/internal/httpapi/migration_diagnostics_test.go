package httpapi

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMigrationDiagnosticsExposeOnlyBoundedPublicPrerequisites(t *testing.T) {
	for _, code := range []string{"project_authority_required", "private_worker_paths_required", "execution_manager_unavailable", "native_worker_unavailable", "retained_identity_conflict"} {
		w := httptest.NewRecorder()
		if !writeMigrationPrerequisite(w, migrationPrerequisiteError{code}) || w.Code != 409 {
			t.Fatal("missing owner diagnostic", code)
		}
		if got := readMigrationPrerequisite(w.Body); got != code {
			t.Fatal("prerequisite not round-tripped", got)
		}
	}
	for _, body := range []string{`{"prerequisite":"/private/secret"}`, `{"error":"private content"}`, strings.Repeat(" ", 4097) + `{"prerequisite":"project_authority_required"}`} {
		if readMigrationPrerequisite(strings.NewReader(body)) != "" {
			t.Fatal("untrusted peer detail became public diagnostic")
		}
	}
	w := httptest.NewRecorder()
	if writeMigrationPrerequisite(w, errors.New("raw provider secret")) || w.Body.Len() != 0 {
		t.Fatal("raw error disclosed")
	}
}
