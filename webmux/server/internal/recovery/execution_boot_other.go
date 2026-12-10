//go:build !linux && !darwin && !windows

package recovery

func currentExecutionBoot() *ExecutionBoot { return nil }
