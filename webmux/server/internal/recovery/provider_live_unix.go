//go:build !windows

package recovery

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// LocalProviderLive reports whether the session-owned tmux provider for id
// still exists on the default tmux server this WebMux process launches into.
// Only a completed has-session reporting absence counts as "gone"; any other
// failure is returned so the caller keeps the registration (refs #1563).
func LocalProviderLive(ctx context.Context, id string) (bool, error) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		return false, errors.New("tmux is unavailable, so the terminal's tmux session cannot be inspected")
	}
	environment := []string{}
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		if name != "TMUX" && name != "TMUX_PANE" {
			environment = append(environment, item)
		}
	}
	return localProviderLive(ctx, tmux, "webmux-"+id, environment)
}

func localProviderLive(ctx context.Context, tmux, session string, environment []string) (bool, error) {
	probe := exec.CommandContext(ctx, tmux, "has-session", "-t", "="+session)
	probe.Env = environment
	var stderr strings.Builder
	probe.Stderr = &stderr
	err := probe.Run()
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		// tmux exits 1 for a missing session or server, but also for an
		// unreachable socket. Only the absence diagnostics prove termination.
		message := stderr.String()
		for _, absent := range []string{"can't find session", "no server running", "(No such file or directory)", "(Connection refused)"} {
			if strings.Contains(message, absent) {
				return false, nil
			}
		}
		return false, errors.New("tmux could not confirm the terminal's session state: " + strings.TrimSpace(message))
	}
	return false, err
}
