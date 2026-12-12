import { useEffect, useId, useRef, useState } from 'react';
import { api } from '../utils/api';

function recoveryID(): string {
  // Recover is also available over HTTP on trusted LAN hosts.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 15) | 64;
  bytes[8] = (bytes[8] & 63) | 128;
  const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

async function recover(sessionId: string, signal: AbortSignal): Promise<string> {
  let view = await api.getSessionRecovery(sessionId);
  if (signal.aborted) return '';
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
  if (view.state?.intent?.outcome === 'uncertain') throw new Error('Recovery may have started. Check the terminal before continuing.');
  if (!view.waiting || !view.instance || !view.state || view.host_revision == null) {
    if (!view.live || view.state?.pending || helperStarting()) {
      throw new Error('The recovery helper is still unavailable. Try Recover again shortly.');
    }
    return reconnected ? 'Terminal reconnected.' : 'Terminal is already connected.';
  }

  const kind = view.can_resume_cli ? 'native' : view.can_choose_native ? 'native-picker' : 'shell';
  const result = await api.recoverSession(sessionId, {
    id: recoveryID(), kind, revision: view.state.revision, host_revision: view.host_revision,
    instance: view.instance, confirm: true,
  });
  if (result.outcome !== 'consumed') throw new Error('Recovery may have started. Check the terminal before continuing.');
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
      const result = await recover(sessionId, controller.signal);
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
    {message && <span id={messageId} className="terminal-recovery-message" role={failed ? 'alert' : 'status'}>{message}</span>}
  </div>;
}
