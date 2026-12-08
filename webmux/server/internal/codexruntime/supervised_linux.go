//go:build linux

package codexruntime

import (
	"context"
	"path/filepath"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

// StartSupervisedManagedWorker starts only an official, qualified app-server,
// with its lifetime witness held by an independent private supervisor service.
// The controller allocates/persists directory before calling this operation;
// retries retain the same launch rather than creating another execution.
//
// The returned worker owns observation only. Closing/restarting the HTTP server
// cannot close the supervisor's witness. Retain a nonzero ticket even on error
// and reconcile it; absence or timeout never grants a new launch or destination.
func StartSupervisedManagedWorker(ctx context.Context, in ManagedLaunch, directory string) (*ManagedWorker, workersupervisor.Ticket, error) {
	if err := validateManagedLaunch(in); err != nil {
		return nil, workersupervisor.Ticket{}, err
	}
	socket := filepath.Join(directory, "native.sock")
	ticket, err := workersupervisor.Prepare(directory, executiondomain.Spec{Command: []string{in.Binary, "app-server", "--listen", "unix://" + socket}, Dir: in.Directory, Environment: map[string]string{"HOME": in.AccountHome, "CODEX_HOME": in.NativeHome}}, in.BinarySHA256)
	if err != nil {
		return nil, ticket, err
	}
	client, err := workersupervisor.Start(ctx, ticket)
	if client != nil {
		defer client.Close()
	}
	if err != nil {
		return nil, ticket, err
	}
	state, err := client.State(ctx)
	if err != nil || state.Phase != "running" {
		return nil, ticket, ErrUnavailable
	}
	observer, err := executiondomain.Observe(ctx, state.Domain)
	if err != nil {
		return nil, ticket, err
	}
	worker, err := connectManagedWorker(ctx, &ManagedWorker{observer: observer, socket: socket, supervision: ticket}, in, state.Domain)
	return worker, ticket, err
}
