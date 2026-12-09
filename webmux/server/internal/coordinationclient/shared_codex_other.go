//go:build !darwin && !linux

package coordinationclient

import "context"

type SharedCodexLaunch struct {
	Server string
	Args   []string
	Status string
	Close  func()
	Native <-chan string
}

func PrepareSharedCodexLaunch(_ context.Context, _, _, _, _ string, args []string, _ func() error) (SharedCodexLaunch, error) {
	return SharedCodexLaunch{Args: append([]string(nil), args...), Status: "mcp-shared-launch-unavailable"}, nil
}
