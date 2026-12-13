package browser

import "errors"

var errTemporaryBrowserFiles = errors.New("Cannot remove private temporary browser files")
var errBrowserTransferFiles = errors.New("Cannot remove private browser transfer files")

// These exit codes are private to the browser worker. SSH transports the exit
// status without forwarding stderr, which may contain private browser data.
var cleanupOutcomes = [...]struct {
	code   int
	err    error
	reason string
}{
	{40, errBrowserExitIdentity, "process_identity_unconfirmed"},
	{41, errBrowserExitWait, "process_exit_unconfirmed"},
	{42, errBrowserGracefulExit, "graceful_close_failed"},
	{43, errTemporaryBrowserFiles, "temporary_files_remove_failed"},
	{44, errBrowserTransferFiles, "transfer_files_remove_failed"},
}

// WorkerExitCode reports the first known cleanup failure, with loss of process
// identity taking precedence over later shutdown or filesystem failures.
func WorkerExitCode(err error) int {
	if err == nil {
		return 0
	}
	for _, outcome := range cleanupOutcomes {
		if errors.Is(err, outcome.err) {
			return outcome.code
		}
	}
	return 1
}

// CleanupError reports failure without retaining a worker's output or error.
type CleanupError struct {
	Reason string
}

func (*CleanupError) Error() string {
	return "Browser worker exited with an error; private-file cleanup could not be confirmed on the terminal host"
}

func browserCleanupFailure(err error) *CleanupError {
	var status interface{ ExitCode() int }
	if errors.As(err, &status) {
		for _, outcome := range cleanupOutcomes {
			if status.ExitCode() == outcome.code {
				return &CleanupError{Reason: outcome.reason}
			}
		}
	}
	return &CleanupError{}
}
