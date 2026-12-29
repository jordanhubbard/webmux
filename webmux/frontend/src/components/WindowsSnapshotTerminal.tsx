import { copyDesktopText, clipboardFiles, installTerminalPaste, MAX_TERMINAL_FILE_BYTES, MAX_TERMINAL_PASTE_BYTES, quoteTerminalPath, terminalKeyHandler } from '../utils/terminalClipboard';
import { api } from '../utils/api';
import { useEffect, useLayoutEffect, useRef, useState, useCallback, useImperativeHandle, forwardRef } from 'react';
import { Terminal as XTerm } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { SearchAddon } from '@xterm/addon-search';
import '@xterm/xterm/css/xterm.css';
import type { WebSocketMessage } from '../types';
import { useWebSocket } from '../hooks/useWebSocket';
import { useInputBroadcast } from '../contexts/InputBroadcastContext';
import { installTerminalQuerySuppressors, isTerminalLocalInput, shouldSuppressTerminalInput } from '../utils/terminalInput';
import { TERMINAL_FONTS_LOADED_EVENT, loadTerminalFontFamily, normalizeTerminalFontFamily } from '../utils/terminalFont';
import { installTerminalSnapshotProfile, XTERM_UNDERLINE_SNAPSHOT_PROFILE, isTerminalSnapshotProfile, type TerminalSnapshotProfile } from '../utils/terminalSnapshotProfile';
import { retainActiveTerminalHyperlink } from '../utils/terminalHyperlinks';
import { installAlternateScrollback, scrollTerminalPages } from '../utils/terminalScroll';
import { installTerminalSelection } from '../utils/terminalSelection';

import { DEFAULT_TERMINAL_THEME, type RendererHandoff, type TerminalHandle, type TerminalProps } from '../terminal/GhosttyTerminal';

const SEARCH_OPTIONS = { caseSensitive: false, decorations: { matchOverviewRuler: '#7c6af7', activeMatchColorOverviewRuler: '#50fa7b', matchBackground: '#7c6af733', activeMatchBackground: '#50fa7b55' } };

export const WindowsSnapshotTerminal = forwardRef<TerminalHandle, TerminalProps & { consumeHandoff?: () => RendererHandoff }>(function WindowsSnapshotTerminal({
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
  consumeHandoff,
}: TerminalProps & { consumeHandoff?: () => RendererHandoff }, ref) {
  const onInitialViewRef = useRef(onInitialView); onInitialViewRef.current = onInitialView;
  const consumeHandoffRef = useRef(consumeHandoff); consumeHandoffRef.current = consumeHandoff;
  const stateRef = useRef(state); stateRef.current = state;
  const onTransportChangeRef = useRef(onTransportChange); onTransportChangeRef.current = onTransportChange;
  const localPasteRef = useRef(false);
  const clipboardGenerationRef = useRef(0);
  const onOpenLinkRef = useRef(onOpenLink);
  onOpenLinkRef.current = onOpenLink;
  const containerRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<XTerm | null>(null);
  const remoteSizeRef = useRef<{ cols: number; rows: number } | null>(null);
  const localSizeRef = useRef<{ cols: number; rows: number } | null>(null);
  const fitAddonRef = useRef<FitAddon | null>(null);
  const fitToContainer = useCallback(() => {
    const term = termRef.current;
    const size = fitAddonRef.current?.proposeDimensions();
    if (!term || !size) return;
    const cols = Math.max(2, Math.min(500, size.cols));
    const rows = Math.max(1, Math.min(200, size.rows));
    const previous = localSizeRef.current;
    localSizeRef.current = { cols, rows };
    if (!remoteSizeRef.current) term.resize(cols, rows);
    if (previous?.cols !== cols || previous?.rows !== rows) {
      wsHandleRef.current?.send({ type: 'resize', cols, rows });
    }
  }, []);
  const searchAddonRef = useRef<SearchAddon | null>(null);
  const wsHandleRef = useRef<ReturnType<typeof useWebSocket> | null>(null);
  const snapshotProfileRef = useRef<TerminalSnapshotProfile | null>(null);
  const [renderer, setRenderer] = useState<{ ready: boolean; profile?: string }>({ ready: false });
  const userScrolledRef = useRef(false);
  const autoScrollRef = useRef(autoScroll);
  const [inputError, setInputError] = useState('');
  const [showSearch, setShowSearch] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [searchIndex, setSearchIndex] = useState(-1);
  const [searchCount, setSearchCount] = useState(0);
  const [transcriptEnabled, setTranscriptEnabled] = useState(false);
  const searchInputRef = useRef<HTMLInputElement>(null);

  const { registerSend, unregisterSend, routeInput, setFocusedSessionId, broadcastMode, focusedSessionId } = useInputBroadcast();

  const [uploadNotice, setUploadNotice] = useState('');
  const [uploadedPaths, setUploadedPaths] = useState<string[]>([]);
  const uploadingRef = useRef(false);
  const uploadAbortRef = useRef<AbortController | null>(null);
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; uploadAbortRef.current?.abort(); };
  }, [sessionId]);
  const pasteLocalInput = (data: string) => {
    if (stateRef.current !== 'connected' || !termRef.current) throw new Error('File delivered, but the terminal disconnected. Reconnect and paste the displayed path.');
    localPasteRef.current = true;
    try { termRef.current.paste(data); } finally { localPasteRef.current = false; }
  };
  const transferFiles = async (files: File[]) => {
    if (!files.length) return;
    if (sessionId.startsWith('@')) { setInputError('File transfer is available in the owning server’s focused workspace.'); return; }
    if (uploadingRef.current) { setInputError('A file transfer is already running. Wait for it to finish, then retry.'); return; }
    if (stateRef.current !== 'connected') { setInputError('Reconnect the terminal before transferring files.'); return; }
    if (files.length > 16) { setInputError('Drop or paste at most 16 files at a time.'); return; }
    if (files.some(file => file.size > MAX_TERMINAL_FILE_BYTES)) { setInputError('Each file must be at most 10 MiB.'); return; }
    uploadingRef.current = true;
    const controller = new AbortController(); uploadAbortRef.current = controller;
    setInputError(''); setUploadedPaths([]);
    try {
      for (const [index, file] of files.entries()) {
        if (!mountedRef.current) break;
        setUploadNotice(`Transferring ${index + 1}/${files.length}: ${file.name || 'clipboard image'}…`);
        const result = await api.uploadTerminalFile(sessionId, file, controller.signal);
        if (!mountedRef.current) break;
        setUploadedPaths(previous => [...previous, result.path]);
        pasteLocalInput(quoteTerminalPath(result.path) + ' ');
        termRef.current?.focus();
        setUploadNotice(`Delivered ${index + 1}/${files.length} to this terminal’s host.`);
      }
    } catch (err) {
      if (mountedRef.current) { setUploadNotice(''); setInputError(err instanceof Error ? err.message : String(err)); }
    } finally { uploadingRef.current = false; }
  };
  const transferRef = useRef(transferFiles); transferRef.current = transferFiles;

  const pasteFromDesktop = async () => {
    if (stateRef.current !== 'connected') { setInputError('Reconnect the terminal before pasting.'); return; }
    try {
      if (navigator.clipboard?.read) {
        const items = await navigator.clipboard.read();
        const files: File[] = [];
        let text = '';
        for (const item of items) {
          const imageType = item.types.find(type => type.startsWith('image/'));
          if (imageType) {
            const blob = await item.getType(imageType);
            files.push(new File([blob], `clipboard-${Date.now()}.${imageType === 'image/jpeg' ? 'jpg' : imageType.split('/')[1]}`, { type: imageType }));
          } else if (item.types.includes('text/plain')) text += await (await item.getType('text/plain')).text();
        }
        if (files.length) await transferRef.current(files);
        else {
          if (new TextEncoder().encode(text).length > 128 * 1024) throw new Error('Paste at most 128 KiB of text at a time.');
          termRef.current?.paste(text);
        }
      } else if (navigator.clipboard?.readText) {
        const text = await navigator.clipboard.readText();
        if (new TextEncoder().encode(text).length > 128 * 1024) throw new Error('Paste at most 128 KiB of text at a time.');
        termRef.current?.paste(text);
      } else throw new Error('Clipboard API unavailable');
    } catch {
      setInputError('Browser clipboard access is unavailable or denied. Focus this terminal and use Cmd+V (Mac) or Ctrl+V / Ctrl+Shift+V to paste text or images directly.');
    }
    termRef.current?.focus();
  };
  const pasteDesktopRef = useRef(pasteFromDesktop); pasteDesktopRef.current = pasteFromDesktop;

  useImperativeHandle(ref, () => ({
    acknowledgeBrowser: (id: string) => { wsHandleRef.current?.send({ type: 'browser_ack', data: id }); },
    scrollToBottom: () => {
      userScrolledRef.current = false;
      termRef.current?.scrollToBottom();
    },
    scrollPages: (delta: number) => {
      if (termRef.current) {
        scrollTerminalPages(termRef.current, delta, userScrolledRef,
          (data) => wsHandleRef.current?.send({ type: 'input', data }));
      }
    },
    isAtBottom: () => !userScrolledRef.current,
    sendInput: (data: string) => {
      wsHandleRef.current?.send({ type: 'input', data });
    },
    pasteInput: pasteLocalInput,
    uploadFiles: files => { void transferRef.current(files); },
    focus: () => {
      termRef.current?.focus();
    },
    copySelection: () => {
      const text = termRef.current?.getSelection() ?? '';
      if (!text) { setInputError('Select terminal text first. In mouse-enabled apps, hold Option on Mac or Shift elsewhere while selecting.'); return; }
      void copyDesktopText(text).then(copied => {
        if (!copied) setInputError('The browser blocked clipboard access. Use HTTPS or localhost and allow clipboard access for this site.');
        termRef.current?.focus();
      });
    },
    pasteFromDesktop: () => { void pasteDesktopRef.current(); },
    openSearch: () => {
      setFocusedSessionId(sessionId);
      onFocusGainedRef.current();
      setShowSearch(true);
      searchInputRef.current?.focus();
    },
    toggleTranscript: () => {
      wsHandleRef.current?.send({ type: 'transcript_toggle' });
      termRef.current?.focus();
    },
  }));

  useEffect(() => {
    if (showSearch) searchInputRef.current?.focus();
  }, [showSearch]);

  useEffect(() => {
    onTranscriptChange?.(transcriptEnabled);
  }, [onTranscriptChange, transcriptEnabled]);

  useEffect(() => { autoScrollRef.current = autoScroll; }, [autoScroll]);

  // Keep latest callbacks in refs so xterm/WS handlers never capture stale closures.
  const onStateChangeRef = useRef(onStateChange);
  const onViewerUpdateRef = useRef(onViewerUpdate);
  const onFocusGainedRef = useRef(onFocusGained);
  const onBellRef = useRef(onBell);
  const onProgramStatusRef = useRef(onProgramStatus);
  useEffect(() => { onProgramStatusRef.current = onProgramStatus; }, [onProgramStatus]);
  const onRecoveryStatusRef = useRef(onRecoveryStatus);
  useEffect(() => { onRecoveryStatusRef.current = onRecoveryStatus; }, [onRecoveryStatus]);
  useEffect(() => { onStateChangeRef.current = onStateChange; }, [onStateChange]);
  useEffect(() => { onViewerUpdateRef.current = onViewerUpdate; }, [onViewerUpdate]);
  useEffect(() => { onFocusGainedRef.current = onFocusGained; }, [onFocusGained]);
  useEffect(() => { onBellRef.current = onBell; }, [onBell]);

  // routeInput is a stable callback (useCallback with [] deps) that reads
  // broadcastMode from a ref internally — use it directly without a wrapper ref.
  const routeInputRef = useRef(routeInput);

  const handleMessage = useCallback((msg: WebSocketMessage) => {
    switch (msg.type) {
      case 'clipboard': {
        const text = msg.data ?? '';
        void copyDesktopText(text).then(copied => {
          if (!copied) setInputError('The browser blocked clipboard access. Use HTTPS or localhost and allow clipboard access for this site.');
        });
        break;
      }
      case 'clipboard_read': {
        if (!msg.request_id || !document.hasFocus() || document.activeElement !== termRef.current?.textarea) break;
        if (!navigator.clipboard?.readText) {
          setInputError('Clipboard access requires HTTPS or localhost and browser support.'); break;
        }
        const socket = wsHandleRef.current;
        const textarea = termRef.current?.textarea;
        const generation = clipboardGenerationRef.current;
        void navigator.clipboard.readText().then(text => {
          if (clipboardGenerationRef.current !== generation || wsHandleRef.current?.send !== socket?.send || !document.hasFocus() || document.activeElement !== textarea) return;
          if (new TextEncoder().encode(text).length > MAX_TERMINAL_PASTE_BYTES) {
            setInputError('Clipboard text exceeds the 128 KiB terminal limit.'); return;
          }
          socket?.send({ type: 'clipboard_reply', request_id: msg.request_id, data: text });
        }).catch(() => setInputError('The browser blocked clipboard access. Use HTTPS or localhost and allow clipboard access for this site.'));
        break;
      }
      case 'browser_open':
        if (msg.url && onOpenLinkRef.current) {
          onOpenLinkRef.current(msg.url, msg.request_id);
        }
        break;
      case 'resize':
        if (msg.cols && msg.rows && termRef.current) {
          remoteSizeRef.current = { cols: msg.cols, rows: msg.rows };
          const term = termRef.current;
          // Preserve ordering with xterm's asynchronous ANSI write queue.
          term.write('', () => term.resize(msg.cols!, msg.rows!));
        }
        break;
      case 'output':
        if (msg.data && termRef.current) {
          const shouldScroll = autoScrollRef.current && !userScrolledRef.current;
          if (shouldScroll) {
            termRef.current.write(msg.data, () => {
              termRef.current?.scrollToBottom();
            });
          } else {
            const savedViewport = termRef.current.buffer.active.viewportY;
            termRef.current.write(msg.data, () => {
              termRef.current?.scrollToLine(savedViewport);
            });
          }
        }
        break;
      case 'status':
        if (msg.minimized === true) window.dispatchEvent(new Event('webmux-sessions-changed'));
        if (msg.cols && msg.rows && termRef.current) {
          remoteSizeRef.current = { cols: msg.cols, rows: msg.rows };
          const term = termRef.current;
          term.write('', () => term.resize(msg.cols!, msg.rows!));
        }
        // Queue the reset with output so old asynchronous writes cannot re-enable modes.
        // viewer_id marks an initial snapshot; connected marks a new PTY run.
        if (msg.viewer_id || msg.state === 'connected') {
          if (msg.snapshot_profile && (!isTerminalSnapshotProfile(msg.snapshot_profile) || !snapshotProfileRef.current || !/^[a-f0-9]{32}$/.test(msg.snapshot_token ?? ''))) {
            setInputError('Reload WebMux to restore this terminal; the existing job is still running');
            wsHandleRef.current?.close();
            break;
          }
          snapshotProfileRef.current?.setToken(msg.snapshot_profile ? msg.snapshot_token : undefined, msg.snapshot_profile);
          termRef.current?.write('\x18\x1bc', () => { if (msg.viewer_id) onInitialViewRef.current?.(); });
        }
        if (msg.state === 'connecting' || msg.state === 'connected' || msg.state === 'disconnected' || msg.state === 'error') onStateChangeRef.current(msg.state);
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
        onViewerUpdateRef.current(msg.viewer_count ?? 0, msg.focus_owner);
        break;
      case 'focus':
        onViewerUpdateRef.current(msg.viewer_count ?? 0, msg.focus_owner);
        break;
      case 'program_status':
        onProgramStatusRef.current?.(msg);
        break;
      default:
        break;
    }
  }, []);

  const wsHandle = useWebSocket({
    presentationOperation,
    sessionId,
    enabled: renderer.ready,
    queueInputWhileInitializing: true,
    snapshotProfile: renderer.profile,
    onMessage: handleMessage,
    onSendError: setInputError,
    onOpen: () => {
      onTransportChangeRef.current?.(true);
      // A local fit can precede the connection. Send the requested viewport
      // when the socket opens, including after reconnecting a viewer.
      const term = termRef.current;
      if (term) wsHandleRef.current?.send({ type: 'resize', ...(localSizeRef.current ?? { cols: term.cols, rows: term.rows }) });
      if (!onTransportChangeRef.current) onStateChangeRef.current('connected');
    },
    onClose: () => { onTransportChangeRef.current?.(false); if (!onTransportChangeRef.current) onStateChangeRef.current('disconnected'); },
  });

  useLayoutEffect(() => {
    wsHandleRef.current = wsHandle;
  }, [wsHandle]);

  // Register input before the replacement textarea receives focus.
  useLayoutEffect(() => {
    const sendInput = (data: string) => {
      wsHandleRef.current?.send({ type: 'input', data });
    };
    registerSend(sessionId, sendInput);
    return () => unregisterSend(sessionId);
  }, [sessionId, registerSend, unregisterSend]);

  // Initialize the replacement textarea before the browser dispatches more keys.
  useLayoutEffect(() => {
    if (!containerRef.current) return;

    const normalizedFontFamily = normalizeTerminalFontFamily(fontFamily);
    const openLink = (event: MouseEvent, uri: string) => {
      event.preventDefault();
      if (onOpenLinkRef.current) onOpenLinkRef.current(uri);
      else window.open(uri, '_blank', 'noopener,noreferrer');
    };
    const term = new XTerm({
      theme: { ...DEFAULT_TERMINAL_THEME, ...(theme || {}) },
      fontFamily: normalizedFontFamily,
      fontSize,
      cursorBlink: true,
      macOptionClickForcesSelection: true,
      macOptionIsMeta: /Mac|iPhone|iPad/.test(navigator.platform),
      allowTransparency: false,
      // Search highlighting uses xterm's proposed decoration API.
      allowProposedApi: true,
      scrollback: 5000,
      linkHandler: { activate: openLink },
    });

    const hyperlinkProfile = retainActiveTerminalHyperlink(term);
    const alternateScrollback = installAlternateScrollback(term);
    try {
      const profile = installTerminalSnapshotProfile(term);
      try {
        // Advertise v2 only after its pinned private attribute/cursor layout
        // qualifies. Failed installation leaves no parser hook behind.
        profile.setToken(undefined, XTERM_UNDERLINE_SNAPSHOT_PROFILE);
        snapshotProfileRef.current = profile;
      } catch (error) { profile.dispose(); throw error; }
    }
    catch (error) { console.error(error); snapshotProfileRef.current = null; }
    setRenderer({ ready: true, profile: snapshotProfileRef.current ? XTERM_UNDERLINE_SNAPSHOT_PROFILE : undefined });
    const fitAddon = new FitAddon();
    const webLinksAddon = new WebLinksAddon(openLink);
    const searchAddon = new SearchAddon();
    const terminalQuerySuppressor = installTerminalQuerySuppressors(term);
    term.loadAddon(fitAddon);
    term.loadAddon(webLinksAddon);
    term.loadAddon(searchAddon);
    term.open(containerRef.current);
    fitAddon.fit();
    const handoff = consumeHandoffRef.current?.();
    if (handoff) {
      if (handoff.pendingInput) wsHandleRef.current?.send({ type: 'input', data: handoff.pendingInput });
      if (handoff.restoreFocus) term.focus();
    }

    term.attachCustomKeyEventHandler(event => {
      if (/Mac|iPhone|iPad/.test(navigator.platform) && event.ctrlKey && !event.metaKey && !event.altKey && event.key.toLowerCase() === 'v') {
        if (event.type === 'keydown') { event.preventDefault(); void pasteDesktopRef.current(); }
        return false;
      }
      return terminalKeyHandler(event, term.hasSelection());
    });
    const removePaste = installTerminalPaste(containerRef.current, term, files => {
      void transferRef.current(files);
    }, () => stateRef.current === 'connected', setInputError);
    // xterm reports completed mouse selections on mouseup, retaining the
    // browser user gesture. Empty selections must leave the clipboard intact.
    const removeSelection = installTerminalSelection(term, () => {
      const text = term.getSelection();
      if (!text || !document.hasFocus() || !containerRef.current?.contains(document.activeElement)) return;
      void copyDesktopText(text).then(copied => {
        if (!copied && termRef.current === term) setInputError('The browser blocked automatic copy. Use Cmd+C (Mac) or Ctrl+Shift+C to copy the selection.');
      });
    });
    termRef.current = term;
    fitAddonRef.current = fitAddon;
    searchAddonRef.current = searchAddon;
    void loadTerminalFontFamily(normalizedFontFamily, fontSize).then(() => {
      if (termRef.current !== term) return;
      fitToContainer();
      term.refresh(0, Math.max(0, term.rows - 1));
    });
    searchAddon.onDidChangeResults(({ resultIndex, resultCount }) => {
      setSearchIndex(resultIndex);
      setSearchCount(resultCount);
    });

    // Route input through the broadcast context instead of sending directly
    let localWheelInput = false;
    term.attachCustomWheelEventHandler(() => {
      const mouse = term.modes.mouseTrackingMode;
      // The viewport handles local scrolling. Suppress xterm's synthetic
      // arrow keys when the application has no wheel-reporting protocol.
      if (mouse === 'none' || mouse === 'x10') return false;
      // Set this inside xterm's callback: browser microtask checkpoints can
      // otherwise clear a capture-phase flag before xterm's bubble listener.
      localWheelInput = true;
      queueMicrotask(() => { localWheelInput = false; });
      return true;
    });
    const dataListener = term.onData((data: string) => {
      if (shouldSuppressTerminalInput(data)) return;
      if (localPasteRef.current || localWheelInput || isTerminalLocalInput(data)) wsHandleRef.current?.send({ type: 'input', data });
      else routeInputRef.current(sessionId, data);
    });

    const bellListener = term.onBell(() => {
      onBellRef.current?.();
    });

    const termEl = containerRef.current!;
    let alternateWheelRows = 0;
    const wheelHandler = (e: WheelEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || e.deltaY === 0) return;
      const buffer = term.buffer.active;
      const mouse = term.modes.mouseTrackingMode;
      if (buffer.type === 'alternate' && (mouse === 'none' || mouse === 'x10')) {
        e.preventDefault();
        e.stopPropagation();
        if (buffer.baseY === 0) {
          alternateWheelRows = 0;
          return;
        }
        const height = term.element?.querySelector('.xterm-screen')?.getBoundingClientRect().height ?? 0;
        const rowHeight = Math.max(1, height / term.rows);
        const scale = e.deltaMode === WheelEvent.DOM_DELTA_LINE ? 1 :
          e.deltaMode === WheelEvent.DOM_DELTA_PAGE ? term.rows : 1 / rowHeight;
        alternateWheelRows += e.deltaY * scale;
        const lines = Math.trunc(alternateWheelRows);
        alternateWheelRows -= lines;
        if (lines !== 0) term.scrollLines(lines);
      } else {
        alternateWheelRows = 0;
      }
      if (e.deltaY < 0) {
        userScrolledRef.current = true;
      } else if (e.deltaY > 0) {
        requestAnimationFrame(() => {
          if (term.buffer.active.viewportY >= term.buffer.active.baseY) {
            userScrolledRef.current = false;
          }
        });
      }
    };
    termEl.addEventListener('wheel', wheelHandler, { capture: true, passive: false });

    const el = containerRef.current;
    const focusHandler = () => {
      wsHandleRef.current?.send({ type: 'focus' });
      if (localSizeRef.current) wsHandleRef.current?.send({ type: 'resize', ...localSizeRef.current });
      setFocusedSessionId(sessionId);
      onFocusGainedRef.current();
    };
    // Click to focus this terminal
    const clickHandler = () => {
      focusHandler();
      term.focus();
    };
    el.addEventListener('mousedown', clickHandler);
    el.addEventListener('focusin', focusHandler);
    const cancelClipboardRead = () => { clipboardGenerationRef.current++; };
    el.addEventListener('focusout', cancelClipboardRead);
    window.addEventListener('blur', cancelClipboardRead);

    return () => {
      cancelClipboardRead();
      removePaste();
      removeSelection();
      alternateScrollback.dispose();
      dataListener.dispose();
      bellListener.dispose();
      terminalQuerySuppressor.dispose();
      termEl.removeEventListener('wheel', wheelHandler, true);
      el.removeEventListener('mousedown', clickHandler);
      el.removeEventListener('focusin', focusHandler);
      el.removeEventListener('focusout', cancelClipboardRead);
      window.removeEventListener('blur', cancelClipboardRead);
      snapshotProfileRef.current?.dispose();
      snapshotProfileRef.current = null;
      setRenderer({ ready: false });
      hyperlinkProfile.dispose();
      term.dispose();
      termRef.current = null;
      fitAddonRef.current = null;
      searchAddonRef.current = null;
    };
    // Re-run only when the session changes; all live callbacks are accessed via refs.
  }, [sessionId, setFocusedSessionId]);

  // Update font settings
  useEffect(() => {
    const term = termRef.current;
    if (!term) return;

    const normalizedFontFamily = normalizeTerminalFontFamily(fontFamily);
    let cancelled = false;
    term.options.fontSize = fontSize;
    term.options.fontFamily = normalizedFontFamily;
    fitToContainer();

    void loadTerminalFontFamily(normalizedFontFamily, fontSize).then(() => {
      if (cancelled || termRef.current !== term) return;
      fitToContainer();
      term.refresh(0, Math.max(0, term.rows - 1));
    });

    return () => { cancelled = true; };
  }, [fontFamily, fontSize, fitToContainer]);

  useEffect(() => {
    const refreshFontMetrics = () => {
      const term = termRef.current;
      if (!term) return;
      void loadTerminalFontFamily(fontFamily, fontSize).then(() => {
        if (termRef.current !== term) return;
        fitToContainer();
        term.refresh(0, Math.max(0, term.rows - 1));
      });
    };
    window.addEventListener(TERMINAL_FONTS_LOADED_EVENT, refreshFontMetrics);
    return () => window.removeEventListener(TERMINAL_FONTS_LOADED_EVENT, refreshFontMetrics);
  }, [fontFamily, fontSize, fitToContainer]);

  // Apply theme changes without tearing down the terminal (preserves scrollback).
  useEffect(() => {
    if (termRef.current) {
      termRef.current.options.theme = { ...DEFAULT_TERMINAL_THEME, ...(theme || {}) };
    }
  }, [theme]);

  // When broadcast mode is enabled, re-focus the active terminal so keyboard
  // input flows immediately without requiring the user to click again.
  // (Clicking the TopBar button can cause xterm to lose focus before
  // React's event delegation fires preventDefault.)
  useEffect(() => {
    if (broadcastMode && !showSearch && focusedSessionId === sessionId && termRef.current) {
      termRef.current.focus();
    }
  }, [broadcastMode, focusedSessionId, sessionId, showSearch]);

  // When autoScroll is re-enabled, snap to bottom
  useEffect(() => {
    if (autoScroll && termRef.current) {
      userScrolledRef.current = false;
      termRef.current.scrollToBottom();
    }
  }, [autoScroll]);

  // Refit on container resize (skip if container is hidden/off-screen)
  useEffect(() => {
    const observer = new ResizeObserver(() => {
      if (containerRef.current && containerRef.current.offsetWidth > 0 && containerRef.current.offsetHeight > 0) {
        fitToContainer();
        // Force re-render of buffer after restoring from minimized
        termRef.current?.refresh(0, termRef.current.rows - 1);
      }
    });
    if (containerRef.current) {
      observer.observe(containerRef.current);
    }
    return () => observer.disconnect();
  }, [fitToContainer]);

  const findMatch = (direction: 'next' | 'previous') => {
    if (!searchQuery) return;
    if (direction === 'next') searchAddonRef.current?.findNext(searchQuery, SEARCH_OPTIONS);
    else searchAddonRef.current?.findPrevious(searchQuery, SEARCH_OPTIONS);
  };

  const closeSearch = () => {
    searchAddonRef.current?.clearDecorations();
    setShowSearch(false);
    setSearchQuery('');
    setSearchIndex(-1);
    setSearchCount(0);
    termRef.current?.focus();
  };

  const overlayColor = state === 'disconnected' ? 'rgba(13,13,26,0.85)' :
    state === 'error' ? 'rgba(60,13,13,0.85)' :
    state === 'connecting' ? 'rgba(13,13,26,0.6)' : 'transparent';
  const showOverlay = state !== 'connected';

  return (
    <div style={{ position: 'relative', width: '100%', height: '100%' }}
      onDragOver={event => { if (Array.from(event.dataTransfer.types).includes('Files')) { event.preventDefault(); event.stopPropagation(); event.dataTransfer.dropEffect = 'copy'; } }}
      onDrop={event => { if (Array.from(event.dataTransfer.types).includes('Files')) { event.preventDefault(); event.stopPropagation(); void transferRef.current(clipboardFiles(event.dataTransfer)); } }}>
      {(uploadNotice || inputError || uploadedPaths.length > 0) && <div style={{ position: 'absolute', top: 0, left: 0, zIndex: 20, padding: '6px 10px', background: '#242442', color: '#eee', fontSize: 12, maxWidth: '100%', overflowWrap: 'anywhere' }}>
        <span role={inputError ? 'alert' : 'status'}>{inputError || uploadNotice}</span>{' '}
        <button onClick={() => { setUploadNotice(''); setInputError(''); setUploadedPaths([]); }}>Dismiss</button>
        {uploadedPaths.length > 0 && <details><summary>Delivered file paths</summary><div style={{ whiteSpace: 'pre-wrap', userSelect: 'all' }}>{uploadedPaths.join('\n')}</div></details>}
      </div>}
      <div
        ref={containerRef}
        data-terminal-session={sessionId}
        data-1p-ignore
        style={{
          width: '100%',
          height: '100%',
          opacity: state === 'connected' ? 1 : 0.4,
        }}
      />
      {showSearch && (
        <div role="search" aria-label="Terminal scrollback" style={{ position: 'absolute', top: 4, right: 4, maxWidth: 'calc(100% - 8px)', display: 'flex', gap: 4, zIndex: 10 }}>
          <input
            ref={searchInputRef}
            aria-label="Search terminal scrollback"
            value={searchQuery}
            onChange={e => {
              setSearchQuery(e.target.value);
              if (e.target.value) { searchAddonRef.current?.findNext(e.target.value, SEARCH_OPTIONS); } else { searchAddonRef.current?.clearDecorations(); }
            }}
            onKeyDown={e => {
              if (e.key === 'Enter') { e.preventDefault(); findMatch(e.shiftKey ? 'previous' : 'next'); }
              if (e.key === 'Escape') { e.preventDefault(); closeSearch(); }
              e.stopPropagation();
            }}
            placeholder="Search..."
            style={{ background: '#0d0d1a', border: '1px solid #7c6af7', borderRadius: 3, color: '#e0e0e0', fontSize: 12, padding: '3px 8px', outline: 'none', width: 180, minWidth: 0 }}
          />
          {searchQuery && (
            <span style={{ color: searchCount > 0 ? '#888' : '#ff5555', fontSize: 11, alignSelf: 'center', whiteSpace: 'nowrap' }}>
              {searchCount > 0 ? `${searchIndex + 1}/${searchCount}` : 'No results'}
            </span>
          )}
          <button aria-label="Previous match" disabled={!searchQuery} onClick={() => findMatch('previous')} style={{ background: '#1a1a3a', border: '1px solid #333', borderRadius: 3, color: '#aaa', fontSize: 11, cursor: 'pointer', padding: '2px 6px' }} title="Previous (Shift+Enter)">{'\u25b2'}</button>
          <button aria-label="Next match" disabled={!searchQuery} onClick={() => findMatch('next')} style={{ background: '#1a1a3a', border: '1px solid #333', borderRadius: 3, color: '#aaa', fontSize: 11, cursor: 'pointer', padding: '2px 6px' }} title="Next (Enter)">{'\u25bc'}</button>
          <button aria-label="Close terminal search" onClick={closeSearch} style={{ background: '#1a1a3a', border: '1px solid #333', borderRadius: 3, color: '#ff8888', fontSize: 11, cursor: 'pointer', padding: '2px 6px' }} title="Close (Escape)">{'\u2715'}</button>
        </div>
      )}
      {transcriptEnabled && (
        <div
          role="status"
          aria-label="Session transcript logging active"
          title="Session transcript logging active (use Log in the toolbar to pause)"
          style={{ position: 'absolute', right: 8, bottom: 6, zIndex: 9, color: '#ff6666', background: 'rgba(13,13,26,0.8)', borderRadius: 3, padding: '2px 5px', fontSize: 10, fontWeight: 700, pointerEvents: 'none' }}
        >REC</div>
      )}
      {showOverlay && (
        <div style={{
          position: 'absolute',
          inset: 0,
          background: overlayColor,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          color: '#aaa',
          fontSize: 13,
          pointerEvents: 'none',
        }}>
          {state === 'connecting' && 'Connecting...'}
          {state === 'disconnected' && 'Disconnected'}
          {state === 'error' && 'Connection error'}
        </div>
      )}
    </div>
  );
});
