import { useEffect, useId, useRef, useState } from 'react';
import type { RecoveryRequest, SessionRecovery } from '../types';
import { Dialog } from './Dialog';
import { ApiError, api } from '../utils/api';

export function recoveryID(): string {
  // Recover is also available over HTTP on trusted LAN hosts.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 15) | 64;
  bytes[8] = (bytes[8] & 63) | 128;
  const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

function recoveryKind(view: SessionRecovery): RecoveryRequest['kind'] {
  return view.can_resume_cli ? 'native' : view.can_choose_native ? 'native-picker' : 'shell';
}

const recoveryUncertain = 'Recovery may have started. Check the terminal before continuing.';

async function submitRecovery(sessionId: string, input: RecoveryRequest, signal: AbortSignal): Promise<string> {
  try {
    return (await api.recoverSession(sessionId, input)).outcome;
  } catch (error) {
    if (error instanceof ApiError || signal.aborted) throw error;
    // A lost reply can follow a durable acceptance. Read the receipt for this
    // action without dispatching it again or treating another action as ours.
    const status = await api.getSessionRecovery(sessionId).catch(() => null);
    const receipt = status?.state?.intent;
    return receipt?.id === input.id ? receipt.outcome : 'uncertain';
  }
}

async function recover(sessionId: string, signal: AbortSignal, showReview: (review: SessionRecovery) => void): Promise<string> {
  let view = await api.getSessionRecovery(sessionId);
  if (signal.aborted) return '';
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

  const kind = recoveryKind(view);
  const activity = view.state.activity;
  if (kind === 'shell' && activity?.cli) {
    const reason = activity.configuration?.manual_reason || 'WebMux could not reopen the saved conversation.';
    throw new Error(`${reason} The terminal is still waiting.`);
  }
  const input = {
    id: recoveryID(), kind, revision: view.state.revision, host_revision: view.host_revision,
    instance: view.instance, confirm: true,
  };
  let outcome;
  try {
    outcome = await submitRecovery(sessionId, input, signal);
  } catch (error) {
    // This response confirms that the broker never dispatched the action.
    if (!(error instanceof ApiError && error.status === 409 &&
      (error.body as { code?: string } | null)?.code === 'recovery-preview-stale')) throw error;
    if (signal.aborted) return '';
    const fresh = await api.getSessionRecovery(sessionId);
    if (signal.aborted) return '';
    if (!fresh.waiting || !fresh.state || fresh.state.revision <= input.revision ||
      fresh.instance !== input.instance || fresh.host_revision !== input.host_revision ||
      fresh.lifecycle_owner !== view.lifecycle_owner || recoveryKind(fresh) !== kind ||
      JSON.stringify(fresh.state.activity) !== JSON.stringify(view.state.activity) ||
      JSON.stringify(fresh.state.intent) !== JSON.stringify(view.state.intent)) throw error;
    outcome = await submitRecovery(sessionId, { ...input, revision: fresh.state.revision }, signal);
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
  const [review, setReview] = useState<SessionRecovery>();
  const remote = sessionId.startsWith('@');
  useEffect(() => () => action.current?.abort(), []);

  const start = async () => {
    if (action.current) return;
    const controller = new AbortController();
    action.current = controller;
    setBusy(true);
    setMessage('');
    setFailed(false);
    try {
      const result = await recover(sessionId, controller.signal, setReview);
      if (!controller.signal.aborted) setMessage(result);
    } catch (cause) {
      if (!controller.signal.aborted) {
        setFailed(true);
        setMessage(cause instanceof Error ? cause.message : 'Recovery failed. Try Recover again.');
      }
    } finally {
      action.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  };

  return <div className="terminal-recovery">
    <button type="button" aria-label="Recover work" disabled={busy || remote}
      aria-describedby={message ? messageId : undefined}
      title={remote ? 'Open the owning server to recover this session' : 'Recover this session'}
      onClick={() => { void start(); }}>{busy ? 'Recovering…' : 'Recover'}</button>
    {review && <Dialog title="Saved Codex conversation excerpt" subtitle={review.message} onClose={() => setReview(undefined)} width={760}>
      {review.history_available
        ? <pre style={{ maxHeight: '60vh', overflow: 'auto', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{review.history}</pre>
        : <p>The saved conversation excerpt is unavailable.</p>}
    </Dialog>}
    {message && <span id={messageId} className="terminal-recovery-message" role={failed ? 'alert' : 'status'}>{message}</span>}
  </div>;
}
