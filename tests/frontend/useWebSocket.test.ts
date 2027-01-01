import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act } from '@testing-library/react';

// Mock buildWsUrl
vi.mock('@frontend/utils/api', () => ({
  buildWsUrl: (sessionId: string) => `ws://localhost/api/term/${sessionId}`,
}));

// Minimal WebSocket mock
class MockWebSocket {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static instances: MockWebSocket[] = [];

  url: string;
  // Real WebSockets start CONNECTING and only reach OPEN once the handshake
  // completes — matches that here so tests can exercise the pre-open window.
  readyState = MockWebSocket.CONNECTING;
  onopen: (() => void) | null = null;
  onclose: ((event: { code: number; reason: string }) => void) | null = null;
  onerror: ((e: unknown) => void) | null = null;
  onmessage: ((event: { data: string }) => void) | null = null;
  closeCalled = false;
  closeCode?: number;
  sentMessages: string[] = [];

  constructor(url: string) {
    this.url = url;
    MockWebSocket.instances.push(this);
  }

  send(data: string) {
    this.sentMessages.push(data);
  }

  close(code?: number) {
    this.closeCalled = true;
    this.closeCode = code;
    this.readyState = 3; // CLOSED
  }

  // Helpers for tests
  simulateOpen() {
    this.readyState = MockWebSocket.OPEN;
    this.onopen?.();
  }
  simulateClose(code = 1006, reason = '') { this.onclose?.({ code, reason }); }
  simulateMessage(data: object) { this.onmessage?.({ data: JSON.stringify(data) }); }
}

describe('useWebSocket', () => {
  let originalWebSocket: typeof globalThis.WebSocket;

  beforeEach(() => {
    vi.useFakeTimers();
    MockWebSocket.instances = [];
    originalWebSocket = globalThis.WebSocket;
    (globalThis as any).WebSocket = MockWebSocket;
  });

  afterEach(() => {
    vi.useRealTimers();
    globalThis.WebSocket = originalWebSocket;
    vi.restoreAllMocks();
  });

  async function importHook() {
    const mod = await import('@frontend/hooks/useWebSocket');
    return mod.useWebSocket;
  }

  it('connects to the correct URL on mount', async () => {
    const useWebSocket = await importHook();
    renderHook(() =>
      useWebSocket({ sessionId: 'abc', onMessage: vi.fn() })
    );
    expect(MockWebSocket.instances.length).toBe(1);
    expect(MockWebSocket.instances[0].url).toBe('ws://localhost/api/term/abc?viewer_heartbeat=1');
  });

  it('tracks broker input targets across replacement and reconnect without changing legacy input messages', async () => {
    const useWebSocket = await importHook();
    const { result } = renderHook(() => useWebSocket({ sessionId: 's1', onMessage: vi.fn() }));
    const first = MockWebSocket.instances[0];
    expect(result.current.getInputTarget()).toBeUndefined();
    act(() => first.simulateOpen());
    expect(result.current.getInputTarget()).toBeUndefined();
    act(() => first.simulateMessage({ type: 'status', state: 'connected', input_target: '1:0' }));
    expect(result.current.getInputTarget()).toBe('1:0');
    act(() => {
      result.current.send({ type: 'input', data: 'legacy' });
      result.current.send({ type: 'input', data: 'path', input_target: '1:0' });
    });
    expect(first.sentMessages.map(message => JSON.parse(message))).toEqual([
      { type: 'input', data: 'legacy' },
      { type: 'input', data: 'path', input_target: '1:0' },
    ]);
    act(() => first.simulateMessage({ type: 'input_target', input_target: '' }));
    expect(result.current.getInputTarget()).toBeUndefined();
    act(() => first.simulateMessage({ type: 'input_target', input_target: '1:1' }));
    expect(result.current.getInputTarget()).toBe('1:1');
    act(() => first.simulateMessage({ type: 'status', state: 'disconnected' }));
    expect(result.current.getInputTarget()).toBeUndefined();
    act(() => first.simulateMessage({ type: 'status', state: 'connected', input_target: '2:0' }));
    act(() => first.simulateClose());
    expect(result.current.getInputTarget()).toBeUndefined();
    act(() => vi.advanceTimersByTime(1_000));
    const second = MockWebSocket.instances[1];
    act(() => second.simulateOpen());
    expect(result.current.getInputTarget()).toBeUndefined();
    act(() => first.simulateMessage({ type: 'input_target', input_target: 'stale-socket' }));
    expect(result.current.getInputTarget()).toBeUndefined();
    act(() => second.simulateMessage({ type: 'status', state: 'connected', input_target: '3:0' }));
    expect(result.current.getInputTarget()).toBe('3:0');
  });

  it('calls onOpen when connection opens', async () => {
    const useWebSocket = await importHook();
    const onOpen = vi.fn();
    renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn(), onOpen })
    );
    act(() => MockWebSocket.instances[0].simulateOpen());
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it('reports a rejected viewer without expiring the login for other sessions', async () => {
    const useWebSocket = await importHook();
    const onSendError = vi.fn();
    const onUnauthorized = vi.fn();
    renderHook(() => useWebSocket({ sessionId: 's1', onMessage: vi.fn(), onSendError, onUnauthorized }));
    act(() => MockWebSocket.instances[0].simulateClose(1008, 'Session unavailable'));
    expect(onSendError).toHaveBeenCalledWith('Terminal viewer rejected: Session unavailable');
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it('calls onMessage with parsed JSON', async () => {
    const useWebSocket = await importHook();
    const onMessage = vi.fn();
    renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage })
    );
    act(() => {
      MockWebSocket.instances[0].simulateOpen();
      MockWebSocket.instances[0].simulateMessage({ type: 'output', data: 'hello' });
    });
    expect(onMessage).toHaveBeenCalledWith({ type: 'output', data: 'hello' });
  });

  it('only times out sockets that have advertised a heartbeat', async () => {
    const useWebSocket = await importHook();
    const onMessage = vi.fn();
    const onClose = vi.fn();
    renderHook(() => useWebSocket({ sessionId: 's1', onMessage, onClose }));
    const first = MockWebSocket.instances[0];
    act(() => first.simulateOpen());
    act(() => vi.advanceTimersByTime(30_000));
    expect(first.closeCalled).toBe(false);

    act(() => first.simulateMessage({ type: 'viewer_heartbeat' }));
    expect(onMessage).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(19_999));
    act(() => first.simulateMessage({ type: 'output', data: 'hello' }));
    act(() => vi.advanceTimersByTime(19_999));
    expect(first.closeCalled).toBe(false);
    act(() => vi.advanceTimersByTime(1));
    expect(first.closeCode).toBe(4000);
    expect(onClose).toHaveBeenCalledTimes(1);
    act(() => vi.advanceTimersByTime(1_000));
    expect(MockWebSocket.instances).toHaveLength(2);
    act(() => first.simulateClose());
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('ignores malformed messages', async () => {
    const useWebSocket = await importHook();
    const onMessage = vi.fn();
    renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage })
    );
    act(() => {
      MockWebSocket.instances[0].simulateOpen();
      MockWebSocket.instances[0].onmessage?.({ data: 'not-json{{{' });
    });
    expect(onMessage).not.toHaveBeenCalled();
  });

  it('ignores messages from a previous session after its replacement opens', async () => {
    const useWebSocket = await importHook();
    const previousMessage = vi.fn();
    const currentMessage = vi.fn();
    const { rerender } = renderHook(
      ({ sessionId, onMessage }) => useWebSocket({ sessionId, onMessage }),
      { initialProps: { sessionId: 'previous', onMessage: previousMessage } },
    );
    const previous = MockWebSocket.instances[0];
    act(() => previous.simulateOpen());
    rerender({ sessionId: 'current', onMessage: currentMessage });
    const current = MockWebSocket.instances[1];
    act(() => {
      current.simulateOpen();
      previous.simulateMessage({ type: 'status', status: 'connected' });
      previous.simulateMessage({ type: 'output', data: 'obsolete output' });
      current.simulateMessage({ type: 'output', data: 'current output' });
    });
    expect(previousMessage).not.toHaveBeenCalled();
    expect(currentMessage.mock.calls).toEqual([[{ type: 'output', data: 'current output' }]]);
  });

  it('ignores messages from a disconnected socket during and after reconnect', async () => {
    const useWebSocket = await importHook();
    const onMessage = vi.fn();
    renderHook(() => useWebSocket({ sessionId: 's1', onMessage }));
    const previous = MockWebSocket.instances[0];
    act(() => {
      previous.simulateOpen();
      previous.simulateClose();
      previous.simulateMessage({ type: 'output', data: 'during reconnect' });
      vi.advanceTimersByTime(1000);
    });
    act(() => {
      MockWebSocket.instances[1].simulateOpen();
      previous.simulateMessage({ type: 'output', data: 'after reconnect' });
      MockWebSocket.instances[1].simulateMessage({ type: 'output', data: 'current' });
    });
    expect(onMessage.mock.calls).toEqual([[{ type: 'output', data: 'current' }]]);
  });

  it.each(['unmount', 'close', 'auth-expired'] as const)(
    'ignores messages after %s', async (reason) => {
      const useWebSocket = await importHook();
      const onMessage = vi.fn();
      const { result, unmount } = renderHook(() => useWebSocket({ sessionId: 's1', onMessage }));
      const ws = MockWebSocket.instances[0];
      act(() => ws.simulateOpen());
      act(() => {
        if (reason === 'unmount') unmount();
        else if (reason === 'close') result.current.close();
        else window.dispatchEvent(new Event('webmux:auth-expired'));
      });
      act(() => ws.simulateMessage({ type: 'output', data: 'late' }));
      expect(onMessage).not.toHaveBeenCalled();
    },
  );

  it('sends messages when connected', async () => {
    const useWebSocket = await importHook();
    const { result } = renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn() })
    );
    act(() => MockWebSocket.instances[0].simulateOpen());
    act(() => result.current.send({ type: 'input', data: 'test' }));
    expect(MockWebSocket.instances[0].sentMessages).toEqual([
      JSON.stringify({ type: 'input', data: 'test' }),
    ]);
  });

  it('does not forward input queued during initialization to another terminal', async () => {
    const useWebSocket = await importHook();
    const { result, rerender } = renderHook(
      ({ sessionId, enabled }) => useWebSocket({
        sessionId, enabled, queueInputWhileInitializing: true, onMessage: vi.fn(),
      }),
      { initialProps: { sessionId: 'original', enabled: false } },
    );
    act(() => result.current.send({ type: 'input', data: 'original input' }));
    rerender({ sessionId: 'replacement', enabled: true });
    act(() => {
      result.current.send({ type: 'input', data: 'replacement input' });
      MockWebSocket.instances[0].simulateOpen();
    });
    expect(MockWebSocket.instances[0].sentMessages.map(message => JSON.parse(message).data)).toEqual(['replacement input']);
  });

  it('keeps input for the same terminal when its initial snapshot profile becomes available', async () => {
    const useWebSocket = await importHook();
    const { result, rerender } = renderHook(
      ({ profile }: { profile?: string }) => useWebSocket({
        sessionId: 'windows', enabled: Boolean(profile), snapshotProfile: profile,
        queueInputWhileInitializing: true, onMessage: vi.fn(),
      }),
      { initialProps: { profile: undefined } as { profile?: string } },
    );
    act(() => result.current.send({ type: 'input', data: 'echo ' }));
    rerender({ profile: 'webmux-xterm-state-v2' });
    const ws = MockWebSocket.instances[0];
    act(() => {
      result.current.send({ type: 'input', data: 'winner\r' });
      ws.simulateOpen();
    });
    expect(ws.sentMessages.map(message => JSON.parse(message).data)).toEqual(['echo ', 'winner\r']);
  });

  it('carries input typed while the unaccepted viewer closes for renderer negotiation', async () => {
    const useWebSocket = await importHook();
    const onRendererUnsupported = vi.fn();
    const { result } = renderHook(() =>
      useWebSocket({ sessionId: 'windows', onMessage: vi.fn(), onRendererUnsupported }),
    );
    const ws = MockWebSocket.instances[0];
    act(() => {
      ws.simulateOpen();
      result.current.send({ type: 'input', data: 'echo ' });
      ws.readyState = MockWebSocket.CLOSING;
      result.current.send({ type: 'input', data: 'middle' });
      ws.simulateClose(1008, 'Reload WebMux to restore this terminal; the existing job is still running');
    });
    expect(ws.sentMessages.map(message => JSON.parse(message).data)).toEqual(['echo ']);
    expect(onRendererUnsupported).toHaveBeenCalledExactlyOnceWith('echo middle');
  });

  it('carries pre-acceptance input to onRendererUnsupported when the server requires the snapshot renderer', async () => {
    const useWebSocket = await importHook();
    const onRendererUnsupported = vi.fn();
    const onSendError = vi.fn();
    const { result } = renderHook(() =>
      useWebSocket({
        sessionId: 'win-conpty',
        queueInputWhileInitializing: true,
        onMessage: vi.fn(),
        onSendError,
        onRendererUnsupported,
      }),
    );
    const ws = MockWebSocket.instances[0];
    act(() => {
      result.current.send({ type: 'input', data: 'echo ' });
      ws.simulateOpen();
      result.current.send({ type: 'input', data: 'ok\r' });
      ws.simulateClose(1008, 'Reload WebMux to restore this terminal; the existing job is still running');
    });
    expect(onRendererUnsupported).toHaveBeenCalledWith('echo ok\r');
    expect(onSendError).not.toHaveBeenCalled();
  });

  it.each(['accepted', 'unconfirmed'])('carries only input from the rejected socket after an %s connection drops', async previousState => {
    const useWebSocket = await importHook();
    const onRendererUnsupported = vi.fn();
    const { result } = renderHook(() =>
      useWebSocket({ sessionId: 'win-conpty', onMessage: vi.fn(), onRendererUnsupported }),
    );
    const previous = MockWebSocket.instances[0];
    act(() => {
      previous.simulateOpen();
      if (previousState === 'accepted') previous.simulateMessage({ type: 'status', state: 'connected' });
      result.current.send({ type: 'input', data: 'old command\r' });
      previous.simulateClose();
      vi.advanceTimersByTime(1000);
    });

    const next = MockWebSocket.instances[1];
    act(() => {
      next.simulateOpen();
      result.current.send({ type: 'input', data: 'current command\r' });
      next.simulateClose(1008, 'Reload WebMux to restore this terminal; the existing job is still running');
    });

    expect(onRendererUnsupported).toHaveBeenCalledExactlyOnceWith('current command\r');
  });

  it('queues a message sent before OPEN and flushes it once the connection opens', async () => {
    const useWebSocket = await importHook();
    const { result } = renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn() })
    );
    const ws = MockWebSocket.instances[0];
    expect(ws.readyState).toBe(MockWebSocket.CONNECTING);

    // e.g. the terminal's initial fitAddon.fit() firing a resize before the
    // WebSocket handshake has completed — must not be silently dropped.
    act(() => result.current.send({ type: 'resize', cols: 100, rows: 44 }));
    expect(ws.sentMessages).toEqual([]);

    act(() => ws.simulateOpen());
    expect(ws.sentMessages).toEqual([
      JSON.stringify({ type: 'resize', cols: 100, rows: 44 }),
    ]);
  });

  it('preserves order when multiple messages are queued before OPEN', async () => {
    const useWebSocket = await importHook();
    const { result } = renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn() })
    );
    const ws = MockWebSocket.instances[0];

    act(() => {
      result.current.send({ type: 'resize', cols: 80, rows: 24 });
      result.current.send({ type: 'resize', cols: 100, rows: 44 });
      result.current.send({ type: 'input', data: 'ls\n' });
    });
    expect(ws.sentMessages).toEqual([]);

    act(() => ws.simulateOpen());
    expect(ws.sentMessages).toEqual([
      JSON.stringify({ type: 'resize', cols: 80, rows: 24 }),
      JSON.stringify({ type: 'resize', cols: 100, rows: 44 }),
      JSON.stringify({ type: 'input', data: 'ls\n' }),
    ]);
  });

  it('does not replay queued messages into a later connection after unmount', async () => {
    const useWebSocket = await importHook();
    const { result, unmount } = renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn() })
    );
    const ws = MockWebSocket.instances[0];

    act(() => result.current.send({ type: 'resize', cols: 100, rows: 44 }));
    expect(ws.sentMessages).toEqual([]);

    unmount();

    // A torn-down component's pending queue must not leak into whatever
    // socket a future mount for this session opens next.
    const ws2 = new MockWebSocket('ws://localhost/api/term/s1');
    act(() => ws2.simulateOpen());
    expect(ws2.sentMessages).toEqual([]);
  });

  it.each([1000, 1006])('calls onClose and reconnects with backoff after a viewer close with code %i', async code => {
    const useWebSocket = await importHook();
    const onClose = vi.fn();
    renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn(), onClose })
    );
    const ws1 = MockWebSocket.instances[0];
    act(() => {
      ws1.simulateOpen();
      ws1.simulateClose(code);
    });
    expect(onClose).toHaveBeenCalledTimes(1);

    // Advance past the first reconnect delay (1000ms)
    act(() => { vi.advanceTimersByTime(1000); });
    expect(MockWebSocket.instances.length).toBe(2);
  });

  it('does not reconnect when the server reports that the session was deleted', async () => {
    const useWebSocket = await importHook();
    renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn() })
    );
    act(() => {
      MockWebSocket.instances[0].simulateOpen();
      MockWebSocket.instances[0].simulateClose(1000, 'Session deleted');
    });
    act(() => { vi.advanceTimersByTime(5000); });
    expect(MockWebSocket.instances.length).toBe(1);
  });

  it('reports an authentication rejection and does not reconnect', async () => {
    const useWebSocket = await importHook();
    const onUnauthorized = vi.fn();
    renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn(), onUnauthorized })
    );

    act(() => MockWebSocket.instances[0].simulateClose(1008, 'Unauthorized'));
    act(() => { vi.advanceTimersByTime(5000); });

    expect(onUnauthorized).toHaveBeenCalledTimes(1);
    expect(MockWebSocket.instances.length).toBe(1);
  });

  it('closes the active connection when the login session expires', async () => {
    const useWebSocket = await importHook();
    renderHook(() => useWebSocket({ sessionId: 's1', onMessage: vi.fn() }));
    const ws = MockWebSocket.instances[0];

    act(() => window.dispatchEvent(new Event('webmux:auth-expired')));

    expect(ws.closeCalled).toBe(true);
    expect(ws.closeCode).toBe(1000);
  });

  it('closes with code 1000 on unmount', async () => {
    const useWebSocket = await importHook();
    const { unmount } = renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn() })
    );
    const ws = MockWebSocket.instances[0];
    unmount();
    expect(ws.closeCalled).toBe(true);
    expect(ws.closeCode).toBe(1000);
  });

  it('close() stops reconnection', async () => {
    const useWebSocket = await importHook();
    const { result } = renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn() })
    );
    const ws = MockWebSocket.instances[0];
    act(() => ws.simulateOpen());
    act(() => result.current.close());
    expect(ws.closeCalled).toBe(true);

    act(() => {
      ws.simulateClose(1000);
      vi.advanceTimersByTime(5000);
    });
    expect(MockWebSocket.instances.length).toBe(1);
  });

  it('uses exponential backoff for reconnects', async () => {
    const useWebSocket = await importHook();
    renderHook(() =>
      useWebSocket({ sessionId: 's1', onMessage: vi.fn() })
    );

    // First disconnect → 1s delay
    act(() => {
      MockWebSocket.instances[0].simulateOpen();
      MockWebSocket.instances[0].simulateClose(1006);
    });
    act(() => { vi.advanceTimersByTime(999); });
    expect(MockWebSocket.instances.length).toBe(1);
    act(() => { vi.advanceTimersByTime(1); });
    expect(MockWebSocket.instances.length).toBe(2);

    // Second disconnect → 2s delay
    act(() => { MockWebSocket.instances[1].simulateClose(1006); });
    act(() => { vi.advanceTimersByTime(1999); });
    expect(MockWebSocket.instances.length).toBe(2);
    act(() => { vi.advanceTimersByTime(1); });
    expect(MockWebSocket.instances.length).toBe(3);
  });
  it('bounds queued UTF-8 input and reports backpressure', async () => {
    const useWebSocket = await importHook();
    const onSendError = vi.fn();
    const { result } = renderHook(() => useWebSocket({ sessionId: 's1', onMessage: vi.fn(), onSendError }));
    act(() => result.current.send({ type: 'input', data: '🔐'.repeat(140000) }));
    expect(onSendError).toHaveBeenCalledWith(expect.stringContaining('too large'));
    act(() => MockWebSocket.instances[0].simulateOpen());
    expect(MockWebSocket.instances[0].sentMessages).toEqual([]);
  });
  it('reports input in reconnect gaps instead of replaying it later', async () => {
    const useWebSocket = await importHook();
    const onSendError = vi.fn();
    const { result } = renderHook(() => useWebSocket({ sessionId: 's1', onMessage: vi.fn(), onSendError }));
    act(() => { MockWebSocket.instances[0].simulateOpen(); MockWebSocket.instances[0].simulateClose(); });
    act(() => result.current.send({ type: 'resize', cols: 100, rows: 40 }));
    expect(onSendError).not.toHaveBeenCalled();
    act(() => result.current.send({ type: 'input', data: 'dangerous stale command' }));
    expect(onSendError).toHaveBeenCalledWith(expect.stringContaining('disconnected'));
    act(() => vi.advanceTimersByTime(1000));
    act(() => MockWebSocket.instances[1].simulateOpen());
    expect(MockWebSocket.instances[1].sentMessages).toEqual([]);
  });

});
