import { useState } from 'react';
import { Dialog } from './Dialog';
import { api, type ExternalTmuxPreview } from '../utils/api';
import type { Session } from '../types';

export function ExternalAttachmentDialog({ session, preview, onClose, onReconnected }: {
  session: Session; preview: ExternalTmuxPreview; onClose: () => void; onReconnected: (value: Session) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const attach = async () => {
    if (busy) return;
    setBusy(true); setError('');
    try {
      const value = await api.reconnectSession(session.id, undefined, preview.selection);
      if (value.id !== session.id) throw new Error('The response does not identify this window.');
      onReconnected(value); onClose();
    } catch (err) { setError(`Attachment was not confirmed. Close this review and reconnect to inspect the current destination. ${String(err)}`); }
    finally { setBusy(false); }
  };
  return <Dialog title="Review external session" subtitle={session.title} onClose={onClose} dismissible={!busy} width={520}>
    <div style={{ padding: 16, display: 'flex', flexDirection: 'column', gap: 16, fontSize: 14, lineHeight: 1.5 }}>
      <p style={{ margin: 0 }}>{preview.status === 'changed'
        ? 'This tmux session differs from the one you last approved.'
        : 'This saved window has no verified link to the current tmux session.'}</p>
      <p style={{ margin: 0 }}>Continuing attaches the session shown below. WebMux cannot confirm it contains the original work. Existing work keeps running.</p>
      <dl style={{ margin: 0 }}>
        <dt style={{ color: '#a9a9c4', fontSize: 12 }}>Session</dt><dd style={{ margin: '0 0 10px' }}>{preview.target} ({preview.session})</dd>
        <dt style={{ color: '#a9a9c4', fontSize: 12 }}>Server socket</dt><dd style={{ margin: 0, overflowWrap: 'anywhere', whiteSpace: 'pre-wrap' }}>{preview.server}</dd>
      </dl>
      {error && <p role="alert" style={{ margin: 0, color: '#ffb86c' }}>{error}</p>}
      <div style={{ display: 'flex', justifyContent: 'flex-end', flexWrap: 'wrap', gap: 8 }}>
        <button style={{ padding: '8px 12px', border: '1px solid #444466', borderRadius: 4, background: '#22223a', color: '#eee', font: 'inherit', cursor: 'pointer' }} disabled={busy} onClick={onClose}>Cancel</button>
        <button style={{ padding: '8px 12px', border: '1px solid #7c6af7', borderRadius: 4, background: '#7c6af7', color: '#fff', font: 'inherit', cursor: 'pointer' }} disabled={busy || !!error} onClick={() => { void attach(); }}>{busy ? 'Attaching…' : 'Attach reviewed session'}</button>
      </div>
    </div>
  </Dialog>;
}
