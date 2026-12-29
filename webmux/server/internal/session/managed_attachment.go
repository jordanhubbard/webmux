package session

import (
	"errors"
	"path/filepath"
	"slices"
)

var ErrManagedAttachment = errors.New("Managed coding jobs must reconnect through current managed ownership checks")

// EnsureManagedAttachment reuses one pane for an owned native thread. Launch
// arguments are server-derived and use only the supervisor input socket. The
// guard is consumed by this launch; saved argv never authorizes restoration.
func (b *Broker) EnsureManagedAttachment(owner, thread, binding string, argv []string, directory string, guard func() error) (Session, error) {
	return b.ensureManagedAttachment(owner, "", thread, binding, nil, argv, directory, guard)
}

// RebindManagedAttachment reuses a disconnected viewer only after the caller
// verifies a durable replacement of its exact previous worker.
func (b *Broker) RebindManagedAttachment(owner, thread, binding string, previous []string, argv []string, directory string, guard func() error) (Session, error) {
	if len(previous) == 0 || slices.Contains(previous, "") || slices.Contains(previous, binding) {
		return Session{}, ErrManagedAttachment
	}
	return b.ensureManagedAttachment(owner, "", thread, binding, previous, argv, directory, guard)
}

// RecoverManagedAttachment can rebind only the requested pane. Deletion or
// substitution while the caller checks native ownership never creates a pane.
func (b *Broker) RecoverManagedAttachment(owner, pane, thread, binding string, previous []string, argv []string, directory string, guard func() error) (Session, error) {
	if pane == "" || slices.Contains(previous, "") || slices.Contains(previous, binding) {
		return Session{}, ErrManagedAttachment
	}
	return b.ensureManagedAttachment(owner, pane, thread, binding, previous, argv, directory, guard)
}

func (b *Broker) ensureManagedAttachment(owner, pane, thread, binding string, previous []string, argv []string, directory string, guard func() error) (Session, error) {
	if owner == "" || thread == "" || binding == "" || len(argv) < 2 || !filepath.IsAbs(argv[0]) || !filepath.IsAbs(directory) || guard == nil {
		return Session{}, ErrManagedAttachment
	}
	b.managedMu.Lock()
	defer b.managedMu.Unlock()
	if err := guard(); err != nil {
		return Session{}, err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return Session{}, ErrClosed
	}
	var selected *entry
	var rebind bool
	for _, id := range b.order {
		e := b.entries[id]
		if e.value.Owner == owner && e.value.ManagedThread == thread {
			current := e.value.ManagedBinding == binding && slices.Equal(e.value.ExecArgv, argv)
			rebind = slices.Contains(previous, e.value.ManagedBinding) && e.run == nil && e.value.State == "disconnected"
			if selected != nil || e.value.ExecCwd != directory || !current && !rebind {
				b.mu.Unlock()
				return Session{}, ErrManagedAttachment
			}
			selected = e
		}
	}
	if pane != "" && (selected == nil || selected.value.ID != pane) {
		b.mu.Unlock()
		return Session{}, ErrManagedAttachment
	}
	if rebind {
		original := selected.value
		selected.value.ManagedBinding = binding
		selected.value.ExecArgv = slices.Clone(argv)
		if err := b.persistLocked(); err != nil {
			selected.value = original
			b.mu.Unlock()
			return Session{}, err
		}
	}
	if selected == nil {
		id, err := uuid()
		if err != nil {
			b.mu.Unlock()
			return Session{}, err
		}
		limits, err := loadLimits(b.store)
		if err != nil {
			b.mu.Unlock()
			return Session{}, err
		}
		row, col, err := limits.next(b.ownerEntriesLocked(owner), nil, nil)
		if err != nil {
			b.mu.Unlock()
			return Session{}, err
		}
		selected = &entry{value: Session{ID: id, Kind: "terminal", Owner: owner, Transport: "exec", Hostname: "localhost", Username: owner, Cols: 100, Rows: 30, Row: row, Col: col, Title: "Managed Codex", CreatedAt: now(), UpdatedAt: now(), State: "disconnected", ManagedThread: thread, ManagedBinding: binding, ExecArgv: slices.Clone(argv), ExecCwd: directory}}
		b.entries[id] = selected
		b.order = append(b.order, id)
		if err = b.persistLocked(); err != nil {
			delete(b.entries, id)
			b.order = b.order[:len(b.order)-1]
			b.mu.Unlock()
			return Session{}, err
		}
		b.emitLocked(selected, "session.created", map[string]any{"state": "disconnected"})
	}
	if selected.value.Minimized {
		selected.value.Minimized = false
		if err := b.persistLocked(); err != nil {
			selected.value.Minimized = true
			b.mu.Unlock()
			return Session{}, err
		}
	}
	if selected.run != nil && (selected.value.State == "connected" || selected.value.State == "connecting") {
		value := selected.value.clone()
		b.mu.Unlock()
		return value, nil
	}
	old := selected.run
	selected.run = nil
	if old != nil {
		old.stop()
		old.log.stop("managed-reattach")
	}
	b.mu.Unlock()
	if old != nil {
		_ = old.process.Close()
	}
	if err := guard(); err != nil {
		return Session{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.entries[selected.value.ID] != selected {
		return Session{}, ErrClosed
	}
	selected.authorizeFirstLaunch = guard
	err := b.startLocked(selected, "", "")
	selected.authorizeFirstLaunch = nil
	saved := b.persistLocked()
	return selected.value.clone(), errors.Join(err, saved)
}

// RetireManagedAttachments closes only browser-facing CLI clients. Supervisor
// input fencing and positive worker stop remain independent native operations.
// Retained panes and their logs are kept, and cannot generically reconnect.
func (b *Broker) RetireManagedAttachments(owner, thread string) error {
	b.managedMu.Lock()
	defer b.managedMu.Unlock()
	b.mu.Lock()
	var clients []process
	changed := false
	for _, e := range b.entries {
		if e.value.Owner != owner || e.value.ManagedThread != thread {
			continue
		}
		if e.run == nil && e.authorizeFirstLaunch == nil && e.value.State == "disconnected" && !e.value.Persistent {
			continue
		}
		changed = true
		e.authorizeFirstLaunch = nil
		if r := e.run; r != nil {
			r.inputEpoch.Add(1)
			r.stop()
			r.log.stop("managed-handoff")
			clients = append(clients, r.process)
			e.run = nil
		}
		e.value.State = "disconnected"
		e.value.Persistent = false
		e.value.UpdatedAt = now()
		b.broadcastLocked(e, Event{"type": "status", "session_id": e.value.ID, "state": "disconnected"})
	}
	var err error
	if changed {
		err = b.persistLocked()
	}
	b.mu.Unlock()
	for _, p := range clients {
		err = errors.Join(err, p.Close())
	}
	return err
}
