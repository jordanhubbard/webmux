//go:build linux

package workersupervisor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

func TestPreviousBootRequiresExactUnfencedSupervisor(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	spec := executiondomain.Spec{Command: []string{"/bin/true"}, Dir: dir}
	sum := strings.Repeat("a", 64)
	ticket, err := Prepare(dir, spec, sum)
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	old := executiondomain.Identity{Boot: "11111111-1111-1111-1111-111111111111"}
	if strings.TrimSpace(string(current)) == old.Boot {
		old.Boot = "22222222-2222-2222-2222-222222222222"
	}
	state := State{Contract: Contract, ID: ticket.ID, Phase: "running", Domain: old}
	save := func() {
		t.Helper()
		data, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "state.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := PreviousBoot(ticket, spec, sum, old); !errors.Is(err, ErrRetained) {
		t.Fatal("missing supervisor state established an old boot", err)
	}
	save()
	if err := PreviousBoot(ticket, spec, sum, old); err != nil {
		t.Fatal("exact prior-boot supervisor was not recognized", err)
	}
	if err := PreviousBoot(ticket, spec, strings.Repeat("b", 64), old); !errors.Is(err, ErrRetained) {
		t.Fatal("accepted a different executable pin", err)
	}
	state.InputFenced = true
	save()
	if err := PreviousBoot(ticket, spec, sum, old); !errors.Is(err, ErrRetained) {
		t.Fatal("accepted an input-fenced supervisor", err)
	}
	state.InputFenced = false
	state.Domain.Boot = strings.TrimSpace(string(current))
	save()
	if err := PreviousBoot(ticket, spec, sum, state.Domain); !errors.Is(err, ErrRetained) {
		t.Fatal("accepted missing liveness as proof of a previous boot", err)
	}
}
