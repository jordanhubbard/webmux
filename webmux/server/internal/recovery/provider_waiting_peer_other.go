//go:build !windows && !linux && !darwin

package recovery

import "context"

func waitingSocketOwnsPane(context.Context, string, string) bool {
	return false
}
