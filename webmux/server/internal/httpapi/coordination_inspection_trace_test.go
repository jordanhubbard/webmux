package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os/exec"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/gitobserve"
)

func TestCoordinationInspectionDiagnosticsPreserveIdentityCancellationAndPrivacy(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("requires native Git")
	}
	directory := t.TempDir()
	coordinationGit(t, directory, "init")
	coordinationGit(t, directory, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "private-inspection-canary")
	remote := "https://example.test/private-inspection-canary/project.git"
	coordinationGit(t, directory, "remote", "add", "origin", remote)
	var baselineEvents []gitobserve.Event
	baselineContext := gitobserve.WithTrace(t.Context(), func(event gitobserve.Event) {
		baselineEvents = append(baselineEvents, event)
	})
	baseline, err := plane.InspectRepository(baselineContext, directory)
	if err != nil {
		// Emit fixed fields only, after the original two-second witness ends.
		for _, event := range baselineEvents {
			t.Logf("baseline repository witness: phase=%s prepare_ns=%d start_ns=%d wait_ns=%d remaining_ns=%d has_deadline=%t outcome=%s exit_code=%d",
				event.Phase, event.Prepare.Nanoseconds(), event.Start.Nanoseconds(), event.Wait.Nanoseconds(), event.Remaining.Nanoseconds(), event.HasDeadline, event.Outcome, event.ExitCode)
		}
		t.Fatal(err)
	}
	for _, mode := range []string{"verified", "late-cancel", "already-canceled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var inherited []gitobserve.Event
			ctx = gitobserve.WithTrace(ctx, func(e gitobserve.Event) {
				inherited = append(inherited, e)
				if mode == "late-cancel" && e.Phase == "repository.roots" {
					cancel()
				}
			})
			if mode == "already-canceled" {
				cancel()
			}
			var data bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&data, &slog.HandlerOptions{Level: slog.LevelDebug}))
			originalDeadline, originalHasDeadline := ctx.Deadline()
			traced, flush := coordinationInspectionTrace(ctx, logger, 42)
			tracedDeadline, tracedHasDeadline := traced.Deadline()
			if originalHasDeadline != tracedHasDeadline || !originalDeadline.Equal(tracedDeadline) {
				t.Fatal("diagnostics changed the caller deadline")
			}
			binding, err := plane.InspectRepository(traced, directory)
			if data.Len() != 0 {
				t.Fatal("log-handler I/O entered the repository witness deadline")
			}
			flush()
			if mode == "verified" {
				if err != nil || binding == nil || *binding != *baseline {
					t.Fatal("diagnostics changed repository identity", err)
				}
			} else if !errors.Is(err, plane.ErrRepository) || binding != nil {
				t.Fatal("diagnostics suppressed original cancellation refusal", err)
			}
			want := 3
			if mode == "already-canceled" {
				want = 1
			}
			if len(inherited) != want {
				t.Fatal("original observation/cancellation callback was displaced", len(inherited))
			}
			for _, secret := range []string{directory, remote, "private-inspection-canary", baseline.ID, baseline.Worktree} {
				if strings.Contains(data.String(), secret) {
					t.Fatal("repository data leaked into diagnostics")
				}
			}
			scanner := bufio.NewScanner(&data)
			count := 0
			for scanner.Scan() {
				var row map[string]any
				if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
					t.Fatal(err)
				}
				if row["request"] != float64(42) || row["msg"] != "coordination repository witness" {
					t.Fatal(row)
				}
				if row["phase"] != inherited[count].Phase || row["outcome"] != inherited[count].Outcome {
					t.Fatal("diagnostics changed original witness outcome")
				}
				if row["has_deadline"] != true || row["remaining_ns"].(float64) > float64((2*time.Second).Nanoseconds()) {
					t.Fatal("repository budget changed")
				}
				job := inherited[count].WindowsJob
				if (row["windows_job"] == nil) != (job == nil) {
					t.Fatal("Windows job accounting presence changed")
				}
				wait := inherited[count].WindowsWait
				if (row["windows_wait"] == nil) != (wait == nil) {
					t.Fatal("Windows wait timing presence changed")
				}
				for name := range row {
					switch name {
					case "time", "level", "msg", "request", "phase", "executable_resolution", "prepare_ns", "start_ns", "wait_ns", "remaining_ns", "has_deadline", "outcome", "exit_code":
					case "windows_process":
						fields, ok := row[name].(map[string]any)
						if !ok || len(fields) != 3 {
							t.Fatal("invalid Windows process timing")
						}
						for _, duration := range []string{"elapsed_ns", "cpu_ns", "after_exit_ns"} {
							if value, ok := fields[duration].(float64); !ok || value < 0 {
								t.Fatal("invalid Windows process duration", duration)
							}
						}
					case "windows_job":
						fields, ok := row[name].(map[string]any)
						if !ok || job == nil || len(fields) != 3 {
							t.Fatal("invalid Windows job accounting")
						}
						if fields["cpu_ns"] != float64(job.CPU.Nanoseconds()) ||
							fields["total_processes"] != float64(job.TotalProcesses) ||
							fields["active_processes"] != float64(job.ActiveProcesses) {
							t.Fatal("Windows job accounting changed")
						}
					case "windows_wait":
						fields, ok := row[name].(map[string]any)
						if !ok || wait == nil {
							t.Fatal("invalid Windows wait timing")
						}
						want := map[string]time.Duration{
							"output_drain_ns":     wait.OutputDrain,
							"job_cleanup_ns":      wait.JobCleanup,
							"job_accounting_ns":   wait.JobAccounting,
							"job_handle_close_ns": wait.JobHandleClose,
						}
						if wait.ExitObservedAfter != nil {
							want["exit_observed_after_ns"] = *wait.ExitObservedAfter
						}
						if wait.DeadlineToJobClose != nil {
							want["deadline_to_job_close_ns"] = *wait.DeadlineToJobClose
						}
						if len(fields) != len(want) {
							t.Fatal("unexpected Windows wait timing fields")
						}
						for name, duration := range want {
							if value, ok := fields[name].(float64); !ok || value != float64(duration.Nanoseconds()) {
								t.Fatal("Windows wait duration changed", name)
							}
						}
					default:
						t.Fatal("unreviewed diagnostic field", name)
					}
				}
				count++
			}
			if err := scanner.Err(); err != nil {
				t.Fatal(err)
			}
			if count != want {
				t.Fatal("missing diagnostic witness", count)
			}
		})
	}
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	traced, flush := coordinationInspectionTrace(ctx, logger, 42)
	flush()
	if traced != ctx {
		t.Fatal("info-level operation acquired a debug observer")
	}
}
