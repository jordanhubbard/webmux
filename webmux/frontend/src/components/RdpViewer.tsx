import { useEffect, useRef } from 'react';
import Guacamole from 'guacamole-common-js';
import { buildRdpWsUrl } from '../utils/api';

interface RdpViewerProps {
  sessionId: string;
  mode: 'thumbnail' | 'fullscreen';
  onStateChange?: (state: 'connecting' | 'connected' | 'disconnected' | 'error') => void;
  onClipboard?: (text: string) => void;
  clientRef?: React.MutableRefObject<RdpClientControl | null>;
}

export type RdpClientControl = Pick<Guacamole.Client, 'createClipboardStream' | 'sendKeyEvent'>;

export function RdpViewer({ sessionId, mode, onStateChange, clientRef, onClipboard }: RdpViewerProps) {
  const clipboardRef = useRef(onClipboard);
  clipboardRef.current = onClipboard;
  const containerRef = useRef<HTMLDivElement>(null);
  const onStateChangeRef = useRef(onStateChange);
  useEffect(() => { onStateChangeRef.current = onStateChange; }, [onStateChange]);

  useEffect(() => {
    if (!containerRef.current) return;

    onStateChangeRef.current?.('connecting');

    const url = new URL(buildRdpWsUrl(sessionId));
    const connectionData = url.searchParams.toString();
    // Guacamole appends the connection data as the tunnel's query.
    url.search = '';
    const tunnel = new Guacamole.WebSocketTunnel(url.toString());
    const client = new Guacamole.Client(tunnel);

    const displayElem = client.getDisplay().getElement();
    containerRef.current.appendChild(displayElem);

    // Guacamole.Client.State: IDLE=0, CONNECTING=1, WAITING=2, CONNECTED=3, DISCONNECTING=4, DISCONNECTED=5
    client.onstatechange = (state: number) => {
      if (state === 3) onStateChangeRef.current?.('connected');
      else if (state === 5) onStateChangeRef.current?.('disconnected');
    };

    client.onerror = () => {
      onStateChangeRef.current?.('error');
    };

    client.onclipboard = (stream, mime) => {
      if (mime !== 'text/plain') { stream.sendAck('Text only', 0x030f); return; }
      const reader = new Guacamole.StringReader(stream);
      let text = '';
      reader.ontext = part => { text = (text + part).slice(0, 128 * 1024); };
      reader.onend = () => clipboardRef.current?.(text);
    };
    let active = true;
    let keyboard: Guacamole.Keyboard | undefined;
    const container = containerRef.current;
    const focus = () => container.focus();
    const release = () => keyboard?.reset();

    const mouse = new Guacamole.Mouse(container);
    // CSS-scaled thumbnails receive routed wheel events only. Set their remote
    // position explicitly because they receive no native pointer movement.
    const wheelPosition = (event: WheelEvent) => {
      if (mode !== 'thumbnail') return;
      const rect = container.getBoundingClientRect();
      const display = client.getDisplay();
      mouse.currentState.x = Math.max(0, Math.min(display.getWidth() - 1, (event.clientX - rect.left) * display.getWidth() / (rect.width || 1)));
      mouse.currentState.y = Math.max(0, Math.min(display.getHeight() - 1, (event.clientY - rect.top) * display.getHeight() / (rect.height || 1)));
    };
    container.addEventListener('wheel', wheelPosition, true);
    mouse.onmousedown = state => { if (active) client.sendMouseState(state); };
    mouse.onmouseup = state => { if (active) client.sendMouseState(state); };
    if (mode === 'fullscreen') {
      mouse.onmousemove = state => { if (active) client.sendMouseState(state); };

      keyboard = new Guacamole.Keyboard(container);
      container.addEventListener('mousedown', focus);
      container.addEventListener('blur', release);
      keyboard.onkeydown = (keysym: number) => { if (active) client.sendKeyEvent(1, keysym); };
      keyboard.onkeyup = (keysym: number) => { if (active) client.sendKeyEvent(0, keysym); };
    }

    if (clientRef) clientRef.current = client;

    client.connect(connectionData);

    return () => {
      container.removeEventListener('wheel', wheelPosition, true);
      keyboard?.reset();
      if (keyboard) { keyboard.onkeydown = null; keyboard.onkeyup = null; }
      container.removeEventListener('mousedown', focus);
      container.removeEventListener('blur', release);
      active = false;
      client.disconnect();
      if (containerRef.current && displayElem.parentNode === containerRef.current) {
        containerRef.current.removeChild(displayElem);
      }
      if (clientRef) clientRef.current = null;
    };
  }, [sessionId, mode]);

  if (mode === 'thumbnail') {
    return (
      <div style={{ width: '100%', height: '100%', overflow: 'hidden', position: 'relative' }}>
        <div
          ref={containerRef}
          data-wheel-surface
          data-1p-ignore
          style={{
            position: 'absolute',
            top: 0,
            left: 0,
            transform: 'scale(0.3)',
            transformOrigin: '0 0',
            pointerEvents: 'none',
          }}
        />
      </div>
    );
  }

  return (
    <div
      ref={containerRef}
      data-wheel-surface
      data-1p-ignore
      // Guacamole places canvas layers at z-index -1. Keep them above this
      // viewer's background while preserving their ordering below child layers.
      style={{ width: '100%', height: '100%', overflow: 'auto', background: '#000', isolation: 'isolate' }}
      tabIndex={0}
    />
  );
}
