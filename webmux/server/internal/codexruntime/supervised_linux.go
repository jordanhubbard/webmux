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
	return startSupervisedManagedWorker(ctx, in, directory, "")
}

func StartSupervisedReviewWorker(ctx context.Context, in ManagedLaunch, directory, discardKey string) (*ManagedWorker, workersupervisor.Ticket, error) {
	if discardKey == "" {
		return nil, workersupervisor.Ticket{}, workersupervisor.ErrInvalid
	}
	return startSupervisedManagedWorker(ctx, in, directory, discardKey)
}

func startSupervisedManagedWorker(ctx context.Context, in ManagedLaunch, directory, discardKey string) (*ManagedWorker, workersupervisor.Ticket, error) {
	if err := validateManagedLaunch(in); err != nil {
		return nil, workersupervisor.Ticket{}, err
	}
	socket := filepath.Join(directory, "native.sock")
	spec := executiondomain.Spec{Command: []string{in.Binary, "app-server", "--listen", "unix://" + socket}, Dir: in.Directory, Environment: map[string]string{"HOME": in.AccountHome, "CODEX_HOME": in.NativeHome}}
	var ticket workersupervisor.Ticket
	var err error
	if discardKey == "" {
		ticket, err = workersupervisor.PrepareNative(directory, spec, in.BinarySHA256)
	} else {
		ticket, err = workersupervisor.PrepareNativeReview(directory, spec, in.BinarySHA256, discardKey)
	}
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

// ReconnectSupervisedManagedWorker observes only a live, already retained exact
// launch. It cannot create launch metadata, spawn a helper or recreate Domain
// stop authority. An unfinished launch remains uncertain rather than replayed.
func ReconnectSupervisedManagedWorker(ctx context.Context, in ManagedLaunch, directory string) (*ManagedWorker, error) {
	if err := validateManagedLaunch(in); err != nil {
		return nil, err
	}
	socket := filepath.Join(directory, "native.sock")
	ticket, err := workersupervisor.Lookup(directory, executiondomain.Spec{Command: []string{in.Binary, "app-server", "--listen", "unix://" + socket}, Dir: in.Directory, Environment: map[string]string{"HOME": in.AccountHome, "CODEX_HOME": in.NativeHome}}, in.BinarySHA256)
	if err != nil {
		return nil, err
	}
	client, err := workersupervisor.Open(ticket)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	state, err := client.State(ctx)
	if err != nil || state.Phase != "running" {
		return nil, workersupervisor.ErrRetained
	}
	observer, err := executiondomain.Observe(ctx, state.Domain)
	if err != nil {
		return nil, err
	}
	return connectManagedWorker(ctx, &ManagedWorker{observer: observer, socket: socket, supervision: ticket}, in, state.Domain)
}

// InteractiveArguments exposes the supervisor's fenced viewer socket, never
// the real native controller socket. Old unproxied workers remain unattached.
func (w *ManagedWorker) InteractiveArguments(ctx context.Context) ([]string, error) {
	v, err := w.InteractiveLaunch(ctx)
	if err != nil {
		return nil, err
	}
	return []string{"--remote", "unix://" + v.Socket}, nil
}

func (w *ManagedWorker) InteractiveLaunch(ctx context.Context) (workersupervisor.ViewerLaunch, error) {
	var empty workersupervisor.ViewerLaunch
	if w.Check() != nil || w.supervision.ID == "" {
		return empty, ErrUnavailable
	}
	client, err := workersupervisor.Open(w.supervision)
	if err != nil {
		return empty, err
	}
	defer client.Close()
	v, err := client.ViewerLaunch(ctx)
	if err != nil || v.Domain != w.peer.Domain || v.BinarySHA256 != w.peer.BinarySHA256 || v.NativeHome != w.NativeHome() {
		return empty, ErrUnavailable
	}
	return v, nil
}
