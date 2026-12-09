package session

import (
	"errors"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
	"testing"
)

func TestNativeSelectionAdmissionNeverRetargetsAnOldViewerToANewRun(t *testing.T) {
	b, _, _ := fixture(t)
	b.launch = func(terminal.LaunchRequest, string) (process, error) { return fake(), nil }
	value, err := b.Create("owner", CreateRequest{Hostname: "owned.example", Username: "fixture", Transport: "ssh"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := b.NativeSelection("owner", value.ID)
	if err != nil {
		t.Fatal(err)
	}
	oldViewer, err := b.JoinWithProfileAtGeneration("owner", value.ID, "", first.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.Reconnect("owner", value.ID, ""); err != nil {
		t.Fatal(err)
	}
	current, err := b.NativeSelection("owner", value.ID)
	if err != nil || current.Generation == first.Generation {
		t.Fatal("run generation did not change", err)
	}
	if err = b.InputAtGeneration("owner", value.ID, "must not reach new process", first.Generation); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatal("stale input admitted", err)
	}
	if err = b.ResizeAtGeneration("owner", value.ID, 120, 50, first.Generation); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatal("stale resize admitted", err)
	}
	if err = b.FocusAtGeneration("owner", value.ID, oldViewer.ID, first.Generation); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatal("stale focus admitted", err)
	}
	if _, err = b.JoinWithProfileAtGeneration("owner", value.ID, "", first.Generation); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatal("stale viewer admitted", err)
	}
	fresh, err := b.JoinWithProfileAtGeneration("owner", value.ID, "", current.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.FocusAtGeneration("owner", value.ID, fresh.ID, current.Generation); err != nil {
		t.Fatal(err)
	}
	if err = b.InputAtGeneration("owner", value.ID, "owned fresh input", current.Generation); err != nil {
		t.Fatal(err)
	}
	if _, err = b.NativeSelection("other", value.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign owner observed a native selection", err)
	}
}
