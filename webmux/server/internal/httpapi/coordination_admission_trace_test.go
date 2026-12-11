package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

type admissionLogWriter func([]byte) (int, error)

func (write admissionLogWriter) Write(data []byte) (int, error) { return write(data) }

func TestCoordinationAdmissionTraceReleasesBrokerBeforeLogging(t *testing.T) {
	base, _ := fixture(t, "local")
	logged, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var record map[string]any
	logger := slog.New(slog.NewJSONHandler(admissionLogWriter(func(data []byte) (int, error) {
		if err := json.Unmarshal(data, &record); err != nil {
			return 0, err
		}
		close(logged)
		<-release
		return len(data), nil
	}), &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := &Server{store: base.store, sessions: base.sessions, logger: logger}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Diagnostics must observe cancellation without changing admission.
	want := errors.New("private-authority-error-must-not-be-logged")
	returned := make(chan error, 1)
	go func() {
		returned <- s.withCoordinationAdmission(ctx, 42, "private-node-must-not-be-logged", func(inputs []plane.MemberInput) error {
			return want
		})
	}()
	select {
	case <-logged:
	case <-time.After(3 * time.Second):
		t.Fatal("admission diagnostic did not reach the log handler")
	}
	// A blocked log sink must not retain the actual broker lock. Moving flush
	// into the serialized callback makes this independent snapshot time out.
	snapshot := make(chan error, 1)
	go func() {
		snapshot <- base.sessions.WithCoordinationSnapshot(func([]session.Session) error { return nil })
	}()
	select {
	case err := <-snapshot:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("diagnostic logging retained the broker lock")
	}
	once.Do(func() { close(release) })
	if err := <-returned; err != want {
		t.Fatalf("admission error identity changed: %v", err)
	}
	allowed := map[string]bool{"time": true, "level": true, "msg": true, "request": true, "snapshot_acquired": true,
		"broker_snapshot_ns": true, "broker_lock_wait_ns": true, "broker_clone_ns": true,
		"input_projection_ns": true, "authority_ns": true, "release_ns": true,
		"total_ns": true, "canceled": true}
	for key := range record {
		if !allowed[key] {
			t.Fatalf("unexpected diagnostic field %q", key)
		}
	}
	if record["msg"] != "coordination admission timing" || record["snapshot_acquired"] != true || record["canceled"] != true || record["request"] != float64(42) {
		t.Fatal("missing bounded diagnostic metadata", record)
	}
	for _, key := range []string{"broker_snapshot_ns", "broker_lock_wait_ns", "broker_clone_ns", "input_projection_ns", "authority_ns", "release_ns", "total_ns"} {
		if value, ok := record[key].(float64); !ok || value < 0 {
			t.Fatalf("missing or invalid %s: %v", key, record[key])
		}
	}
	if record["broker_lock_wait_ns"].(float64)+record["broker_clone_ns"].(float64) > record["broker_snapshot_ns"].(float64) {
		t.Fatal("lock and clone intervals must fit inside broker snapshot time", record)
	}
}

func TestCoordinationAdmissionWithoutDebugPreservesCallback(t *testing.T) {
	base, _ := fixture(t, "local")
	logger := slog.New(slog.NewJSONHandler(admissionLogWriter(func([]byte) (int, error) {
		t.Error("disabled timing reached the log sink")
		return 0, nil
	}), &slog.HandlerOptions{Level: slog.LevelInfo}))
	s := &Server{store: base.store, sessions: base.sessions, logger: logger}
	want := errors.New("controlled admission refusal")
	called := 0
	err := s.withCoordinationAdmission(context.Background(), 42, "node", func([]plane.MemberInput) error {
		called++
		return want
	})
	if called != 1 || err != want {
		t.Fatal("diagnostics changed callback/error behavior", called, err)
	}
}

func TestCoordinationAdmissionCorrelationIsBounded(t *testing.T) {
	for _, correlation := range []string{"0123456789abcdef0123456789abcdef", "private-input-must-not-reach-logs"} {
		t.Run(correlation[:8], func(t *testing.T) {
			base, _ := fixture(t, "local")
			var record map[string]any
			logger := slog.New(slog.NewJSONHandler(admissionLogWriter(func(data []byte) (int, error) {
				return len(data), json.Unmarshal(data, &record)
			}), &slog.HandlerOptions{Level: slog.LevelDebug}))
			s := &Server{store: base.store, sessions: base.sessions, logger: logger}
			ctx := context.WithValue(context.Background(), coordinationAdmissionCorrelationKey{}, correlation)
			if err := s.withCoordinationAdmission(ctx, 42, "private-node", func([]plane.MemberInput) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if correlation == "0123456789abcdef0123456789abcdef" {
				if record["trace"] != correlation {
					t.Fatal("bounded correlation was lost", record)
				}
			} else if _, leaked := record["trace"]; leaked {
				t.Fatal("untrusted correlation reached diagnostics", record)
			}
		})
	}
}
