import { useEffect, useId, useRef, useState } from 'react';
import type { RecoveryRequest, SessionRecovery } from '../types';
import { Dialog } from './Dialog';
import { ApiError, api } from '../utils/api';
import { recoveryID, recoveryUncertain, submitRecovery } from '../utils/recovery';

function recoveryKind(view: SessionRecovery): RecoveryRequest['kind'] {
  return view.can_resume_cli ? 'native' : view.can_choose_native ? 'native-picker' : 'shell';
}

class ManualRecoveryUnavailable extends Error {}

function shellAvailable(view: SessionRecovery): boolean {
  const outcome = view.state?.intent?.outcome;
  return view.lifecycle_owner === 'webmux' && !!view.live && !!view.waiting &&
    !!view.instance && !!view.state && view.host_revision != null &&
    (!outcome || outcome === 'rejected');
}

async function recover(sessionId: string, signal: AbortSignal, showReview: (review: SessionRecovery) => void, shellOnly = false): Promise<string> {
  let view = await api.getSessionRecovery(sessionId);
  if (signal.aborted) return '';
  if (shellOnly && !shellAvailable(view)) throw new Error('The waiting terminal changed. Review its recovery state before opening a shell.');
  if (view.managed_review) {
    const review = await api.getSessionRecoveryHistory(sessionId, signal);
    if (signal.aborted) return '';
    if (!review.managed_review) throw new Error('The managed handoff state changed. Click Recover to try again.');
    showReview(review);
    return '';
  }
  const reconnected = !view.live || view.lifecycle_owner === 'managed-native';
  if (reconnected) {
    const session = await api.reconnectInactiveSession(sessionId);
    if (signal.aborted) return '';
    window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: session.id } }));
    if (view.lifecycle_owner !== 'webmux') return 'Terminal reconnected.';
    view = await api.getSessionRecovery(sessionId);
  }

  // A reconnect can start the provider before its authenticated control is ready.
  const deadline = performance.now() + 8_000;
  const helperStarting = () => !view.waiting && !view.shell_ready && view.state?.disposition !== 'reattached' &&
    (reconnected || view.state?.pending);
  while (helperStarting() && performance.now() < deadline && !signal.aborted) {
    await new Promise(resolve => setTimeout(resolve, 250));
    if (signal.aborted) return '';
    view = await api.getSessionRecovery(sessionId);
  }
  if (signal.aborted) return '';
  if (view.state?.intent?.outcome === 'requested') return 'Recovery is already in progress.';
  if (view.state?.intent?.outcome === 'uncertain') throw new Error(recoveryUncertain);
  if (!view.waiting || !view.instance || !view.state || view.host_revision == null) {
    if (view.state?.disposition === 'native-recovery-failed') throw new Error(view.message);
    if (!view.live || view.state?.pending || helperStarting()) {
      throw new Error('The recovery helper is still unavailable. Try Recover again shortly.');
    }
    return reconnected ? 'Terminal reconnected.' : 'Terminal is already connected.';
  }

  const kind = shellOnly ? 'shell' : recoveryKind(view);
  const activity = view.state.activity;
  if (kind === 'shell' && activity?.cli && !shellOnly) {
    const reason = activity.configuration?.manual_reason || 'WebMux could not reopen the saved conversation.';
    throw new ManualRecoveryUnavailable(`${reason} The terminal is still waiting.`);
  }
  const input = {
    id: recoveryID(), kind, revision: view.state.revision, host_revision: view.host_revision,
    instance: view.instance, confirm: true,
  };
  let outcome;
  try {
    outcome = await submitRecovery(sessionId, input.id, () => api.recoverSession(sessionId, input), signal);
  } catch (error) {
    // This response confirms that the broker never dispatched the action.
    if (!(error instanceof ApiError && error.status === 409 &&
      (error.body as { code?: string } | null)?.code === 'recovery-preview-stale')) throw error;
    if (signal.aborted) return '';
    const fresh = await api.getSessionRecovery(sessionId);
    if (signal.aborted) return '';
    if (!fresh.waiting || !fresh.state || fresh.state.revision <= input.revision ||
      fresh.instance !== input.instance || fresh.host_revision !== input.host_revision ||
      fresh.lifecycle_owner !== view.lifecycle_owner || (shellOnly ? !shellAvailable(fresh) : recoveryKind(fresh) !== kind) ||
      JSON.stringify(fresh.state.activity) !== JSON.stringify(view.state.activity) ||
      JSON.stringify(fresh.state.intent) !== JSON.stringify(view.state.intent)) throw error;
    const updated = { ...input, revision: fresh.state.revision };
    outcome = await submitRecovery(sessionId, updated.id, () => api.recoverSession(sessionId, updated), signal);
  }
  if (signal.aborted) return '';
  if (outcome === 'requested') return 'Recovery is already in progress.';
  if (outcome !== 'consumed') throw new Error(recoveryUncertain);
  // Consumption confirms the worker has accepted the request. Provider startup follows.
  if (kind === 'native') return 'Opening the saved conversation in the terminal.';
  if (kind === 'native-picker') return 'Select your saved conversation in the terminal.';
  return 'Opening a shell in the terminal.';
}

export function RecoveryButton({ sessionId }: { sessionId: string }) {
  const action = useRef<AbortController | null>(null);
  const messageId = useId();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState('');
  const [failed, setFailed] = useState(false);
  const [offerShell, setOfferShell] = useState(false);
  const [review, setReview] = useState<SessionRecovery>();
  const remote = sessionId.startsWith('@');
  useEffect(() => () => action.current?.abort(), []);

  const start = async (shellOnly = false) => {
    if (action.current) return;
    const controller = new AbortController();
    action.current = controller;
    setBusy(true);
    setMessage('');
    setFailed(false);
    setOfferShell(false);
    try {
      const result = await recover(sessionId, controller.signal, setReview, shellOnly);
      if (!controller.signal.aborted) setMessage(result);
    } catch (cause) {
      if (!controller.signal.aborted) {
        setFailed(true);
        setMessage(cause instanceof Error ? cause.message : 'Recovery failed. Try Recover again.');
        if (!shellOnly && (cause instanceof ManualRecoveryUnavailable || cause instanceof ApiError && cause.status === 400)) {
          const fresh = await api.getSessionRecovery(sessionId).catch(() => null);
          if (!controller.signal.aborted && fresh && shellAvailable(fresh)) {
            // A native refusal can be uncertain even when returned as HTTP 400.
            // Offer a distinct user choice only after reading a settled worker.
            setOfferShell(cause instanceof ManualRecoveryUnavailable || fresh.state?.intent?.outcome === 'rejected');
          }
        }
      }
    } finally {
      action.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  };

  return <div className="terminal-recovery">
    <button type="button" aria-label="Recover work" disabled={busy || remote}
      aria-describedby={!failed && message ? messageId : undefined}
      title={remote ? 'Open the owning server to recover this session' : 'Recover this session'}
      onClick={() => { void start(); }}>{busy ? 'Recovering…' : 'Recover'}</button>
    {review && <Dialog title="Saved Codex conversation excerpt" subtitle={review.message} onClose={() => setReview(undefined)} width={760}>
      {review.history_available
        ? <pre style={{ maxHeight: '60vh', overflow: 'auto', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{review.history}</pre>
        : <p>The saved conversation excerpt is unavailable.</p>}
    </Dialog>}
    {failed && message && <Dialog title="Could not recover work" onClose={() => { setFailed(false); setMessage(''); }}>
      <p role="alert">{message}</p>
      {offerShell && <button type="button" disabled={busy} onClick={() => { void start(true); }}>Open a shell instead</button>}
    </Dialog>}
    {!failed && message && <span id={messageId} className="terminal-recovery-message" role="status">{message}</span>}
  </div>;
}
