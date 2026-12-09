//go:build !linux && !darwin

package recovery

func currentExecutionBoot() *ExecutionBoot { return nil }
