import { useCallback, useEffect, useRef, useState } from 'react';
import { presentationApi, type PresentationRequest, type PresentationWindow } from '../utils/api';
import { InputBroadcastProvider } from '../contexts/InputBroadcastContext';
import { Terminal } from './Terminal';
import type { ConnectionState } from '../types';
import { Dialog } from './Dialog';
import './PresentationReceiver.css';

interface View {
  operation: PresentationRequest;
  receiver: PresentationWindow;
  joined: boolean;
}

// A receiver belongs to this document only. Never persist its private proof or
// recreate a consumed view from receipts after reload or an uncertain claim.
export function PresentationReceiver({ fontSize, fontFamily }: { fontSize: number; fontFamily: string }) {
  const [receiver, setReceiver] = useState<PresentationWindow | null>(null);
  const [requests, setRequests] = useState<PresentationRequest[]>([]);
  const [views, setViews] = useState<View[]>([]);
  const [active, setActive] = useState('');
  const [show, setShow] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [label, setLabel] = useState('My WebMux window');
  const mounted = useRef(true);
  const registration = useRef<PresentationWindow | null>(null);
  const consumed = useRef(new Set<string>());
  const viewsRef = useRef(views); viewsRef.current = views;
  const acknowledging = useRef(new Set<string>());
  const acknowledged = useRef(new Set<string>());

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      const value = registration.current;
      if (value) void presentationApi.close(value).catch(() => {});
    };
  }, []);

  const claim = useCallback(async (value: PresentationWindow, operation: PresentationRequest) => {
    if (document.visibilityState !== 'visible' || consumed.current.has(operation.operation_id)) return;
    // Mark before the request: a lost response is uncertain, never a retry that
    // could insert another tab. Read the original receipt instead.
    consumed.current.add(operation.operation_id);
    try {
      const result = await presentationApi.action(value, operation, 'claim');
      if (!mounted.current) return;
      if (!result.first) {
        setError('This view request was already consumed. Its original outcome may be uncertain.');
        return;
      }
      if (registration.current !== value || document.visibilityState !== 'visible' || result.request.expires_at_ms <= Date.now()) {
        setError('View was consumed before this window could display it. Its outcome remains uncertain.');
        return;
      }
      setViews(previous => previous.some(view => view.operation.view_id === result.request.view_id) ? previous :
        [...previous, { operation: result.request, receiver: value, joined: false }]);
      setActive(result.request.view_id);
      setShow(true);
    } catch (cause) {
      if (mounted.current) setError('View outcome uncertain: ' + String(cause));
    }
  }, []);

  useEffect(() => {
    if (!receiver) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const result = await presentationApi.poll(receiver);
        if (stopped) return;
        setRequests(result.requests);
        for (const operation of result.requests) if (operation.phase === 'queued') await claim(receiver, operation);
      } catch (cause) {
        if (!stopped) setError('Window receiver needs attention: ' + String(cause));
      } finally {
        if (!stopped) timer = setTimeout(() => { void poll(); }, 2500);
      }
    };
    void poll();
    return () => { stopped = true; clearTimeout(timer); };
  }, [receiver, claim]);

  const acknowledge = useCallback(async (view: View) => {
    const id = view.operation.view_id;
    if (acknowledged.current.has(id) || acknowledging.current.has(id)) return;
    acknowledging.current.add(id);
    try {
      await presentationApi.action(view.receiver, view.operation, 'rendered');
      acknowledged.current.add(id);
      if (mounted.current) setError('');
    } catch (cause) {
      if (mounted.current) setError('View is visible; its acknowledgment is uncertain: ' + String(cause));
    } finally { acknowledging.current.delete(id); }
  }, []);

  useEffect(() => {
    if (!show) return;
    let frame = 0;
    const check = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        frame = requestAnimationFrame(() => {
          const view = viewsRef.current.find(candidate => candidate.operation.view_id === active);
          const panel = document.getElementById('presentation-view-' + active);
          if (view?.joined && panel && document.visibilityState === 'visible' &&
              panel.getBoundingClientRect().width > 0 && panel.getBoundingClientRect().height > 0) void acknowledge(view);
        });
      });
    };
    check();
    document.addEventListener('visibilitychange', check);
    // Only acknowledgment may retry. Claim and tab insertion never retry here.
    const timer = setInterval(check, 5000);
    return () => { cancelAnimationFrame(frame); clearInterval(timer); document.removeEventListener('visibilitychange', check); };
  }, [active, show, views, acknowledge]);

  const enable = async () => {
    setBusy(true); setError('');
    try {
      const value = await presentationApi.register(label);
      if (!mounted.current) { void presentationApi.close(value).catch(() => {}); return; }
      registration.current = value; setReceiver(value);
    } catch (cause) { if (mounted.current) setError(String(cause)); }
    finally { if (mounted.current) setBusy(false); }
  };
  const disable = async () => {
    if (!receiver) return;
    setBusy(true);
    try {
      await presentationApi.close(receiver);
      registration.current = null; setReceiver(null); setRequests([]);
    } catch (cause) { setError(String(cause)); }
    finally { setBusy(false); }
  };
  const review = async (operation: PresentationRequest, action: 'approve' | 'deny') => {
    if (!receiver) return;
    setBusy(true);
    try {
      const result = await presentationApi.action(receiver, operation, action);
      setRequests(previous => previous.filter(item => item.operation_id !== operation.operation_id));
      if (action === 'approve') await claim(receiver, result.request);
    } catch (cause) { setError(String(cause)); }
    finally { setBusy(false); }
  };
  const closeView = (id: string) => {
    const remaining = views.filter(view => view.operation.view_id !== id);
    setViews(remaining);
    if (active === id) setActive(remaining[0]?.operation.view_id ?? '');
    if (!remaining.length) setShow(false);
  };

  return <div className="presentation-receiver" aria-label="Remote view requests">
    {!receiver ? <>
      <input aria-label="Receiving window label" value={label} maxLength={100} onChange={event => setLabel(event.target.value)} />
      <button disabled={busy || !label.trim()} onClick={() => { void enable(); }}>Enable view requests in this window</button>
    </> : <>
      <span>{receiver.label} · Window <code>{receiver.window_id}</code></span>{' '}
      <button disabled={busy} onClick={() => { void disable(); }}>Disable view requests</button>
    </>}
    {views.length > 0 && <button onClick={() => setShow(true)}>Session views ({views.length})</button>}
    {error && <p role="alert">{error}</p>}
    {requests.filter(operation => operation.phase === 'review').map(operation =>
      <div key={operation.operation_id}>
        Open an additional view of <strong>{operation.title || operation.session_id}</strong> in {receiver?.label}?
        Requested by {operation.requester}.
        <button disabled={busy} onClick={() => { void review(operation, 'approve'); }}>Approve view</button>
        <button disabled={busy} onClick={() => { void review(operation, 'deny'); }}>Deny</button>
      </div>)}
    {requests.filter(operation => operation.phase === 'claimed' && !views.some(view => view.operation.view_id === operation.view_id)).map(operation =>
      <p key={operation.operation_id}>The original view request for {operation.title} was consumed; its visible outcome is uncertain.</p>)}
    {show && views.length > 0 && <Dialog title="Session views" width={1000} onClose={() => setShow(false)}>
      <div role="tablist" aria-label="Additional session views">
        {views.map(view => <span key={view.operation.view_id}>
          <button role="tab" aria-selected={active === view.operation.view_id} aria-controls={'presentation-view-' + view.operation.view_id}
            onClick={() => setActive(view.operation.view_id)}>{view.operation.title || view.operation.session_id}</button>
          <button aria-label={'Close view ' + view.operation.title} onClick={() => closeView(view.operation.view_id)}>×</button>
        </span>)}
      </div>
      {views.map(view => <div key={view.operation.view_id} id={'presentation-view-' + view.operation.view_id}
        role="tabpanel" aria-label={view.operation.title || view.operation.session_id}
        style={{ height: '60vh', position: 'relative', display: active === view.operation.view_id ? 'block' : 'none' }}>
        <InputBroadcastProvider>
          <PresentationTerminal view={view} fontSize={fontSize} fontFamily={fontFamily}
            onJoined={() => setViews(previous => previous.map(item => item.operation.view_id === view.operation.view_id && !item.joined ? { ...item, joined: true } : item))} />
        </InputBroadcastProvider>
      </div>)}
    </Dialog>}
  </div>;
}

function PresentationTerminal({ view, fontSize, fontFamily, onJoined }: {
  view: View; fontSize: number; fontFamily: string; onJoined: () => void;
}) {
  const [state, setState] = useState<ConnectionState>('connecting');
  return <Terminal sessionId={view.operation.session_id} presentationOperation={view.operation.operation_id}
    onInitialView={onJoined} fontSize={fontSize} fontFamily={fontFamily} state={state}
    autoScroll onStateChange={setState} onTransportChange={() => {}} onViewerUpdate={() => {}} onFocusGained={() => {}} />;
}
