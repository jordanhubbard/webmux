import { AlternateScreenHistory } from './alternateScreenHistory';
// Native-behaving web terminal powered by libghostty-vt 1.0 WASM.
// Replaces @xterm/xterm and its private-API adapters with Ghostty's VT parser,
// render state, key/mouse/paste encoders, native selection gestures, and search.

import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useCallback,
  useImperativeHandle,
  forwardRef,
  type MouseEvent as ReactMouseEvent,
} from 'react';
import type { WebSocketMessage, ConnectionState, TerminalTheme } from '../types';
import { useWebSocket } from '../hooks/useWebSocket';
import { useInputBroadcast } from '../contexts/InputBroadcastContext';
import { api } from '../utils/api';
import {
  copyDesktopText,
  clipboardFiles,
  MAX_TERMINAL_FILE_BYTES,
  MAX_TERMINAL_PASTE_BYTES,
  quoteTerminalPath,
} from '../utils/terminalClipboard';
import {
  TERMINAL_FONTS_LOADED_EVENT,
  loadTerminalFontFamily,
  normalizeTerminalFontFamily,
} from '../utils/terminalFont';
import {
  AUTOSCROLL_NONE,
  DEC_MODE_MOUSE_ANY,
  GhosttyTerminalEngine,
  loadGhosttyWasm,
  type ScrollbarState,
} from './ghosttyWasm';
import {
  domButtonToGhosttyButton,
  MOUSE_SHAPE_TO_CSS,
  mouseEventToGhosttyMods,
} from './keyMapping';
import {
  measureCellMetrics,
  TerminalCanvasRenderer,
  type CellMetrics,
} from './canvasRenderer';

export const DEFAULT_TERMINAL_THEME: TerminalTheme = {
  background: '#0d0d1a',
  foreground: '#e0e0e0',
  cursor: '#7c6af7',
  selectionBackground: 'rgba(124, 106, 247, 0.35)',
  black: '#1a1a2e',
  brightBlack: '#333333',
  red: '#ff5555',
  brightRed: '#ff8080',
  green: '#50fa7b',
  brightGreen: '#80ffaa',
  yellow: '#f1fa8c',
  brightYellow: '#ffff80',
  blue: '#6272a4',
  brightBlue: '#8080ff',
  magenta: '#ff79c6',
  brightMagenta: '#ffaadd',
  cyan: '#8be9fd',
  brightCyan: '#aaeeff',
  white: '#f8f8f2',
  brightWhite: '#ffffff',
};

export interface TerminalHandle {
  acknowledgeBrowser: (id: string) => void;
  scrollToBottom: () => void;
  scrollPages: (delta: number) => void;
  isAtBottom: () => boolean;
  sendInput: (data: string) => void;
  pasteInput: (data: string) => void;
  uploadFiles: (files: File[]) => void;
  focus: () => void;
  openSearch: () => void;
  copySelection: () => void;
  pasteFromDesktop: () => void;
  toggleTranscript: () => void;
}

export interface TerminalProps {
  presentationOperation?: string;
  onInitialView?: () => void;
  sessionId: string;
  fontSize: number;
  fontFamily?: string;
  state: ConnectionState;
  autoScroll: boolean;
  onStateChange: (state: ConnectionState) => void;
  onTransportChange?: (connected: boolean) => void;
  onViewerUpdate: (count: number, focusOwner?: string) => void;
  onFocusGained: () => void;
  theme?: TerminalTheme | null;
  onBell?: () => void;
  onTranscriptChange?: (enabled: boolean) => void;
  onOpenLink?: (url: string, requestId?: string) => void;
  onProgramStatus?: (msg: WebSocketMessage) => void;
  onRecoveryStatus?: (recovery: NonNullable<WebSocketMessage['recovery']>) => void;
}

const IS_MAC = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);
const PADDING_X = 6;
const PADDING_Y = 4;
const SCROLLBAR_WIDTH = 8;
const PLAIN_URL_RE = /https?:\/\/[^\s"'<>`()[\]{}]+/g;

function trimUrlTrailingPunctuation(url: string): string {
  return url.replace(/[.,;:!?]+$/, '');
}

function findPlainUrlAt(line: string, col: number): string | null {
  if (!line || !line.includes('http')) return null;
  PLAIN_URL_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = PLAIN_URL_RE.exec(line)) !== null) {
    const url = trimUrlTrailingPunctuation(match[0]);
    if (col >= match.index && col < match.index + url.length) return url;
  }
  return null;
}

function appendPlainTextWithUrls(container: HTMLElement, text: string): void {
  if (!text) return;
  if (!text.includes('http')) {
    container.appendChild(document.createTextNode(text));
    return;
  }
  PLAIN_URL_RE.lastIndex = 0;
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = PLAIN_URL_RE.exec(text)) !== null) {
    const url = trimUrlTrailingPunctuation(match[0]);
    if (match.index > lastIndex) {
      container.appendChild(document.createTextNode(text.slice(lastIndex, match.index)));
    }
    const span = document.createElement('span');
    span.textContent = url;
    container.appendChild(span);
    lastIndex = match.index + url.length;
  }
  if (lastIndex < text.length) {
    container.appendChild(document.createTextNode(text.slice(lastIndex)));
  }
}

function populateA11yRow(rowEl: HTMLDivElement, cells: ReadonlyArray<{ text: string; hyperlink: boolean }>): string {
  const fullText = cells.map(c => c.text || ' ').join('').trimEnd();
  rowEl.textContent = '';
  if (!fullText) return '';

  // Group contiguous OSC 8 hyperlink cells into dedicated spans so screen
  // readers and link locators can address each link's exact text & geometry.
  let i = 0;
  const limit = Math.min(cells.length, fullText.length);
  while (i < limit) {
    if (cells[i].hyperlink) {
      let chunk = '';
      while (i < limit && cells[i].hyperlink) {
        chunk += cells[i].text || ' ';
        i++;
      }
      const trimmed = chunk.trimEnd();
      if (trimmed) {
        const span = document.createElement('span');
        span.textContent = trimmed;
        rowEl.appendChild(span);
      }
      if (trimmed.length < chunk.length) {
        rowEl.appendChild(document.createTextNode(chunk.slice(trimmed.length)));
      }
    } else {
      let chunk = '';
      while (i < limit && !cells[i].hyperlink) {
        chunk += cells[i].text || ' ';
        i++;
      }
      appendPlainTextWithUrls(rowEl, chunk);
    }
  }
  if (limit < fullText.length) {
    appendPlainTextWithUrls(rowEl, fullText.slice(limit));
  }
  return fullText;
}

export interface RendererHandoff {
  pendingInput: string;
  restoreFocus: boolean;
}

export const GhosttyTerminal = forwardRef<TerminalHandle, TerminalProps & { onRendererUnsupported?: (handoff: RendererHandoff) => void }>(function GhosttyTerminal(
  {
    presentationOperation,
    onInitialView,
    sessionId,
    fontSize,
    fontFamily,
    state,
    autoScroll,
    onStateChange,
    onTransportChange,
    onViewerUpdate,
    onFocusGained,
    theme,
    onBell,
    onTranscriptChange,
    onOpenLink,
    onProgramStatus,
    onRecoveryStatus,
    onRendererUnsupported,
  },
  ref,
) {
  const rootRef = useRef<HTMLDivElement>(null);
  const surfaceRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const a11yRowsRef = useRef<HTMLDivElement>(null);
  const viewportLinesRef = useRef<string[]>([]);
  const searchInputRef = useRef<HTMLInputElement>(null);

  const engineRef = useRef<GhosttyTerminalEngine | null>(null);
  const historyRef = useRef<AlternateScreenHistory | null>(null);
  const renderEngine = useCallback(() => {
    const history = historyRef.current?.engine;
    return history && !history.getScrollbar().atBottom ? history : engineRef.current;
  }, []);
  const scrollEngine = useCallback(() => historyRef.current?.engine ?? engineRef.current, []);

  const rendererRef = useRef<TerminalCanvasRenderer | null>(null);
  const metricsRef = useRef<CellMetrics>(measureCellMetrics(normalizeTerminalFontFamily(fontFamily), fontSize));
  const wsHandleRef = useRef<ReturnType<typeof useWebSocket> | null>(null);

  const [engineReady, setEngineReady] = useState(false);
  const [engineError, setEngineError] = useState('');
  const [focused, setFocused] = useState(false);
  const focusedRef = useRef(false);
  const cursorBlinkRef = useRef(true);
  const userScrolledRef = useRef(false);
  const autoScrollRef = useRef(autoScroll);
  const stateRef = useRef(state);
  stateRef.current = state;

  const [scrollbar, setScrollbar] = useState<ScrollbarState>({ total: 0, offset: 0, len: 0, atBottom: true });
  const [cursorStyleCss, setCursorStyleCss] = useState<string>('text');
  const [inputError, setInputError] = useState('');
  const [uploadNotice, setUploadNotice] = useState('');
  const [uploadedPaths, setUploadedPaths] = useState<string[]>([]);
  const [showSearch, setShowSearch] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [searchIndex, setSearchIndex] = useState(-1);
  const [searchCount, setSearchCount] = useState(0);
  const [transcriptEnabled, setTranscriptEnabled] = useState(false);
  const [contextMenu, setContextMenu] = useState<{ x: number; y: number } | null>(null);

  // Refs for latest callbacks (avoid tearing down WASM / WS)
  const onInitialViewRef = useRef(onInitialView); onInitialViewRef.current = onInitialView;
  const onStateChangeRef = useRef(onStateChange); onStateChangeRef.current = onStateChange;
  const onTransportChangeRef = useRef(onTransportChange); onTransportChangeRef.current = onTransportChange;
  const onViewerUpdateRef = useRef(onViewerUpdate); onViewerUpdateRef.current = onViewerUpdate;
  const onFocusGainedRef = useRef(onFocusGained); onFocusGainedRef.current = onFocusGained;
  const onBellRef = useRef(onBell); onBellRef.current = onBell;
  const onOpenLinkRef = useRef(onOpenLink); onOpenLinkRef.current = onOpenLink;
  const onProgramStatusRef = useRef(onProgramStatus); onProgramStatusRef.current = onProgramStatus;
  const onRecoveryStatusRef = useRef(onRecoveryStatus); onRecoveryStatusRef.current = onRecoveryStatus;
  const themeRef = useRef<TerminalTheme>({ ...DEFAULT_TERMINAL_THEME, ...(theme || {}) });
  themeRef.current = { ...DEFAULT_TERMINAL_THEME, ...(theme || {}) };

  const rafIdRef = useRef<number>(0);
  const forceFullPaintRef = useRef(true);
  const remoteSizeRef = useRef<{ cols: number; rows: number } | null>(null);
  const localSizeRef = useRef<{ cols: number; rows: number } | null>(null);
  const resizeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const wheelAccumYRef = useRef(0);
  const draggingSelectionRef = useRef(false);
  const cancelSelectionDragRef = useRef<(() => void) | null>(null);
  const autoscrollTimerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const lastDragCoordsRef = useRef<{ col: number; row: number; x: number; y: number; rect: boolean } | null>(null);
  const hoveredLinkRef = useRef<{ row: number; col: number } | null>(null);
  const composingRef = useRef(false);
  const clipboardGenerationRef = useRef(0);
  const uploadingRef = useRef(false);
  const uploadAbortRef = useRef<AbortController | null>(null);
  const mountedRef = useRef(true);
  const pendingInitialViewRef = useRef(false);

  const { registerSend, unregisterSend, routeInput, setFocusedSessionId, broadcastMode, focusedSessionId } = useInputBroadcast();
  const routeInputRef = useRef(routeInput);

  useEffect(() => { autoScrollRef.current = autoScroll; }, [autoScroll]);
  useEffect(() => { onTranscriptChange?.(transcriptEnabled); }, [onTranscriptChange, transcriptEnabled]);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      uploadAbortRef.current?.abort();
    };
  }, [sessionId]);

  const scheduleRender = useCallback((forceFull = false) => {
    if (forceFull) forceFullPaintRef.current = true;
    if (rafIdRef.current !== 0) return;
    rafIdRef.current = requestAnimationFrame(() => {
      rafIdRef.current = 0;
      const engine = renderEngine();
      const renderer = rendererRef.current;
      const surface = surfaceRef.current;
      if (!engine || !renderer || !surface) return;

      const innerW = Math.max(1, surface.clientWidth);
      const innerH = Math.max(1, surface.clientHeight);
      const sizeChanged = renderer.syncCanvasSize(engine.cols, engine.rows, innerW, innerH);
      const matches = engine.getViewportSearchMatches();
      const search = engineRef.current?.getSearchCounts();
      setSearchCount(search?.total ?? 0);
      setSearchIndex(search?.index ?? -1);
      const force = forceFullPaintRef.current || sizeChanged || matches.length > 0;
      forceFullPaintRef.current = false;

      const frame = engine.updateRenderState(force);
      const activeFrame =
        renderer.needsFullRepaintForCursorOrSearch(frame.cursor.y, matches) && !force
          ? engine.updateRenderState(true)
          : frame;

      if (engine !== engineRef.current) activeFrame.cursor.visible = false;
      surface.dataset.cellWidth = String(metricsRef.current.cellWidth);
      surface.dataset.cellHeight = String(metricsRef.current.cellHeight);
      surface.dataset.terminalColumns = String(engine.cols);
      surface.classList.toggle('enable-mouse-events', engine.isMouseTracking());
      renderer.paint(activeFrame, {
        focused: focusedRef.current,
        cursorBlinkOn: cursorBlinkRef.current,
        selectionColor: themeRef.current.selectionBackground || 'rgba(124, 106, 247, 0.35)',
        searchMatchColor: 'rgba(124, 106, 247, 0.30)',
        searchActiveColor: 'rgba(80, 250, 123, 0.45)',
        searchMatches: matches,
        hoveredHyperlinkRow: hoveredLinkRef.current?.row,
        hoveredHyperlinkCol: hoveredLinkRef.current?.col,
      });

      // Keep accessible DOM text mirror in sync with Ghostty's viewport rows (zero extra WASM calls)
      const a11yRows = a11yRowsRef.current;
      if (a11yRows) {
        const { cellWidth, cellHeight } = metricsRef.current;
        const rowHeightCss = `${cellHeight}px`;
        const rowWidthCss = `${engine.cols * cellWidth}px`;
        const lines = viewportLinesRef.current;
        const resizedRows = a11yRows.childElementCount !== activeFrame.rows;
        while (a11yRows.childElementCount < activeFrame.rows) {
          const div = document.createElement('div');
          div.style.whiteSpace = 'pre';
          div.style.overflow = 'hidden';
          a11yRows.appendChild(div);
        }
        while (a11yRows.childElementCount > activeFrame.rows) {
          a11yRows.lastElementChild?.remove();
        }
        if (lines.length !== activeFrame.rows) {
          lines.length = activeFrame.rows;
          for (let i = 0; i < activeFrame.rows; i++) {
            if (lines[i] === undefined) lines[i] = '';
          }
        }
        if (resizedRows || sizeChanged) {
          for (let i = 0; i < a11yRows.childElementCount; i++) {
            const div = a11yRows.children[i] as HTMLDivElement;
            div.style.height = rowHeightCss;
            div.style.lineHeight = rowHeightCss;
            div.style.width = rowWidthCss;
          }
        }
        for (const row of activeFrame.changedRows) {
          if (row.y < a11yRows.childElementCount) {
            const div = a11yRows.children[row.y] as HTMLDivElement;
            div.style.height = rowHeightCss;
            div.style.lineHeight = rowHeightCss;
            div.style.width = rowWidthCss;
            lines[row.y] = populateA11yRow(div, row.cells);
          }
        }
      }

      const sb = scrollEngine()?.getScrollbar() ?? engine.getScrollbar();
      setScrollbar(prev =>
        prev.total === sb.total && prev.offset === sb.offset && prev.len === sb.len ? prev : sb,
      );

      if (pendingInitialViewRef.current) {
        pendingInitialViewRef.current = false;
        onInitialViewRef.current?.();
      }
    });
  }, []);

  const sendDirect = useCallback((data: string) => {
    if (!data) return;
    wsHandleRef.current?.send({ type: 'input', data });
  }, []);

  const sendTypedInput = useCallback((data: string) => {
    if (!data) return;
    routeInputRef.current(sessionId, data);
  }, [sessionId]);

  const scrollToLiveOutput = useCallback(() => {
    userScrolledRef.current = false;
    engineRef.current?.scrollToBottom();
    historyRef.current?.engine?.scrollToBottom();
    scheduleRender(true);
  }, [scheduleRender]);

  const pasteText = useCallback((text: string, localOnly = false) => {
    const engine = engineRef.current;
    if (!engine || !text) return;
    if (new TextEncoder().encode(text).length > MAX_TERMINAL_PASTE_BYTES) {
      setInputError('Paste at most 128 KiB of text at a time.');
      return;
    }
    const normalized = text.replace(/\r?\n/g, '\r');
    const encoded = engine.encodePaste(normalized);
    if (!encoded) {
      setInputError('The terminal could not encode clipboard text.');
      return;
    }
    if (localOnly) sendDirect(encoded);
    else sendTypedInput(encoded);
    if (autoScrollRef.current) scrollToLiveOutput();
  }, [scrollToLiveOutput, sendDirect, sendTypedInput]);

  const transferFiles = async (files: File[]) => {
    if (!files.length) return;
    if (sessionId.startsWith('@')) {
      setInputError('File transfer is available in the owning server’s focused workspace.');
      return;
    }
    if (uploadingRef.current) {
      setInputError('A file transfer is already running. Wait for it to finish, then retry.');
      return;
    }
    if (stateRef.current !== 'connected') {
      setInputError('Reconnect the terminal before transferring files.');
      return;
    }
    if (files.length > 16) {
      setInputError('Drop or paste at most 16 files at a time.');
      return;
    }
    if (files.some(file => file.size > MAX_TERMINAL_FILE_BYTES)) {
      setInputError('Each file must be at most 10 MiB.');
      return;
    }
    uploadingRef.current = true;
    const controller = new AbortController();
    uploadAbortRef.current = controller;
    setInputError('');
    setUploadedPaths([]);
    try {
      for (const [index, file] of files.entries()) {
        if (!mountedRef.current) break;
        setUploadNotice(`Transferring ${index + 1}/${files.length}: ${file.name || 'clipboard image'}…`);
        const result = await api.uploadTerminalFile(sessionId, file, controller.signal);
        if (!mountedRef.current) break;
        setUploadedPaths(previous => [...previous, result.path]);
        pasteText(quoteTerminalPath(result.path) + ' ', true);
        textareaRef.current?.focus({ preventScroll: true });
        setUploadNotice(`Delivered ${index + 1}/${files.length} to this terminal’s host.`);
      }
    } catch (err) {
      if (mountedRef.current) {
        setUploadNotice('');
        setInputError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      uploadingRef.current = false;
    }
  };
  const transferRef = useRef(transferFiles); transferRef.current = transferFiles;

  const pasteFromDesktop = async () => {
    if (stateRef.current !== 'connected') {
      setInputError('Reconnect the terminal before pasting.');
      return;
    }
    try {
      if (navigator.clipboard?.read) {
        const items = await navigator.clipboard.read();
        const files: File[] = [];
        let text = '';
        for (const item of items) {
          const imageType = item.types.find(type => type.startsWith('image/'));
          if (imageType) {
            const blob = await item.getType(imageType);
            files.push(
              new File(
                [blob],
                `clipboard-${Date.now()}.${imageType === 'image/jpeg' ? 'jpg' : imageType.split('/')[1]}`,
                { type: imageType },
              ),
            );
          } else if (item.types.includes('text/plain')) {
            text += await (await item.getType('text/plain')).text();
          }
        }
        if (files.length) await transferRef.current(files);
        else pasteText(text);
      } else if (navigator.clipboard?.readText) {
        const text = await navigator.clipboard.readText();
        pasteText(text);
      } else {
        throw new Error('Clipboard API unavailable');
      }
    } catch {
      setInputError(
        'Browser clipboard access is unavailable or denied. Focus this terminal and use Cmd+V (Mac) or Ctrl+V / Ctrl+Shift+V to paste text or images directly.',
      );
    }
    textareaRef.current?.focus({ preventScroll: true });
  };
  const pasteDesktopRef = useRef(pasteFromDesktop); pasteDesktopRef.current = pasteFromDesktop;

  const copySelectionNow = useCallback(() => {
    const text = renderEngine()?.getSelectionText() ?? '';
    if (!text) {
      setInputError('Select terminal text first. In mouse-enabled apps, hold Option on Mac or Shift elsewhere while selecting.');
      return;
    }
    void copyDesktopText(text).then(copied => {
      if (!copied) {
        setInputError('The browser blocked clipboard access. Use HTTPS or localhost and allow clipboard access for this site.');
      }
      textareaRef.current?.focus({ preventScroll: true });
    });
  }, []);

  const fitToContainer = useCallback((sendRemoteResize = true) => {
    const engine = engineRef.current;
    const surface = surfaceRef.current;
    if (!engine || !surface) return;
    const width = surface.clientWidth;
    const height = surface.clientHeight;
    if (width <= 0 || height <= 0) return;

    const m = metricsRef.current;
    const cols = Math.max(2, Math.min(500, Math.floor(width / m.cellWidth)));
    const rows = Math.max(1, Math.min(200, Math.floor(height / m.cellHeight)));
    const previous = localSizeRef.current;
    localSizeRef.current = { cols, rows };
    // Once joined, parse the shared stream at the PTY's dimensions. A local
    // container change is a request, not permission to reflow the shared grid.
    const size = remoteSizeRef.current ?? localSizeRef.current;
    engine.resize(size.cols, size.rows, m.cellWidth, m.cellHeight);
    historyRef.current?.resize(size.cols, size.rows, m.cellWidth, m.cellHeight);
    scheduleRender(true);

    if (sendRemoteResize && (previous?.cols !== cols || previous?.rows !== rows)) {
      if (resizeTimerRef.current) clearTimeout(resizeTimerRef.current);
      resizeTimerRef.current = setTimeout(() => {
        resizeTimerRef.current = null;
        wsHandleRef.current?.send({ type: 'resize', cols, rows });
      }, 30);
    }
  }, [scheduleRender]);

  // Imperative handle matching existing Terminal.tsx callers
  useImperativeHandle(ref, () => ({
    acknowledgeBrowser: (id: string) => { wsHandleRef.current?.send({ type: 'browser_ack', data: id }); },
    scrollToBottom: scrollToLiveOutput,
    scrollPages: (delta: number) => {
      const engine = engineRef.current;
      if (!engine || delta === 0) return;
      const lines = Math.max(1, engine.rows - 1) * Math.sign(delta);
      if (engine.isMouseTracking()) {
        const btn = delta < 0 ? 4 : 5;
        const surface = surfaceRef.current;
        const m = metricsRef.current;
        const metrics = {
          screenWidth: surface?.clientWidth ?? 640,
          screenHeight: surface?.clientHeight ?? 384,
          cellWidth: m.cellWidth,
          cellHeight: m.cellHeight,
        };
        for (let i = 0; i < Math.abs(lines); i++) {
          const seq = engine.encodeMouse('press', btn, metrics.screenWidth / 2, metrics.screenHeight / 2, 0, metrics);
          if (seq) sendDirect(seq);
        }
        return;
      }
      const target = scrollEngine();
      if (!target) return;
      if (engine.isAlternateScreen() && target.getScrollbackRows() === 0) {
        sendDirect(delta < 0 ? '\x1b[5~' : '\x1b[6~');
        return;
      }
      target.scrollLines(lines);
      const sb = target.getScrollbar();
      userScrolledRef.current = !sb.atBottom;
      scheduleRender(true);
    },
    isAtBottom: () => !userScrolledRef.current,
    sendInput: (data: string) => sendDirect(data),
    pasteInput: (data: string) => {
      if (stateRef.current !== 'connected' || !engineRef.current) {
        throw new Error('File delivered, but the terminal disconnected. Reconnect and paste the displayed path.');
      }
      pasteText(data, true);
    },
    uploadFiles: files => { void transferRef.current(files); },
    focus: () => { textareaRef.current?.focus({ preventScroll: true }); },
    openSearch: () => {
      setFocusedSessionId(sessionId);
      onFocusGainedRef.current();
      setShowSearch(true);
      requestAnimationFrame(() => searchInputRef.current?.focus());
    },
    copySelection: copySelectionNow,
    pasteFromDesktop: () => { void pasteDesktopRef.current(); },
    toggleTranscript: () => {
      wsHandleRef.current?.send({ type: 'transcript_toggle' });
      textareaRef.current?.focus({ preventScroll: true });
    },
  }), [copySelectionNow, pasteText, scheduleRender, sendDirect, sessionId, setFocusedSessionId]);

  // Handle incoming backend WebSocket messages
  const handleMessage = useCallback((msg: WebSocketMessage) => {
    const engine = engineRef.current;
    switch (msg.type) {
      case 'clipboard': {
        const text = msg.data ?? '';
        void copyDesktopText(text).then(copied => {
          if (!copied) {
            setInputError('The browser blocked clipboard access. Use HTTPS or localhost and allow clipboard access for this site.');
          }
        });
        break;
      }
      case 'clipboard_read': {
        if (!msg.request_id || !document.hasFocus() || document.activeElement !== textareaRef.current) break;
        if (!navigator.clipboard?.readText) {
          setInputError('Clipboard access requires HTTPS or localhost and browser support.');
          break;
        }
        const socket = wsHandleRef.current;
        const generation = clipboardGenerationRef.current;
        void navigator.clipboard.readText().then(text => {
          if (
            clipboardGenerationRef.current !== generation ||
            wsHandleRef.current?.send !== socket?.send ||
            !document.hasFocus() ||
            document.activeElement !== textareaRef.current
          ) return;
          if (new TextEncoder().encode(text).length > MAX_TERMINAL_PASTE_BYTES) {
            setInputError('Clipboard text exceeds the 128 KiB terminal limit.');
            return;
          }
          socket?.send({ type: 'clipboard_reply', request_id: msg.request_id, data: text });
        }).catch(() => {
          setInputError('The browser blocked clipboard access. Use HTTPS or localhost and allow clipboard access for this site.');
        });
        break;
      }
      case 'browser_open':
        if (msg.url && onOpenLinkRef.current) onOpenLinkRef.current(msg.url, msg.request_id);
        break;
      case 'resize':
        if (msg.cols && msg.rows && engine) {
          remoteSizeRef.current = { cols: msg.cols, rows: msg.rows };
          const m = metricsRef.current;
          engine.resize(msg.cols, msg.rows, m.cellWidth, m.cellHeight);
          historyRef.current?.resize(msg.cols, msg.rows, m.cellWidth, m.cellHeight);
          scheduleRender(true);
        }
        break;
      case 'output':
        if (msg.data && engine) {
          const prevSb = engine.getScrollbar();
          const shouldStayBottom = autoScrollRef.current && !userScrolledRef.current;
          const history = historyRef.current;
          const previousHistory = history?.engine;
          const previousScrollbar = previousHistory?.getScrollbar();
          history?.write(msg.data);
          const nextHistory = history?.engine;
          if (nextHistory && (shouldStayBottom || nextHistory !== previousHistory)) {
            nextHistory.scrollToBottom();
          } else if (previousScrollbar && !previousScrollbar.atBottom) {
            nextHistory?.scrollToRow(previousScrollbar.offset);
          }
          const rangBell = engine.write(msg.data);
          if (rangBell) onBellRef.current?.();
          if (shouldStayBottom) {
            engine.scrollToBottom();
          } else if (!prevSb.atBottom) {
            engine.scrollToRow(prevSb.offset);
          }
          scheduleRender(nextHistory !== previousHistory || !!previousScrollbar &&
            !previousScrollbar.atBottom && !!nextHistory?.getScrollbar().atBottom);
        }
        break;
      case 'status':
        if (msg.minimized === true) window.dispatchEvent(new Event('webmux-sessions-changed'));
        if (msg.cols && msg.rows && engine) {
          remoteSizeRef.current = { cols: msg.cols, rows: msg.rows };
          const m = metricsRef.current;
          engine.resize(msg.cols, msg.rows, m.cellWidth, m.cellHeight);
          historyRef.current?.resize(msg.cols, msg.rows, m.cellWidth, m.cellHeight);
        }
        if (msg.viewer_id || msg.state === 'connected') {
          engine?.reset();
          historyRef.current?.reset();
          userScrolledRef.current = false;
          if (msg.viewer_id) pendingInitialViewRef.current = true;
          scheduleRender(true);
        }
        if (msg.state === 'connecting' || msg.state === 'connected' || msg.state === 'disconnected' || msg.state === 'error') {
          onStateChangeRef.current(msg.state);
        }
        if (typeof msg.transcript_enabled === 'boolean') setTranscriptEnabled(msg.transcript_enabled);
        break;
      case 'recovery_status':
        if (msg.recovery) onRecoveryStatusRef.current?.(msg.recovery);
        if (msg.message) setInputError(msg.message);
        break;
      case 'input_error':
        if (msg.message) setInputError(msg.message);
        break;
      case 'transcript_status':
        if (typeof msg.transcript_enabled === 'boolean') setTranscriptEnabled(msg.transcript_enabled);
        if (msg.message) console.error(`Transcript logging: ${msg.message}`);
        break;
      case 'viewer_join':
      case 'viewer_leave':
      case 'focus':
        onViewerUpdateRef.current(msg.viewer_count ?? 0, msg.focus_owner);
        break;
      case 'program_status':
        onProgramStatusRef.current?.(msg);
        break;
      default:
        break;
    }
  }, [scheduleRender]);

  // Connect using standard ANSI (no xterm-private snapshot_profile!)
  const wsHandle = useWebSocket({
    presentationOperation,
    sessionId,
    enabled: engineReady,
    queueInputWhileInitializing: true,
    onMessage: handleMessage,
    onSendError: setInputError,
    onRendererUnsupported: onRendererUnsupported
      ? (pendingInput: string) => {
          const restoreFocus =
            focusedRef.current ||
            (textareaRef.current !== null && document.activeElement === textareaRef.current);
          onRendererUnsupported({ pendingInput, restoreFocus });
        }
      : undefined,
    onOpen: () => {
      onTransportChangeRef.current?.(true);
      const engine = engineRef.current;
      if (engine) {
        wsHandleRef.current?.send({ type: 'resize', ...(localSizeRef.current ?? { cols: engine.cols, rows: engine.rows }) });
      }
      if (!onTransportChangeRef.current) onStateChangeRef.current('connected');
    },
    onClose: () => {
      onTransportChangeRef.current?.(false);
      if (!onTransportChangeRef.current) onStateChangeRef.current('disconnected');
    },
  });

  useLayoutEffect(() => { wsHandleRef.current = wsHandle; }, [wsHandle]);

  // Unregister on layout teardown before another renderer claims the same session.
  useLayoutEffect(() => {
    const sendInput = (data: string) => { wsHandleRef.current?.send({ type: 'input', data }); };
    registerSend(sessionId, sendInput);
    return () => unregisterSend(sessionId);
  }, [sessionId, registerSend, unregisterSend]);

  // Initialize libghostty-vt WASM engine & Canvas renderer
  useEffect(() => {
    let cancelled = false;
    setEngineReady(false);
    setEngineError('');

    void loadGhosttyWasm()
      .then(runtime => {
        if (cancelled || !canvasRef.current || !surfaceRef.current) return;
        const normalizedFont = normalizeTerminalFontFamily(fontFamily);
        const metrics = measureCellMetrics(normalizedFont, fontSize);
        metricsRef.current = metrics;

        const innerW = Math.max(1, surfaceRef.current.clientWidth);
        const innerH = Math.max(1, surfaceRef.current.clientHeight);
        const cols = Math.max(2, Math.min(500, Math.floor(innerW / metrics.cellWidth) || 80));
        const rows = Math.max(1, Math.min(200, Math.floor(innerH / metrics.cellHeight) || 24));

        const engine = new GhosttyTerminalEngine(runtime, cols, rows, 10_000);
        engine.setTheme(themeRef.current);
        historyRef.current = new AlternateScreenHistory(() => {
          const history = new GhosttyTerminalEngine(runtime, engine.cols, engine.rows, 10_000);
          const { cellWidth, cellHeight } = metricsRef.current;
          history.resize(engine.cols, engine.rows, cellWidth, cellHeight);
          history.setTheme(themeRef.current);
          return history;
        });
        const renderer = new TerminalCanvasRenderer(canvasRef.current, metrics);

        engineRef.current = engine;
        rendererRef.current = renderer;
        setEngineReady(true);
        scheduleRender(true);

        void loadTerminalFontFamily(normalizedFont, fontSize).then(() => {
          if (cancelled || engineRef.current !== engine) return;
          const refreshed = measureCellMetrics(normalizedFont, fontSize);
          metricsRef.current = refreshed;
          renderer.setMetrics(refreshed);
          fitToContainer(true);
        });
      })
      .catch(err => {
        if (!cancelled) setEngineError(`Terminal engine failed to load: ${String(err)}`);
      });

    return () => {
      cancelled = true;
      if (rafIdRef.current) {
        cancelAnimationFrame(rafIdRef.current);
        rafIdRef.current = 0;
      }
      if (resizeTimerRef.current) {
        clearTimeout(resizeTimerRef.current);
        resizeTimerRef.current = null;
      }
      cancelSelectionDragRef.current?.();
      historyRef.current?.reset();
      historyRef.current = null;
      engineRef.current?.dispose();
      engineRef.current = null;
      rendererRef.current = null;
      setEngineReady(false);
    };
    // Re-create engine only when session changes
  }, [sessionId]);

  // Update theme live without tearing down engine
  useEffect(() => {
    const engine = engineRef.current;
    if (!engine) return;
    const terminalTheme = { ...DEFAULT_TERMINAL_THEME, ...(theme || {}) };
    engine.setTheme(terminalTheme);
    historyRef.current?.setTheme(terminalTheme);
    scheduleRender(true);
  }, [theme, scheduleRender]);

  // Update font metrics live
  useEffect(() => {
    const engine = engineRef.current;
    const renderer = rendererRef.current;
    if (!engine || !renderer) return;
    let cancelled = false;
    const normalizedFont = normalizeTerminalFontFamily(fontFamily);
    const apply = () => {
      if (cancelled || engineRef.current !== engine) return;
      const metrics = measureCellMetrics(normalizedFont, fontSize);
      metricsRef.current = metrics;
      renderer.setMetrics(metrics);
      fitToContainer(true);
    };
    apply();
    void loadTerminalFontFamily(normalizedFont, fontSize).then(apply);
    window.addEventListener(TERMINAL_FONTS_LOADED_EVENT, apply);
    return () => {
      cancelled = true;
      window.removeEventListener(TERMINAL_FONTS_LOADED_EVENT, apply);
    };
  }, [fontFamily, fontSize, fitToContainer]);

  // ResizeObserver -> continuous smooth reflow on pane/divider drag
  useEffect(() => {
    const surface = surfaceRef.current;
    if (!surface || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      if (surface.clientWidth > 0 && surface.clientHeight > 0) {
        fitToContainer(true);
      }
    });
    observer.observe(surface);
    return () => observer.disconnect();
  }, [fitToContainer]);

  // Blink cursor only while focused
  useEffect(() => {
    if (!focused) {
      cursorBlinkRef.current = true;
      scheduleRender(true);
      return;
    }
    cursorBlinkRef.current = true;
    scheduleRender(true);
    const timer = setInterval(() => {
      cursorBlinkRef.current = !cursorBlinkRef.current;
      scheduleRender(true);
    }, 530);
    return () => clearInterval(timer);
  }, [focused, scheduleRender]);

  // Re-focus active terminal when broadcast mode toggles
  useEffect(() => {
    if (broadcastMode && !showSearch && focusedSessionId === sessionId) {
      textareaRef.current?.focus({ preventScroll: true });
    }
  }, [broadcastMode, focusedSessionId, sessionId, showSearch]);

  // Snap to bottom when autoScroll is re-enabled
  useEffect(() => {
    if (autoScroll) scrollToLiveOutput();
  }, [autoScroll, scrollToLiveOutput]);

  // Dismiss context menu on outside click
  useEffect(() => {
    if (!contextMenu) return;
    const close = () => setContextMenu(null);
    window.addEventListener('mousedown', close);
    window.addEventListener('blur', close);
    return () => {
      window.removeEventListener('mousedown', close);
      window.removeEventListener('blur', close);
    };
  }, [contextMenu]);

  // --- Coordinate Helpers ---

  const surfaceCoords = (clientX: number, clientY: number) => {
    const surface = surfaceRef.current;
    const engine = engineRef.current;
    const m = metricsRef.current;
    if (!surface || !engine) {
      return { x: 0, y: 0, col: 0, row: 0, width: 1, height: 1 };
    }
    const rect = surface.getBoundingClientRect();
    const x = clientX - rect.left;
    const y = clientY - rect.top;
    const col = Math.max(0, Math.min(engine.cols - 1, Math.floor(x / m.cellWidth)));
    const row = Math.max(0, Math.min(engine.rows - 1, Math.floor(y / m.cellHeight)));
    return {
      x,
      y,
      col,
      row,
      width: Math.max(1, rect.width),
      height: Math.max(1, rect.height),
    };
  };

  // --- Native Wheel & Trackpad Scrolling ---

  useEffect(() => {
    const surface = surfaceRef.current;
    if (!surface) return;
    const onWheel = (event: WheelEvent) => {
      const engine = engineRef.current;
      if (!engine) return;
      // Let browser zoom (Ctrl/Meta+wheel) and 2D workspace panning (Shift+wheel) pass through.
      if (event.ctrlKey || event.metaKey || (event.shiftKey && !event.altKey)) return;

      event.preventDefault();
      event.stopPropagation();

      const m = metricsRef.current;
      const deltaPx =
        event.deltaMode === WheelEvent.DOM_DELTA_LINE
          ? event.deltaY * m.cellHeight * 3
          : event.deltaMode === WheelEvent.DOM_DELTA_PAGE
            ? event.deltaY * engine.rows * m.cellHeight
            : event.deltaY;

      wheelAccumYRef.current += deltaPx;
      const lines = Math.trunc(wheelAccumYRef.current / m.cellHeight);
      if (lines === 0) return;
      wheelAccumYRef.current -= lines * m.cellHeight;

      const coords = surfaceCoords(event.clientX, event.clientY);

      // 1. Mouse-tracking TUI owns wheel events unless user forces selection modifier
      const bypassMouse = IS_MAC ? event.altKey : event.shiftKey;
      if (engine.isMouseTracking() && !bypassMouse) {
        const button = lines < 0 ? 4 : 5;
        const count = Math.min(10, Math.abs(lines));
        const mods = mouseEventToGhosttyMods(event);
        const metrics = {
          screenWidth: coords.width,
          screenHeight: coords.height,
          cellWidth: m.cellWidth,
          cellHeight: m.cellHeight,
        };
        for (let i = 0; i < count; i++) {
          const seq = engine.encodeMouse('press', button, coords.x, coords.y, mods, metrics);
          if (seq) sendDirect(seq);
        }
        return;
      }

      const target = scrollEngine();
      if (!target) return;
      target.scrollLines(lines);
      const sb = target.getScrollbar();
      userScrolledRef.current = !sb.atBottom;
      scheduleRender(true);
    };

    surface.addEventListener('wheel', onWheel, { passive: false });
    return () => surface.removeEventListener('wheel', onWheel);
  }, [scheduleRender, sendDirect]);

  // --- Mouse Selection, Mouse Reporting & Hyperlink Click ---

  const stopAutoscroll = useCallback(() => {
    if (autoscrollTimerRef.current) {
      clearInterval(autoscrollTimerRef.current);
      autoscrollTimerRef.current = null;
    }
  }, []);

  const handleMouseDown = (event: ReactMouseEvent<HTMLDivElement>) => {
    setContextMenu(null);
    const engine = renderEngine();
    textareaRef.current?.focus({ preventScroll: true });
    wsHandleRef.current?.send({ type: 'focus' });
    if (localSizeRef.current) wsHandleRef.current?.send({ type: 'resize', ...localSizeRef.current });
    setFocusedSessionId(sessionId);
    onFocusGainedRef.current();
    if (!engine) return;

    const coords = surfaceCoords(event.clientX, event.clientY);
    const m = metricsRef.current;

    const linkUri =
      engine.getHyperlinkAt(coords.col, coords.row) ||
      findPlainUrlAt(viewportLinesRef.current[coords.row] ?? '', coords.col);

    // Cmd+Click (Mac) or Ctrl+Click (other) opens hyperlink immediately
    if (event.button === 0 && linkUri && (IS_MAC ? event.metaKey : event.ctrlKey)) {
      event.preventDefault();
      if (onOpenLinkRef.current) onOpenLinkRef.current(linkUri);
      else window.open(linkUri, '_blank', 'noopener,noreferrer');
      return;
    }

    const forceSelection = IS_MAC ? event.altKey : event.shiftKey;
    const pendingLinkClick =
      event.button === 0 && !forceSelection && event.detail <= 1 && linkUri
        ? { uri: linkUri, col: coords.col, row: coords.row }
        : null;

    if (engine === engineRef.current && engine.isMouseTracking() && !forceSelection && !pendingLinkClick) {
      const btn = domButtonToGhosttyButton(event.button);
      const seq = engine.encodeMouse('press', btn, coords.x, coords.y, mouseEventToGhosttyMods(event), {
        screenWidth: coords.width,
        screenHeight: coords.height,
        cellWidth: m.cellWidth,
        cellHeight: m.cellHeight,
      });
      if (seq) {
        event.preventDefault();
        sendDirect(seq);
        return;
      }
    }

    if (event.button !== 0) return;
    event.preventDefault();

    // Ghostty owns the character, word, and logical line boundaries.
    cancelSelectionDragRef.current?.();
    const mouseTracking = engine.isMouseTracking();
    const rectMode = event.altKey && !mouseTracking;
    engine.selectionPress(coords.col, coords.row, coords.x, coords.y, event.timeStamp || performance.now(), rectMode, m.cellWidth);
    draggingSelectionRef.current = true;
    lastDragCoordsRef.current = { col: coords.col, row: coords.row, x: coords.x, y: coords.y, rect: rectMode };
    scheduleRender(true);

    const onWindowMove = (moveEv: MouseEvent) => {
      if (!draggingSelectionRef.current || renderEngine() !== engine) return;
      const c = surfaceCoords(moveEv.clientX, moveEv.clientY);
      const rMode = moveEv.altKey && !mouseTracking;
      lastDragCoordsRef.current = { col: c.col, row: c.row, x: c.x, y: c.y, rect: rMode };
      const { autoscroll } = engine.selectionDrag(
        c.col, c.row, c.x, c.y, metricsRef.current.cellWidth, c.height, rMode,
      );
      scheduleRender(true);

      if (autoscroll !== AUTOSCROLL_NONE && !autoscrollTimerRef.current) {
        autoscrollTimerRef.current = setInterval(() => {
          const eng = renderEngine() === engine ? engine : null;
          const last = lastDragCoordsRef.current;
          const surf = surfaceRef.current;
          if (!eng || !last || !surf) { stopAutoscroll(); return; }
          const h = Math.max(1, surf.clientHeight);
          const ok = eng.selectionAutoscrollTick(last.col, last.row, last.x, last.y, metricsRef.current.cellWidth, h, last.rect);
          if (!ok) stopAutoscroll();
          scheduleRender(true);
        }, 50);
      } else if (autoscroll === AUTOSCROLL_NONE) {
        stopAutoscroll();
      }
    };

    const detach = () => {
      window.removeEventListener('mousemove', onWindowMove, true);
      window.removeEventListener('mouseup', onWindowUp, true);
      window.removeEventListener('blur', cancel);
      stopAutoscroll();
      draggingSelectionRef.current = false;
      lastDragCoordsRef.current = null;
      cancelSelectionDragRef.current = null;
    };

    const cancel = () => {
      detach();
      engine.selectionRelease();
    };

    const onWindowUp = (upEv: MouseEvent) => {
      if (upEv.button !== 0) return;
      // This gesture owns the release, even if the mouse left the terminal.
      upEv.stopPropagation();
      const last = lastDragCoordsRef.current;
      detach();
      const eng = renderEngine() === engine ? engine : null;
      if (!eng) {
        engine.selectionRelease();
        return;
      }
      const c = surfaceCoords(upEv.clientX, upEv.clientY);
      if (last && (c.x !== last.x || c.y !== last.y)) {
        eng.selectionDrag(c.col, c.row, c.x, c.y, metricsRef.current.cellWidth, c.height, upEv.altKey && !mouseTracking);
      }
      eng.selectionRelease(c.col, c.row);
      scheduleRender(true);

      // Plain single-click on an OSC 8 or plain URL link without drag-selection opens it
      const selected = eng.getSelectionText();
      if (pendingLinkClick && !selected && c.col === pendingLinkClick.col && c.row === pendingLinkClick.row) {
        if (onOpenLinkRef.current) onOpenLinkRef.current(pendingLinkClick.uri);
        else window.open(pendingLinkClick.uri, '_blank', 'noopener,noreferrer');
        return;
      }

      // Auto-copy completed selection on mouseup (retaining user gesture!)
      if (selected && document.hasFocus()) {
        void copyDesktopText(selected).then(copied => {
          if (!copied && renderEngine() === eng) {
            setInputError('The browser blocked automatic copy. Use Cmd+C (Mac) or Ctrl+Shift+C to copy the selection.');
          }
        });
      }
    };

    // Capture before nested workspace widgets can consume the drag.
    cancelSelectionDragRef.current = cancel;
    window.addEventListener('mousemove', onWindowMove, true);
    window.addEventListener('mouseup', onWindowUp, true);
    window.addEventListener('blur', cancel);
  };

  const handleMouseMove = (event: ReactMouseEvent<HTMLDivElement>) => {
    const engine = engineRef.current;
    if (renderEngine() !== engine) return;
    if (!engine) return;
    const coords = surfaceCoords(event.clientX, event.clientY);

    // Hyperlink hover feedback (OSC 8 or plain URL)
    const uri =
      engine.getHyperlinkAt(coords.col, coords.row) ||
      findPlainUrlAt(viewportLinesRef.current[coords.row] ?? '', coords.col);
    if (uri) {
      if (hoveredLinkRef.current?.row !== coords.row || hoveredLinkRef.current?.col !== coords.col) {
        hoveredLinkRef.current = { row: coords.row, col: coords.col };
        scheduleRender(true);
      }
      setCursorStyleCss('pointer');
    } else {
      if (hoveredLinkRef.current) {
        hoveredLinkRef.current = null;
        scheduleRender(true);
      }
      const shape = engine.getMouseShape();
      setCursorStyleCss(MOUSE_SHAPE_TO_CSS[shape] || (engine.isMouseTracking() ? 'default' : 'text'));
    }

    if (draggingSelectionRef.current) return;
    if (!engine.isMouseTracking()) return;
    // Never forward hover motion unless button is held (protects against stale ANY-motion)
    if (event.buttons === 0 && engine.getMode(DEC_MODE_MOUSE_ANY)) return;

    const btn = event.buttons & 1 ? 1 : event.buttons & 4 ? 3 : event.buttons & 2 ? 2 : null;
    const seq = engine.encodeMouse('motion', btn, coords.x, coords.y, mouseEventToGhosttyMods(event), {
      screenWidth: coords.width,
      screenHeight: coords.height,
      cellWidth: metricsRef.current.cellWidth,
      cellHeight: metricsRef.current.cellHeight,
    });
    if (seq) sendDirect(seq);
  };

  const handleMouseUp = (event: ReactMouseEvent<HTMLDivElement>) => {
    const engine = engineRef.current;
    if (renderEngine() !== engine) return;
    if (!engine || draggingSelectionRef.current) return;
    const forceSelection = IS_MAC ? event.altKey : event.shiftKey;
    if (!engine.isMouseTracking() || forceSelection) return;
    const coords = surfaceCoords(event.clientX, event.clientY);
    const btn = domButtonToGhosttyButton(event.button);
    const seq = engine.encodeMouse('release', btn, coords.x, coords.y, mouseEventToGhosttyMods(event), {
      screenWidth: coords.width,
      screenHeight: coords.height,
      cellWidth: metricsRef.current.cellWidth,
      cellHeight: metricsRef.current.cellHeight,
    });
    if (seq) sendDirect(seq);
  };

  // --- Native Keyboard, Copy/Paste & IME ---

  const handleKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (composingRef.current || event.nativeEvent.isComposing || event.key === 'Process') return;
    const engine = engineRef.current;
    if (!engine) {
      if (event.key === 'Enter' && !event.altKey && !event.ctrlKey && !event.metaKey) {
        event.preventDefault();
        sendTypedInput('\r');
      }
      return;
    }

    const lower = event.key.toLowerCase();

    // Native Copy: Cmd+C (Mac), Ctrl+Shift+C (all), or Ctrl+C when selection exists (non-Mac)
    const hasSelection = renderEngine()?.hasSelection();
    if (
      (IS_MAC && event.metaKey && !event.ctrlKey && !event.altKey && lower === 'c') ||
      (event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey && lower === 'c') ||
      (!IS_MAC && event.ctrlKey && !event.shiftKey && !event.metaKey && !event.altKey && lower === 'c' && hasSelection)
    ) {
      if (hasSelection) {
        event.preventDefault();
        copySelectionNow();
      }
      return;
    }

    // Native Paste: let browser fire the paste event cleanly on the textarea
    if (
      (IS_MAC && event.metaKey && !event.ctrlKey && !event.altKey && lower === 'v') ||
      (event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey && lower === 'v') ||
      (!IS_MAC && event.ctrlKey && !event.shiftKey && !event.metaKey && !event.altKey && lower === 'v')
    ) {
      return;
    }

    // Mac Ctrl+V fallback for desktop paste (matching existing WebMux shortcut)
    if (IS_MAC && event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey && lower === 'v') {
      event.preventDefault();
      void pasteDesktopRef.current();
      return;
    }

    // Search: Cmd+F (Mac) or Ctrl+Shift+F
    if (
      (IS_MAC && event.metaKey && !event.ctrlKey && !event.altKey && lower === 'f') ||
      (event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey && lower === 'f')
    ) {
      event.preventDefault();
      setShowSearch(true);
      requestAnimationFrame(() => searchInputRef.current?.focus());
      return;
    }

    // Select All: Cmd+A (Mac) or Ctrl+Shift+A
    if (
      (IS_MAC && event.metaKey && !event.ctrlKey && !event.altKey && lower === 'a') ||
      (event.ctrlKey && event.shiftKey && !event.metaKey && !event.altKey && lower === 'a')
    ) {
      event.preventDefault();
      renderEngine()?.selectAll();
      scheduleRender(true);
      return;
    }

    // Shift+PageUp / Shift+PageDown / Shift+Home / Shift+End scrollback navigation
    if (event.shiftKey && !event.ctrlKey && !event.metaKey && !event.altKey) {
      const viewport = scrollEngine() ?? engine;
      if (event.key === 'PageUp') {
        event.preventDefault();
        viewport.scrollLines(-Math.max(1, viewport.rows - 1));
        userScrolledRef.current = !viewport.getScrollbar().atBottom;
        scheduleRender(true);
        return;
      }
      if (event.key === 'PageDown') {
        event.preventDefault();
        viewport.scrollLines(Math.max(1, viewport.rows - 1));
        userScrolledRef.current = !viewport.getScrollbar().atBottom;
        scheduleRender(true);
        return;
      }
      if (event.key === 'Home') {
        event.preventDefault();
        viewport.scrollToTop();
        userScrolledRef.current = !viewport.getScrollbar().atBottom;
        scheduleRender(true);
        return;
      }
      if (event.key === 'End') {
        event.preventDefault();
        scrollToLiveOutput();
        return;
      }
    }

    // Let other browser Meta shortcuts (Cmd+R, Cmd+L, Cmd+T, etc.) pass through
    if (IS_MAC && event.metaKey) return;

    const seq = engine.encodeKey(
      event.nativeEvent,
      event.repeat ? 'repeat' : 'press',
      IS_MAC,
    );
    if (seq) {
      event.preventDefault();
      event.stopPropagation();
      renderEngine()?.clearSelection();
      sendTypedInput(seq);
      if (autoScrollRef.current) scrollToLiveOutput();
      else scheduleRender(true);
    }
  };

  const handleCopy = (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const selected = renderEngine()?.getSelectionText();
    if (!selected) return;
    event.preventDefault();
    event.stopPropagation();
    event.clipboardData?.setData('text/plain', selected);
    void copyDesktopText(selected);
  };

  const handlePaste = (event: React.ClipboardEvent<HTMLTextAreaElement>) => {
    if (!event.clipboardData) return;
    event.preventDefault();
    event.stopPropagation();
    if (stateRef.current !== 'connected') {
      setInputError('Reconnect the terminal before pasting.');
      return;
    }
    const files = clipboardFiles(event.clipboardData);
    if (files.length) {
      void transferRef.current(files);
      return;
    }
    const text = event.clipboardData.getData('text/plain');
    if (text) pasteText(text);
  };

  const handleFocus = () => {
    focusedRef.current = true;
    setFocused(true);
    wsHandleRef.current?.send({ type: 'focus' });
    if (localSizeRef.current) wsHandleRef.current?.send({ type: 'resize', ...localSizeRef.current });
    setFocusedSessionId(sessionId);
    onFocusGainedRef.current();
    const seq = engineRef.current?.encodeFocus(true);
    if (seq) sendDirect(seq);
  };

  const handleBlur = () => {
    focusedRef.current = false;
    setFocused(false);
    clipboardGenerationRef.current++;
    const seq = engineRef.current?.encodeFocus(false);
    if (seq) sendDirect(seq);
  };

  // --- Interactive Overlay Scrollbar ---

  const hasScrollback = scrollbar.total > scrollbar.len && scrollbar.len > 0;
  const thumbRatio = hasScrollback ? Math.max(0.06, scrollbar.len / scrollbar.total) : 1;
  const maxOffset = Math.max(1, scrollbar.total - scrollbar.len);
  const thumbTopPct = hasScrollback ? (scrollbar.offset / maxOffset) * (1 - thumbRatio) * 100 : 0;
  const thumbHeightPct = thumbRatio * 100;

  const handleScrollbarMouseDown = (event: ReactMouseEvent<HTMLDivElement>) => {
    event.preventDefault();
    event.stopPropagation();
    const track = event.currentTarget;

    const scrollFromClientY = (clientY: number) => {
      const engine = scrollEngine();
      if (!engine) return;
      const rect = track.getBoundingClientRect();
      const sb = engine.getScrollbar();
      const maxOff = Math.max(0, sb.total - sb.len);
      if (maxOff === 0 || rect.height <= 0) return;
      const frac = Math.max(0, Math.min(1, (clientY - rect.top) / rect.height));
      const targetRow = Math.round(frac * maxOff);
      engine.scrollToRow(targetRow);
      userScrolledRef.current = targetRow < maxOff;
      scheduleRender(true);
    };

    scrollFromClientY(event.clientY);
    const onMove = (e: MouseEvent) => scrollFromClientY(e.clientY);
    const onUp = () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  // --- Search Helpers ---

  const runSearch = (query: string) => {
    setSearchQuery(query);
    const engine = engineRef.current;
    if (!engine) return;
    engine.search(query);
    scheduleRender(true);
  };

  const findMatch = (dir: 'next' | 'previous') => {
    const engine = engineRef.current;
    if (!engine || !searchQuery) return;
    if (dir === 'next') engine.searchNext();
    else engine.searchPrev();
    scheduleRender(true);
  };

  const closeSearch = () => {
    engineRef.current?.clearSearch();
    setShowSearch(false);
    setSearchQuery('');
    setSearchIndex(-1);
    setSearchCount(0);
    scheduleRender(true);
    textareaRef.current?.focus({ preventScroll: true });
  };

  const bgColor = themeRef.current.background || DEFAULT_TERMINAL_THEME.background;
  const overlayColor =
    state === 'disconnected'
      ? 'rgba(13,13,26,0.85)'
      : state === 'error'
        ? 'rgba(60,13,13,0.85)'
        : state === 'connecting'
          ? 'rgba(13,13,26,0.6)'
          : 'transparent';
  const showOverlay = state !== 'connected';

  return (
    <div
      ref={rootRef}
      className="ghostty-terminal xterm"
      data-terminal-session={sessionId}
      data-terminal-engine="libghostty-vt"
      data-1p-ignore
      style={{
        position: 'relative',
        width: '100%',
        height: '100%',
        padding: `${PADDING_Y}px ${PADDING_X}px`,
        boxSizing: 'border-box',
        background: bgColor,
        overflow: 'hidden',
        userSelect: 'none',
      }}
      onDragOver={event => {
        if (Array.from(event.dataTransfer.types).includes('Files')) {
          event.preventDefault();
          event.stopPropagation();
          event.dataTransfer.dropEffect = 'copy';
        }
      }}
      onDrop={event => {
        if (Array.from(event.dataTransfer.types).includes('Files')) {
          event.preventDefault();
          event.stopPropagation();
          void transferRef.current(clipboardFiles(event.dataTransfer));
        }
      }}
    >
      {/* Hidden native input sink for keyboard, IME composition, and OS paste */}
      <textarea
        ref={textareaRef}
        className="ghostty-input xterm-helper-textarea"
        aria-label="Terminal input"
        autoCapitalize="off"
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        onKeyDown={handleKeyDown}
        onCopy={handleCopy}
        onPaste={handlePaste}
        onFocus={handleFocus}
        onBlur={handleBlur}
        onCompositionStart={() => { composingRef.current = true; }}
        onCompositionEnd={event => {
          composingRef.current = false;
          const text = event.data;
          if (text) sendTypedInput(text);
          if (textareaRef.current) textareaRef.current.value = '';
        }}
        onInput={() => {
          // Forward direct text insertion (e.g. IME/emoji picker/dictation/insertText
          // that bypasses keydown) and reset the hidden textarea buffer.
          if (!composingRef.current && textareaRef.current && textareaRef.current.value) {
            const text = textareaRef.current.value;
            textareaRef.current.value = '';
            renderEngine()?.clearSelection();
            sendTypedInput(text);
            if (autoScrollRef.current) scrollToLiveOutput();
            else scheduleRender(true);
          }
        }}
        style={{
          position: 'absolute',
          left: 0,
          top: 0,
          width: 1,
          height: 1,
          opacity: 0,
          border: 0,
          padding: 0,
          resize: 'none',
          pointerEvents: 'none',
        }}
      />

      {/* Error / upload status banner */}
      {(engineError || uploadNotice || inputError || uploadedPaths.length > 0) && (
        <div
          style={{
            position: 'absolute',
            top: 0,
            left: 0,
            zIndex: 20,
            padding: '6px 10px',
            background: '#242442',
            color: '#eee',
            fontSize: 12,
            maxWidth: '100%',
            overflowWrap: 'anywhere',
          }}
        >
          <span role={engineError || inputError ? 'alert' : 'status'}>
            {engineError || inputError || uploadNotice}
          </span>{' '}
          <button
            onClick={() => {
              setEngineError('');
              setUploadNotice('');
              setInputError('');
              setUploadedPaths([]);
            }}
          >
            Dismiss
          </button>
          {uploadedPaths.length > 0 && (
            <details>
              <summary>Delivered file paths</summary>
              <div style={{ whiteSpace: 'pre-wrap', userSelect: 'all' }}>{uploadedPaths.join('\n')}</div>
            </details>
          )}
        </div>
      )}

      {/* Main terminal rendering surface */}
      <div
        ref={surfaceRef}
        className="ghostty-screen xterm-screen xterm-viewport"
        data-wheel-surface="ghostty"
        onMouseDown={handleMouseDown}
        onMouseMove={handleMouseMove}
        onMouseUp={handleMouseUp}
        onContextMenu={event => {
          if (engineRef.current?.isMouseTracking() && !(IS_MAC ? event.altKey : event.shiftKey)) {
            event.preventDefault();
            return;
          }
          event.preventDefault();
          const rect = rootRef.current?.getBoundingClientRect();
          setContextMenu({
            x: rect ? event.clientX - rect.left : event.clientX,
            y: rect ? event.clientY - rect.top : event.clientY,
          });
        }}
        style={{
          position: 'relative',
          width: '100%',
          height: '100%',
          boxSizing: 'border-box',
          cursor: cursorStyleCss,
          opacity: state === 'connected' ? 1 : 0.45,
        }}
      >
        <canvas
          ref={canvasRef}
          style={{
            display: 'block',
            width: '100%',
            height: '100%',
          }}
        />
        {/* Accessible plain-text mirror of visible terminal rows for screen readers and DOM inspection */}
        <div
          ref={a11yRowsRef}
          className="ghostty-a11y-rows xterm-rows"
          aria-live="off"
          style={{
            position: 'absolute',
            inset: 0,
            overflow: 'hidden',
            fontFamily: normalizeTerminalFontFamily(fontFamily),
            fontSize,
            color: 'transparent',
            pointerEvents: 'none',
            userSelect: 'none',
          }}
        />
      </div>

      {/* Native-style overlay scrollbar */}
      {hasScrollback && (
        <div
          role="scrollbar"
          aria-orientation="vertical"
          aria-valuenow={scrollbar.offset}
          aria-valuemin={0}
          aria-valuemax={maxOffset}
          onMouseDown={handleScrollbarMouseDown}
          style={{
            position: 'absolute',
            top: 2,
            right: 2,
            bottom: 2,
            width: SCROLLBAR_WIDTH,
            zIndex: 8,
            cursor: 'pointer',
          }}
        >
          <div
            style={{
              position: 'absolute',
              left: 1,
              right: 1,
              top: `${thumbTopPct}%`,
              height: `${thumbHeightPct}%`,
              minHeight: 18,
              borderRadius: 4,
              background: 'rgba(150, 150, 210, 0.35)',
            }}
          />
        </div>
      )}

      {/* Right-click native context menu */}
      {contextMenu && (
        <div
          role="menu"
          onMouseDown={e => e.stopPropagation()}
          style={{
            position: 'absolute',
            left: Math.max(4, Math.min(contextMenu.x, (rootRef.current?.clientWidth ?? 200) - 150)),
            top: Math.max(4, Math.min(contextMenu.y, (rootRef.current?.clientHeight ?? 200) - 130)),
            zIndex: 30,
            background: '#1c1c36',
            border: '1px solid #3c3c6e',
            borderRadius: 6,
            padding: 4,
            minWidth: 140,
            boxShadow: '0 6px 18px rgba(0,0,0,0.45)',
            display: 'flex',
            flexDirection: 'column',
            gap: 2,
          }}
        >
          <button
            role="menuitem"
            style={menuBtnStyle}
            onClick={() => { setContextMenu(null); copySelectionNow(); }}
          >
            Copy
          </button>
          <button
            role="menuitem"
            style={menuBtnStyle}
            onClick={() => { setContextMenu(null); void pasteDesktopRef.current(); }}
          >
            Paste
          </button>
          <button
            role="menuitem"
            style={menuBtnStyle}
            onClick={() => {
              setContextMenu(null);
              engineRef.current?.selectAll();
              scheduleRender(true);
            }}
          >
            Select All
          </button>
          <button
            role="menuitem"
            style={menuBtnStyle}
            onClick={() => {
              setContextMenu(null);
              setShowSearch(true);
              requestAnimationFrame(() => searchInputRef.current?.focus());
            }}
          >
            Find…
          </button>
        </div>
      )}

      {/* Native Ghostty scrollback search overlay */}
      {showSearch && (
        <div
          role="search"
          aria-label="Terminal scrollback"
          style={{
            position: 'absolute',
            top: 4,
            right: hasScrollback ? SCROLLBAR_WIDTH + 6 : 6,
            maxWidth: 'calc(100% - 16px)',
            display: 'flex',
            gap: 4,
            zIndex: 15,
            background: '#14142b',
            padding: 4,
            borderRadius: 4,
            border: '1px solid #3a3a6a',
          }}
        >
          <input
            ref={searchInputRef}
            aria-label="Search terminal scrollback"
            value={searchQuery}
            onChange={e => runSearch(e.target.value)}
            onKeyDown={e => {
              if (e.key === 'Enter') { e.preventDefault(); findMatch(e.shiftKey ? 'previous' : 'next'); }
              if (e.key === 'Escape') { e.preventDefault(); closeSearch(); }
              e.stopPropagation();
            }}
            placeholder="Search..."
            style={{
              background: '#0d0d1a',
              border: '1px solid #7c6af7',
              borderRadius: 3,
              color: '#e0e0e0',
              fontSize: 12,
              padding: '3px 8px',
              outline: 'none',
              width: 180,
              minWidth: 0,
            }}
          />
          {searchQuery && (
            <span style={{ color: searchCount > 0 ? '#888' : '#ff5555', fontSize: 11, alignSelf: 'center', whiteSpace: 'nowrap' }}>
              {searchCount > 0 ? `${searchIndex + 1}/${searchCount}` : 'No results'}
            </span>
          )}
          <button aria-label="Previous match" disabled={!searchQuery} onClick={() => findMatch('previous')} style={searchBtnStyle} title="Previous (Shift+Enter)">{'\u25b2'}</button>
          <button aria-label="Next match" disabled={!searchQuery} onClick={() => findMatch('next')} style={searchBtnStyle} title="Next (Enter)">{'\u25bc'}</button>
          <button aria-label="Close terminal search" onClick={closeSearch} style={{ ...searchBtnStyle, color: '#ff8888' }} title="Close (Escape)">{'\u2715'}</button>
        </div>
      )}

      {transcriptEnabled && (
        <div
          role="status"
          aria-label="Session transcript logging active"
          title="Session transcript logging active (use Log in the toolbar to pause)"
          style={{
            position: 'absolute',
            right: 12,
            bottom: 6,
            zIndex: 9,
            color: '#ff6666',
            background: 'rgba(13,13,26,0.8)',
            borderRadius: 3,
            padding: '2px 5px',
            fontSize: 10,
            fontWeight: 700,
            pointerEvents: 'none',
          }}
        >
          REC
        </div>
      )}

      {showOverlay && (
        <div
          style={{
            position: 'absolute',
            inset: 0,
            background: overlayColor,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            color: '#aaa',
            fontSize: 13,
            pointerEvents: 'none',
          }}
        >
          {state === 'connecting' && 'Connecting...'}
          {state === 'disconnected' && 'Disconnected'}
          {state === 'error' && 'Connection error'}
        </div>
      )}
    </div>
  );
});

const menuBtnStyle: React.CSSProperties = {
  background: 'transparent',
  border: 'none',
  color: '#e0e0f0',
  fontSize: 12,
  textAlign: 'left',
  padding: '5px 10px',
  borderRadius: 4,
  cursor: 'pointer',
};

const searchBtnStyle: React.CSSProperties = {
  background: '#1a1a3a',
  border: '1px solid #333',
  borderRadius: 3,
  color: '#aaa',
  fontSize: 11,
  cursor: 'pointer',
  padding: '2px 6px',
};
