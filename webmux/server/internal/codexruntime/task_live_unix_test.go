//go:build unix

package codexruntime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// This opt-in only reads the already-enrolled daemon. It neither launches a
// native process nor calls SteerTask, resume, queue, recording or goal mutation.
func TestNativeTaskEnrolledReadOnly(t *testing.T) {
	if os.Getenv("WEBMUX_NATIVE_TASK_READONLY") != "enrolled-owner" {
		t.Skip("requires explicit read-only enrolled-owner qualification")
	}
	profile, err := filepath.Abs(os.Getenv("WEBMUX_NATIVE_TASK_PROFILE"))
	if err != nil || os.Getenv("WEBMUX_NATIVE_TASK_PROFILE") == "" {
		t.Fatal("pin the existing private enrollment profile")
	}
	before, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal("cannot read pinned enrollment profile")
	}
	profileSum := sha256.Sum256(before)
	var config struct {
		Version      int     `yaml:"version"`
		WebMuxOwner  string  `yaml:"webmux_owner"`
		NativeUID    *uint32 `yaml:"native_uid"`
		SocketPath   string  `yaml:"socket_path"`
		Reservations []struct {
			Path          string `yaml:"path"`
			ApplicationID string `yaml:"application_id"`
			Contract      string `yaml:"contract"`
		} `yaml:"reservations"`
	}
	if yaml.NewDecoder(bytes.NewReader(before)).Decode(&config) != nil || config.Version != 1 || config.NativeUID == nil || *config.NativeUID != uint32(os.Geteuid()) {
		t.Fatal("existing owner enrollment is invalid")
	}
	sources := []ReservationSource{}
	for _, r := range config.Reservations {
		sources = append(sources, ReservationSource{Path: r.Path, ApplicationID: r.ApplicationID, Contract: r.Contract})
	}
	assert := func() error {
		now, err := os.ReadFile(profile)
		if err != nil || sha256.Sum256(now) != profileSum {
			return ErrNotAuthorized
		}
		return nil
	}
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	client, err := Dial(ctx, config.SocketPath)
	if err != nil {
		t.Fatal("enrolled daemon connection unavailable")
	}
	defer client.Close()
	catalog, err := NewAuthorizedCatalog(client, Enrollment{WebMuxOwner: config.WebMuxOwner, NativeUID: *config.NativeUID, Reservations: sources})
	if err != nil {
		t.Fatal("owner enrollment unavailable")
	}
	page, err := catalog.Loaded(ctx, config.WebMuxOwner, assert)
	if err != nil {
		t.Fatal("authorized native candidate read failed")
	}
	inspected, qualified, goals, steerable := 0, 0, 0, 0
	candidates := page.Data
	for _, candidate := range candidates {
		if inspected >= 100 || qualified >= 3 {
			break
		}
		inspected++
		thread, _, err := catalog.ReadThread(ctx, config.WebMuxOwner, candidate.ID, assert)
		if err != nil {
			t.Fatal("native candidate status unavailable")
		}
		if thread.ObservedStatus() != "active" && thread.ObservedStatus() != "idle" {
			continue
		}
		task, err := catalog.Task(ctx, config.WebMuxOwner, thread, assert)
		if err != nil {
			t.Fatal("loaded native task metadata unavailable", err)
		}
		raw, err := json.Marshal(task)
		if err != nil || len(raw) == 0 || task.ThreadID != thread.ID || task.TaskID == "" || task.Revision == "" {
			t.Fatal("native task metadata invalid")
		}
		qualified++
		if task.Goal != nil {
			goals++
		}
		if task.CanSteer() {
			steerable++
		}
	}
	if qualified == 0 {
		t.Fatal("no loaded native task qualified in bounded candidate page")
	}
	t.Logf("read-only enrolled native task qualification: candidates=%d qualified=%d persistent_goals=%d eligible_task_states=%d; no native writes", inspected, qualified, goals, steerable)
}
