package httpapi

import (
	"context"
	"errors"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestNativeSteeringOutsideRepositoryHonorsEnrollmentAndLocalScope(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	node, err := s.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	check := func() error { return nil }
	for _, runtime := range []string{"codex", "claude", "pi", "opencode"} {
		id := "native-" + runtime
		b, err := s.nativeSteeringProject(context.Background(), "owner", node, runtime, id, dir, false, check)
		if err != nil || b.Source != "native-session" {
			t.Fatal("nonrepository native identity unavailable", err)
		}
		// With no authority pin, metadata reads cannot admit native steering.
		spec := plane.TaskSpec{}
		if _, _, err = s.sessionCoord.service.NativeTaskRecord(node, "owner", b.ID, spec, ""); err == nil {
			t.Fatal("disabled messages created authority")
		}
		if _, err = s.nativeSteeringProject(context.Background(), "owner", node, runtime, id, dir, true, func() error { return errors.New("owner revoked") }); err == nil {
			t.Fatal("revoked native owner created authority")
		}
		b, err = s.nativeSteeringProject(context.Background(), "owner", node, runtime, id, dir, true, check)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = s.sessionCoord.service.NativeTaskRecord(node, "owner", b.ID, spec, ""); err != nil {
			t.Fatal("explicit native message permission did not select local authority", err)
		}
	}
	if _, err = s.applyOperatingMode("terminal", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = s.nativeSteeringProject(context.Background(), "owner", node, "claude", "another", dir, true, check); err == nil {
		t.Fatal("Terminal mode activated native namespace")
	}
}
