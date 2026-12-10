package recovery

import "testing"

func TestWindowsExecutionBootIsStableOnCurrentBoot(t *testing.T) {
	first, second := currentExecutionBoot(), currentExecutionBoot()
	if !first.valid() || !second.valid() || *first != *second {
		t.Fatal("Windows kernel did not provide a stable validated boot identity")
	}
}
