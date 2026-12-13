package browser

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
)

func TestBrowserWorkerCleanupCodes(t *testing.T) {
	private := errors.New("private browser detail")
	cases := []struct {
		err    error
		code   int
		reason string
	}{
		{private, 1, ""},
		{errors.Join(errBrowserExitIdentity, errBrowserExitWait), 40, "process_identity_unconfirmed"},
		{errBrowserExitWait, 41, "process_exit_unconfirmed"},
		{errBrowserGracefulExit, 42, "graceful_close_failed"},
		{errTemporaryBrowserFiles, 43, "temporary_files_remove_failed"},
		{errBrowserTransferFiles, 44, "transfer_files_remove_failed"},
	}
	const fixture = "WEBMUX_TEST_BROWSER_CLEANUP_STATUS"
	if value := os.Getenv(fixture); value != "" {
		index, err := strconv.Atoi(value)
		if err != nil || index < 0 || index >= len(cases) {
			os.Exit(2)
		}
		os.Exit(WorkerExitCode(cases[index].err))
	}
	if code := WorkerExitCode(nil); code != 0 {
		t.Fatalf("successful worker exit code = %d", code)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for index, test := range cases {
		name := test.reason
		if name == "" {
			name = "unclassified"
		}
		t.Run(name, func(t *testing.T) {
			worker := exec.Command(binary, "-test.run=^TestBrowserWorkerCleanupCodes$")
			worker.Env = append(os.Environ(), fixture+"="+strconv.Itoa(index))
			err := worker.Run()
			var status *exec.ExitError
			if !errors.As(err, &status) || status.ExitCode() != test.code {
				t.Fatalf("worker exit status = %v, want %d", err, test.code)
			}
			if got := browserCleanupFailure(err); got.Reason != test.reason {
				t.Fatalf("cleanup reason = %q, want %q", got.Reason, test.reason)
			}
		})
	}
}
