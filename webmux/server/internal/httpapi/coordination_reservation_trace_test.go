package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestCoordinationReservationTraceBuffersUntilCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()
	var child context.Context
	var data bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(admissionLogWriter(func(p []byte) (int, error) {
		if child == nil || child.Err() != context.Canceled {
			t.Error("log-handler I/O entered the resolver's live child deadline")
		}
		return data.Write(p)
	}), &slog.HandlerOptions{Level: slog.LevelDebug}))
	mark, flush := coordinationReservationTrace(ctx, logger, 42)
	deadline, _ := ctx.Deadline()
	func() {
		defer flush()
		var stop context.CancelFunc
		child, stop = context.WithCancel(ctx)
		defer stop() // The production resolver uses this same defer order.
		mark("intent")
		mark("attempt")
		if data.Len() != 0 {
			t.Fatal("diagnostic logging occurred before native work and cleanup finished")
		}
	}()
	if got, _ := ctx.Deadline(); !got.Equal(deadline) || ctx.Err() != nil {
		t.Fatal("diagnostics changed the parent context")
	}
	rows := reservationTraceRows(t, data.String())
	if len(rows) != 3 || rows[0]["phase"] != "intent" || rows[1]["phase"] != "attempt" || rows[2]["msg"] != "coordination reservation resolution returned" {
		t.Fatal("missing ordered stages or final return")
	}
	last := float64(-1)
	for _, row := range rows {
		for key := range row {
			switch key {
			case "time", "level", "msg", "request", "phase", "elapsed_ns", "canceled", "dropped":
			default:
				t.Fatalf("unreviewed diagnostic field %q", key)
			}
		}
		elapsed, ok := row["elapsed_ns"].(float64)
		if !ok || elapsed < last || row["request"] != float64(42) {
			t.Fatal("invalid bounded timing or request association")
		}
		last = elapsed
	}
	if rows[2]["canceled"] != false || rows[2]["dropped"] != float64(0) {
		t.Fatal("cleanup changed parent cancellation evidence")
	}
}

func TestCoordinationReservationTraceBoundsAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var data bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&data, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mark, flush := coordinationReservationTrace(ctx, logger, 42)
	for range 37 {
		mark("intent")
	}
	if data.Len() != 0 {
		t.Fatal("overflow performed I/O during resolution")
	}
	cancel()
	flush()
	rows := reservationTraceRows(t, data.String())
	if len(rows) != 33 || rows[32]["canceled"] != true || rows[32]["dropped"] != float64(5) {
		t.Fatal("buffer bound or cancellation evidence changed")
	}
}

func TestCoordinationReservationTraceDisabled(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(admissionLogWriter(func([]byte) (int, error) {
		t.Fatal("disabled diagnostics reached the log sink")
		return 0, nil
	}), &slog.HandlerOptions{Level: slog.LevelInfo}))
	mark, flush := coordinationReservationTrace(t.Context(), logger, 42)
	mark("intent")
	flush()
}

func reservationTraceRows(t *testing.T, data string) []map[string]any {
	t.Helper()
	var rows []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	return rows
}
