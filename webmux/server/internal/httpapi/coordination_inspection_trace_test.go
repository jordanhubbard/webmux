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
				event := inherited[count]
				if row["phase"] != event.Phase || row["outcome"] != event.Outcome {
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
						want := 5
						if len(job.Processes) != 0 {
							want++
						}
						if !ok || job == nil || len(fields) != want {
							t.Fatal("invalid Windows job accounting")
						}
						if fields["cpu_ns"] != float64(job.CPU.Nanoseconds()) ||
							fields["total_processes"] != float64(job.TotalProcesses) ||
							fields["active_processes"] != float64(job.ActiveProcesses) ||
							fields["read_operations"] != float64(job.ReadOperations) ||
							fields["read_bytes"] != float64(job.ReadBytes) {
							t.Fatal("Windows job accounting changed")
						}
						if processes, _ := fields["processes"].([]any); len(processes) != len(job.Processes) {
							t.Fatal("Windows job member snapshot changed")
						}
					case "windows_launch":
						fields, ok := row[name].(map[string]any)
						launch := inherited[count].WindowsLaunch
						if !ok || launch == nil || fields["streams_ns"] != float64(launch.Streams.Nanoseconds()) ||
							fields["before_create_ns"] != float64(launch.BeforeCreate.Nanoseconds()) ||
							(launch.CreateProcess != nil && fields["create_process_ns"] != float64(launch.CreateProcess.Nanoseconds())) {
							t.Fatal("invalid Windows launch timing")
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
					case "process_cpu_user_ns":
						if event.ProcessCPU == nil || row[name] != float64(event.ProcessCPU.User.Nanoseconds()) {
							t.Fatal("unexpected process CPU user timing", row[name])
						}
					case "process_cpu_system_ns":
						if event.ProcessCPU == nil || row[name] != float64(event.ProcessCPU.System.Nanoseconds()) {
							t.Fatal("unexpected process CPU system timing", row[name])
						}
					case "wait_after_process_exit_ns":
						if event.WaitAfterProcessExit == nil || row[name] != float64(event.WaitAfterProcessExit.Nanoseconds()) {
							t.Fatal("unexpected wait after process exit", row[name])
						}
					case "start_before_process_creation_ns":
						if event.StartBeforeCreation == nil || row[name] != float64(event.StartBeforeCreation.Nanoseconds()) {
							t.Fatal("unexpected timing before process creation", row[name])
						}
					default:
						t.Fatal("unreviewed diagnostic field", name)
					}
				}
				if event.ProcessCPU != nil && (row["process_cpu_user_ns"] == nil || row["process_cpu_system_ns"] == nil) {
					t.Fatal("missing process CPU timing")
				}
				if event.WaitAfterProcessExit != nil && row["wait_after_process_exit_ns"] == nil {
					t.Fatal("missing wait after process exit")
				}
				if event.StartBeforeCreation != nil && row["start_before_process_creation_ns"] == nil {
					t.Fatal("missing timing before process creation")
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

// A deadline snapshot must keep launch, read and live-member evidence apart.
// Without it, three active processes cannot distinguish a stalled child launch
// from a child that is still reading the repository.
func TestCoordinationWitnessFieldsAttributeStalledWindowsJob(t *testing.T) {
	create := 312 * time.Millisecond
	observed := 1950 * time.Millisecond
	event := gitobserve.Event{Phase: "repository.config", Outcome: "deadline", ExitCode: 1, HasDeadline: true,
		Remaining: 2 * time.Second, Wait: 2 * time.Second,
		WindowsLaunch: &gitobserve.WindowsLaunchTiming{Streams: time.Millisecond, BeforeCreate: 2 * time.Millisecond, CreateProcess: &create},
		WindowsJob: &gitobserve.WindowsJobAccounting{CPU: 40 * time.Millisecond, TotalProcesses: 3, ActiveProcesses: 3,
			ReadOperations: 17, ReadBytes: 4096, Processes: []gitobserve.WindowsJobProcess{
				{Root: true, CPU: 15 * time.Millisecond, ReadOperations: 9, ReadBytes: 2048},
				{CreatedAfterRoot: 1800 * time.Millisecond, CPU: 0},
			}},
		WindowsWait: &gitobserve.WindowsWaitTiming{ExitObservedAfter: &observed},
	}
	var data bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&data, &slog.HandlerOptions{Level: slog.LevelDebug}))
	logger.Debug("coordination repository witness", coordinationWitnessFields(7, event)...)
	var row struct {
		Request int64  `json:"request"`
		Outcome string `json:"outcome"`
		Launch  struct {
			CreateProcess int64 `json:"create_process_ns"`
		} `json:"windows_launch"`
		Job struct {
			Active         uint32                         `json:"active_processes"`
			ReadOperations uint64                         `json:"read_operations"`
			ReadBytes      uint64                         `json:"read_bytes"`
			Processes      []gitobserve.WindowsJobProcess `json:"processes"`
		} `json:"windows_job"`
		Wait struct {
			ExitObservedAfter int64 `json:"exit_observed_after_ns"`
		} `json:"windows_wait"`
	}
	if err := json.Unmarshal(data.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if row.Request != 7 || row.Outcome != "deadline" || row.Launch.CreateProcess != create.Nanoseconds() ||
		row.Wait.ExitObservedAfter != observed.Nanoseconds() {
		t.Fatalf("witness timing lost: %s", data.String())
	}
	if row.Job.Active != 3 || row.Job.ReadOperations != 17 || row.Job.ReadBytes != 4096 ||
		len(row.Job.Processes) != 2 || !row.Job.Processes[0].Root ||
		row.Job.Processes[1].CreatedAfterRoot != 1800*time.Millisecond || row.Job.Processes[1].ReadOperations != 0 {
		t.Fatalf("live job members were not attributed: %s", data.String())
	}

	data.Reset()
	logger.Debug("coordination repository witness", coordinationWitnessFields(7, gitobserve.Event{Phase: "repository.roots", Outcome: "ok"})...)
	for _, absent := range []string{"windows_launch", "windows_job", "windows_process", "windows_wait"} {
		if strings.Contains(data.String(), absent) {
			t.Fatalf("non-Windows witness acquired %s: %s", absent, data.String())
		}
	}
}
