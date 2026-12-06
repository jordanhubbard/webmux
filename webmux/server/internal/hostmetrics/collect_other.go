//go:build !linux && !darwin

package hostmetrics

import "context"

func collect(_ context.Context, _ string, _ *Snapshot) counters { return counters{} }
