import { useEffect, useRef, useCallback } from 'react';
import { buildWsUrl } from '../utils/api';
import type { WebSocketMessage } from '../types';
import { signalAuthExpired } from '../utils/authSession';

interface UseWebSocketOptions {
  sessionId: string;
  presentationOperation?: string;
  enabled?: boolean;
  queueInputWhileInitializing?: boolean;
  snapshotProfile?: string;
  onMessage: (msg: WebSocketMessage) => void;
  onOpen?: () => void;
  onClose?: () => void;
  onUnauthorized?: () => void;
  onRendererUnsupported?: (pendingInput: string) => void;
  onSendError?: (message: string) => void;
}

export interface WebSocketHandle {
  send: (msg: WebSocketMessage) => void;
  close: () => void;
  getInputTarget: () => string | undefined;
}

const MAX_PENDING_BYTES = 512 * 1024;
const INITIAL_DELAY_MS = 1000;
const MAX_DELAY_MS = 30_000;
const VIEWER_TIMEOUT_MS = 20_000;

export function useWebSocket(options: UseWebSocketOptions): WebSocketHandle {
  const wsRef = useRef<WebSocket | null>(null);
  const inputTargetRef = useRef<string | undefined>(undefined);
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const heartbeatTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const clearHeartbeat = useCallback(() => {
    if (heartbeatTimerRef.current !== null) clearTimeout(heartbeatTimerRef.current);
    heartbeatTimerRef.current = null;
  }, []);
  const attemptRef = useRef(0);
  const closedRef = useRef(false);
  const getInputTarget = useCallback(() => {
    if (!closedRef.current && wsRef.current?.readyState === WebSocket.OPEN) return inputTargetRef.current;
  }, []);
  // Messages sent before the socket reaches OPEN (e.g. the initial terminal
  // fit/resize, which fires synchronously on mount while the handshake is
  // still in flight) are queued here and flushed in order once onopen fires,
  // instead of being silently dropped.
  const pendingRef = useRef<string[]>([]);
  const pendingBytesRef = useRef(0);
  const pendingRouteRef = useRef<string | undefined>(undefined);
  const pendingInputRef = useRef(false);
  const unacceptedInputRef = useRef<string[]>([]);
  const unacceptedBytesRef = useRef(0);
  const viewerAcceptedRef = useRef(false);
  const connectedOnceRef = useRef(false);
  const onSendErrorRef = useRef(options.onSendError);
  onSendErrorRef.current = options.onSendError;
  const onRendererUnsupportedRef = useRef(options.onRendererUnsupported);
  onRendererUnsupportedRef.current = options.onRendererUnsupported;

  const { sessionId, onMessage, onOpen, onClose, onUnauthorized, enabled = true, snapshotProfile, presentationOperation, queueInputWhileInitializing = false } = options;
  // The snapshot profile belongs to the renderer, not the input destination.
  const route = JSON.stringify([sessionId, presentationOperation]);

  const onMessageRef = useRef(onMessage);
  const onOpenRef = useRef(onOpen);
  const onCloseRef = useRef(onClose);
  const onUnauthorizedRef = useRef(onUnauthorized);
  useEffect(() => { onMessageRef.current = onMessage; }, [onMessage]);
  useEffect(() => { onOpenRef.current = onOpen; }, [onOpen]);
  useEffect(() => { onCloseRef.current = onClose; }, [onClose]);
  useEffect(() => { onUnauthorizedRef.current = onUnauthorized; }, [onUnauthorized]);

  useEffect(() => {
    const closeExpiredConnection = () => {
      closedRef.current = true;
      if (reconnectTimerRef.current) clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
      clearHeartbeat();
      wsRef.current?.close(1000);
    };
    window.addEventListener('webmux:auth-expired', closeExpiredConnection);
    return () => window.removeEventListener('webmux:auth-expired', closeExpiredConnection);
  }, [clearHeartbeat]);

  useEffect(() => {
    if (!enabled) return;
    closedRef.current = false;
    attemptRef.current = 0;
    connectedOnceRef.current = false;
    if (pendingRouteRef.current !== route) {
      unacceptedInputRef.current = [];
      unacceptedBytesRef.current = 0;
    }

    function connect() {
      if (closedRef.current) return;
      viewerAcceptedRef.current = false;

      const base = buildWsUrl(sessionId, presentationOperation);
      const query = new URLSearchParams();
      if (snapshotProfile) query.set('snapshot_profile', snapshotProfile);
      // Older presentation endpoints reject additional query keys.
      if (!presentationOperation) query.set('viewer_heartbeat', '1');
      const url = query.size ? `${base}${base.includes('?') ? '&' : '?'}${query}` : base;
      const ws = new WebSocket(url);
      wsRef.current = ws;
      inputTargetRef.current = undefined;

      ws.onopen = () => {
        if (closedRef.current || wsRef.current !== ws) return;
        connectedOnceRef.current = true;
        attemptRef.current = 0;
        const queued = pendingRouteRef.current === route ? pendingRef.current : [];
        pendingRef.current = [];
        pendingBytesRef.current = 0;
        pendingInputRef.current = false;
        for (const msg of queued) {
          ws.send(msg);
        }
        onOpenRef.current?.();
      };

      function disconnected({ code, reason }: Pick<CloseEvent, 'code' | 'reason'>) {
        if (closedRef.current || wsRef.current !== ws) return;
        clearHeartbeat();
        wsRef.current = null;
        const rendererHandoff =
          code === 1008 &&
          reason === 'Reload WebMux to restore this terminal; the existing job is still running' &&
          onRendererUnsupportedRef.current;
        // Only an explicit renderer refusal proves this socket did not accept the input.
        const carried = rendererHandoff ? unacceptedInputRef.current.join('') : '';
        unacceptedInputRef.current = [];
        unacceptedBytesRef.current = 0;
        if (pendingInputRef.current && !rendererHandoff) {
          onSendErrorRef.current?.('Connection closed before queued input was sent. Please retry.');
        }
        pendingInputRef.current = false;
        pendingRef.current = [];
        pendingBytesRef.current = 0;
        onCloseRef.current?.();
        if (code === 1008 && reason === 'Unauthorized') {
          closedRef.current = true;
          onUnauthorizedRef.current?.();
          signalAuthExpired();
          return;
        }
        if (code === 1008 && reason.startsWith('Reload WebMux to restore')) {
          closedRef.current = true;
          if (rendererHandoff) {
            rendererHandoff(carried);
          } else {
            onSendErrorRef.current?.(reason);
          }
          return;
        }
        if (code === 1008 && reason) {
          onSendErrorRef.current?.(`Terminal viewer rejected: ${reason}`);
        }
        // A relay can close a viewer normally while its terminal is still
        // running. Local closes are handled by closedRef and the socket guard.
        if (code === 1000 && reason === 'Session deleted') {
          closedRef.current = true;
          return;
        }
        const delay = Math.min(INITIAL_DELAY_MS * Math.pow(2, attemptRef.current), MAX_DELAY_MS);
        attemptRef.current++;
        reconnectTimerRef.current = setTimeout(connect, delay);
      }
      ws.onclose = disconnected;

      function renewHeartbeat() {
        clearHeartbeat();
        heartbeatTimerRef.current = setTimeout(() => {
          if (closedRef.current || wsRef.current !== ws) return;
          if (document.hidden) {
            renewHeartbeat();
            return;
          }
          // The old socket may never finish its close handshake.
          disconnected({ code: 1006, reason: '' });
          ws.close(4000, 'Viewer heartbeat timed out');
        }, VIEWER_TIMEOUT_MS);
      }

      ws.onerror = (e) => console.error('WebSocket error', e);

      ws.onmessage = (event: MessageEvent<string>) => {
        if (closedRef.current || wsRef.current !== ws) return;
        try {
          const msg = JSON.parse(event.data) as WebSocketMessage;
          if (msg.type === 'viewer_heartbeat') {
            renewHeartbeat();
            return;
          }
          if (msg.input_target !== undefined) inputTargetRef.current = msg.input_target || undefined;
          else if (msg.type === 'status' && (msg.state === 'disconnected' || msg.state === 'error')) inputTargetRef.current = undefined;
          if (msg.type !== 'error') {
            viewerAcceptedRef.current = true;
            unacceptedInputRef.current = [];
            unacceptedBytesRef.current = 0;
          }
          if (heartbeatTimerRef.current !== null && typeof msg.type === 'string') renewHeartbeat();
          onMessageRef.current(msg);
        } catch {
          // ignore malformed messages
        }
      };
    }

    connect();

    return () => {
      closedRef.current = true;
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
      clearHeartbeat();
      wsRef.current?.close(1000);
      wsRef.current = null;
      // Drop anything still queued so a torn-down component can't leak
      // sends into a future socket (new session, or a remount).
      pendingRef.current = [];
      pendingBytesRef.current = 0;
      pendingInputRef.current = false;
      unacceptedInputRef.current = [];
      unacceptedBytesRef.current = 0;
    };
  }, [sessionId, enabled, snapshotProfile, presentationOperation, clearHeartbeat, route]);

  const send = useCallback((msg: WebSocketMessage) => {
    const serialized = JSON.stringify(msg);
    const size = new TextEncoder().encode(serialized).length;
    const ws = wsRef.current;
    const initializing = queueInputWhileInitializing && msg.type === 'input' && !ws && !connectedOnceRef.current;
    // The browser can report CLOSING before delivering the explicit refusal.
    // Hold these bytes until its close reason establishes whether to hand them off.
    const awaitingRendererRefusal = msg.type === 'input' && ws && ws.readyState >= WebSocket.CLOSING &&
      !viewerAcceptedRef.current && onRendererUnsupportedRef.current;
    if (closedRef.current || (!initializing && !awaitingRendererRefusal && (!ws || (ws.readyState !== WebSocket.OPEN &&
        (ws.readyState !== WebSocket.CONNECTING || connectedOnceRef.current))))) {
      if (msg.type === 'input') onSendErrorRef.current?.('Input was not sent: terminal disconnected. Reconnect and retry.');
      return;
    }
    if (pendingRouteRef.current !== route) {
      pendingRouteRef.current = route;
      pendingRef.current = [];
      pendingBytesRef.current = 0;
      pendingInputRef.current = false;
      unacceptedInputRef.current = [];
      unacceptedBytesRef.current = 0;
    }
    if (size + pendingBytesRef.current + (ws?.bufferedAmount || 0) > MAX_PENDING_BYTES) {
      if (msg.type === 'input') onSendErrorRef.current?.('Input was not sent: terminal is busy or paste is too large. Wait and send smaller chunks.');
      return;
    }
    if (msg.type === 'input' && typeof msg.data === 'string' && !viewerAcceptedRef.current && onRendererUnsupportedRef.current) {
      if (unacceptedBytesRef.current + size <= MAX_PENDING_BYTES) {
        unacceptedInputRef.current.push(msg.data);
        unacceptedBytesRef.current += size;
        if (awaitingRendererRefusal) pendingInputRef.current = true;
      } else if (awaitingRendererRefusal) {
        onSendErrorRef.current?.('Input was not sent: terminal is busy or paste is too large. Wait and send smaller chunks.');
      }
    }
    if (awaitingRendererRefusal) return;
    if (ws?.readyState === WebSocket.OPEN) {
      try { ws.send(serialized); }
      catch { if (msg.type === 'input') onSendErrorRef.current?.('Input was not sent. Reconnect and retry.'); }
    } else {
      pendingRef.current.push(serialized);
      pendingInputRef.current ||= msg.type === 'input';
      pendingBytesRef.current += size;
    }
  }, [queueInputWhileInitializing, route]);

  const close = useCallback(() => {
    closedRef.current = true;
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    clearHeartbeat();
    wsRef.current?.close(1000);
  }, [clearHeartbeat]);

  return { send, close, getInputTarget };
}
