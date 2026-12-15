import { useEffect, useState, type FormEvent } from 'react';
import type { RecoveryRequest, SessionCheckpoint, SessionCheckpointList } from '../types';
import { api } from '../utils/api';
import { Dialog } from './Dialog';
import { recoveryID, recoveryUncertain, submitRecovery } from '../utils/recovery';

export function CheckpointButton({ sessionId }: { sessionId: string }) {
  const [open, setOpen] = useState(false);
  const remote = sessionId.startsWith('@');
  return <>
    <button type="button" aria-label="Checkpoints" aria-haspopup="dialog" disabled={remote}
      title={remote ? 'Open the owning server to manage checkpoints' : 'Manage session checkpoints'}
      onClick={() => setOpen(true)}>
      <svg width="14" height="14" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
        <path d="M5 3h10v14l-5-3-5 3z" strokeLinejoin="round" />
      </svg>
    </button>
    {open && <CheckpointManager sessionId={sessionId} onClose={() => setOpen(false)} />}
  </>;
}

function CheckpointManager({ sessionId, onClose }: { sessionId: string; onClose: () => void }) {
  const [list, setList] = useState<SessionCheckpointList>();
  const [name, setName] = useState('');
  const [editing, setEditing] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    void api.getSessionCheckpoints(sessionId, controller.signal).then(setList, cause => {
      if (!controller.signal.aborted) setError(errorMessage(cause));
    });
    return () => controller.abort();
  }, [sessionId]);

  const perform = async (operation: () => Promise<void>) => {
    setBusy(true);
    setError('');
    try {
      await operation();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  const save = (event: FormEvent) => {
    event.preventDefault();
    void perform(async () => {
      setList(await api.editSessionCheckpoint(sessionId, editing, name));
      setEditing(null);
      setName('');
    });
  };

  const remove = (checkpoint: SessionCheckpoint) => perform(async () => {
    setList(await api.editSessionCheckpoint(sessionId, checkpoint.id, null));
    if (editing === checkpoint.id) {
      setEditing(null);
      setName('');
    }
  });

  const restore = (checkpoint: SessionCheckpoint) => perform(async () => {
    const view = await api.getSessionRecovery(sessionId);
    if (!view.waiting || !view.instance || view.host_revision == null || !view.state) {
      throw new Error('The session is no longer waiting for recovery. Refresh the checkpoints.');
    }
    const input: RecoveryRequest = {
      id: recoveryID(), kind: 'native', confirm: true, instance: view.instance,
      revision: view.state.revision, host_revision: view.host_revision,
    };
    const outcome = await submitRecovery(sessionId, input.id, () => api.restoreSessionCheckpoint(sessionId, checkpoint.id, input));
    if (outcome !== 'consumed') throw new Error(recoveryUncertain);
    onClose();
  });

  return <Dialog title="Checkpoints" subtitle="Restore reopens the original saved conversation." onClose={onClose} dismissible={!busy} width={480}>
    <div className="checkpoint-manager">
      {error && <p role="alert">{error}</p>}
      {!list && !error && <p role="status">Loading checkpoints…</p>}
      {list && list.items.length === 0 && <p>No saved checkpoints.</p>}
      {list && list.items.length > 0 && <ul>
        {list.items.map(checkpoint => <li key={checkpoint.id}>
          <div>
            <strong>{checkpoint.name}</strong>
            {checkpoint.created_at && <time dateTime={checkpoint.created_at}>
              {new Date(checkpoint.created_at).toLocaleString()}
            </time>}
          </div>
          <div className="checkpoint-buttons">
            <button type="button" disabled={busy || !checkpoint.can_restore}
              title={checkpoint.can_restore ? undefined : 'Available when this terminal is awaiting recovery'}
              onClick={() => { void restore(checkpoint); }}>Restore</button>
            {!checkpoint.automatic && <button type="button" disabled={busy}
              onClick={() => { setEditing(checkpoint.id); setName(checkpoint.name); }}>Rename</button>}
            <button type="button" disabled={busy} onClick={() => { void remove(checkpoint); }}>Delete</button>
          </div>
        </li>)}
      </ul>}
      {(list?.can_create || editing) && <form onSubmit={save}>
        <input aria-label="Checkpoint name" placeholder="Checkpoint name" value={name} maxLength={80}
          disabled={busy} onChange={event => setName(event.target.value)} required />
        <button type="submit" disabled={busy || !name.trim()}>{editing ? 'Save name' : 'Create checkpoint'}</button>
        {editing && <button type="button" disabled={busy}
          onClick={() => { setEditing(null); setName(''); }}>Cancel</button>}
      </form>}
      {list && !list.can_create && !list.items.length && <p>Open a supported native conversation to create a checkpoint.</p>}
      <button type="button" disabled={busy} onClick={() => { void perform(async () => setList(await api.getSessionCheckpoints(sessionId))); }}>
        Refresh
      </button>
    </div>
  </Dialog>;
}

function errorMessage(cause: unknown): string {
  return cause instanceof Error ? cause.message : 'Could not manage checkpoints.';
}
