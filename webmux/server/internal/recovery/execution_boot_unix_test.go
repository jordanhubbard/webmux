//go:build linux || darwin

package recovery

import "testing"

func TestCurrentExecutionBootIsStableAcrossObservations(t *testing.T) {
	first, second := currentExecutionBoot(), currentExecutionBoot()
	if first == nil || second == nil {
		t.Skip("the OS did not expose both execution host and boot identifiers")
	}
	if !first.valid() || *first != *second {
		t.Fatal("execution host identity changed within one OS boot")
	}
}
