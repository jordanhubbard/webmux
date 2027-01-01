import { useState, useEffect, useCallback, useMemo, useRef } from 'react';
import { Tile } from './Tile';
import { TilingLayout, TILING_PADDING } from './TilingLayout';
import { SessionNavigator } from './SessionNavigator';
import { WorkspaceOverview, type WorkspaceOverviewTile } from './WorkspaceMinimap';
import { LocalTerminalCloseDialog } from './LocalTerminalCloseDialog';
import { ExternalAttachmentDialog } from './ExternalAttachmentDialog';
import { ConnectionDialog } from './ConnectionDialog';
import { ApiError, api, type ExternalTmuxPreview } from '../utils/api';
import { installGridWheel, panGridWheel } from '../utils/gridWheel';
import { revealSessionPane } from '../utils/revealSession';
import { useElementSize, useTouchLikeViewport } from '../utils/viewport';
import { useInputBroadcast } from '../contexts/InputBroadcastContext';
import { useWorkspacePane } from '../contexts/WorkspacePaneContext';
import { sessionIdentity } from '../utils/sessionIdentity';
import { broadcastRecipientLabels } from '../utils/broadcastProjects';
import type { Session, CreateSessionRequest, NamedTheme, ManagedClient, HostEntry } from '../types';
import { loadSessionThemeOverrides, saveSessionThemeOverrides } from '../utils/themes';
import {
  appendWorkspaceSlot,
  containsSession,
  fillEmptySlot,
  firstEmptySlot,
  vacateSession,
  computeMinTreeSize,
  computeNormalizedRects,
  equalizeSplits,
  findDirectionalNeighbor,
  loadSavedTilingTree,
  moveSessionToZone,
  reconcileTree,
  saveTilingTree,
  setSplitRatio,
  splitRoot,
  splitSession,
  TILING_DIVIDER_SIZE,
  type DropZone,
  type LayoutNode,
  type NavDirection,
  type SplitDirection,
} from '../layout/tilingTree';

interface WorkspaceProps {
  appName?: string;
  canManageHosts?: boolean;
  fontSize: number;
  fontFamily?: string;
  termCols: number;
  termRows: number;
  themes?: NamedTheme[];
  globalTheme?: string | null;
  terminalGridLimit?: {
    maxCols?: number | null;
    maxRows?: number | null;
  };
  globalAutoScroll: boolean;
  globalAutoScrollVersion: number;
  onGlobalAutoScrollChange: (on: boolean) => void;
  globalLock: boolean;
  globalLockVersion: number;
  onGlobalLockChange: (on: boolean) => void;
}

interface PendingSplitRequest {
  targetSessionId?: string;
  direction: SplitDirection;
  atRoot?: boolean;
  slotId?: string;
  index?: number;
}

const CHAR_W_RATIO = 0.602;
const CHAR_H_RATIO = 1.2;
const CHROME_H = 30;
const TILE_PADDING = 24;

function readRememberedSessionId(): string | null {
  try { return sessionStorage.getItem('webmux-focused-session'); }
  catch { return null; }
}

function minPaneDimensions(cols: number, rows: number, fontSize: number) {
  const desiredW = Math.ceil(cols * fontSize * CHAR_W_RATIO) + TILE_PADDING;
  const desiredH = Math.ceil(rows * fontSize * CHAR_H_RATIO) + CHROME_H + TILE_PADDING;
  return {
    w: Math.max(460, Math.min(desiredW, 600)),
    h: Math.max(320, Math.min(desiredH, 420)),
  };
}

function workspaceGeometry(
  tree: LayoutNode | null,
  pane: { w: number; h: number },
  viewport?: { width: number; height: number },
) {
  const minimum = computeMinTreeSize(tree, pane.w, pane.h);
  const width = Math.max(Math.floor(viewport?.width ?? 0) - TILING_PADDING * 2, minimum.width);
  const height = Math.max(Math.floor(viewport?.height ?? 0) - TILING_PADDING * 2, minimum.height);
  let extraWidth = pane.w;
  let extraHeight = pane.h;
  for (const rect of computeNormalizedRects(tree, undefined, undefined, true).values()) {
    extraWidth = Math.max(extraWidth, rect.w * width);
    extraHeight = Math.max(extraHeight, rect.h * height);
  }
  const extension = (current: number, span: number, extra: number, crossExtra: number, crossMinimum: number) => {
    const count = Math.max(1, Math.min(
      Math.round(span / crossExtra),
      Math.floor((span + TILING_DIVIDER_SIZE) / (crossMinimum + TILING_DIVIDER_SIZE)),
    ));
    const slotLength = (span - (count - 1) * TILING_DIVIDER_SIZE) / count;
    return { current, extra, count, slotLength };
  };
  return {
    canvasWidth: width + TILING_PADDING * 2,
    canvasHeight: height + TILING_PADDING * 2,
    horizontal: extension(width, height, extraWidth, extraHeight, pane.h),
    vertical: extension(height, width, extraHeight, extraWidth, pane.w),
  };
}

export function Workspace({
  appName = 'WebMux',
  canManageHosts = true,
  fontSize,
  fontFamily,
  termCols,
  termRows,
  themes = [],
  globalTheme = null,
  globalAutoScroll,
  globalAutoScrollVersion,
  onGlobalAutoScrollChange,
  globalLock,
  globalLockVersion,
  onGlobalLockChange,
}: WorkspaceProps) {
  const [sessions, setSessions] = useState<Session[]>([]);
  const { activePane, setActivePane } = useWorkspacePane();
  const [managedClients, setManagedClients] = useState<ManagedClient[]>([]);
  const [savedHosts, setSavedHosts] = useState<HostEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [operationError, setOperationError] = useState('');

  const [pendingSplit, setPendingSplit] = useState<PendingSplitRequest | null>(null);
  const [localClose, setLocalClose] = useState<Session | null>(null);
  const [externalReview, setExternalReview] = useState<{ session: Session; preview: ExternalTmuxPreview } | null>(null);

  const [themeOverrides, setThemeOverrides] = useState<Map<string, string>>(() => loadSessionThemeOverrides());
  const [autoScrollOverrides, setAutoScrollOverrides] = useState<Map<string, boolean>>(new Map());
  const [lockOverrides, setLockOverrides] = useState<Map<string, boolean>>(new Map());
  const [bellSessions, setBellSessions] = useState<Set<string>>(new Set());
  const [collapsedSessions, setCollapsedSessions] = useState<Set<string>>(new Set());
  const [zoomedSessionId, setZoomedSessionId] = useState<string | null>(null);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [focusRequest, setFocusRequest] = useState<{ id: string; seq: number } | null>(null);
  const [sessionToReveal, setSessionToReveal] = useState<{ id: string; seq: number } | null>(null);

  const [layoutTree, setLayoutTree] = useState<LayoutNode | null>(() => loadSavedTilingTree());

  const sessionRequestRef = useRef(0);
  const pendingRequestedSessionsRef = useRef(new Set<string>());
  const latestRequestedSessionRef = useRef<string | undefined>(undefined);
  const hasSessionInventory = useRef(false);
  const suppressSlotClick = useRef(false);
  const focusSeqRef = useRef(0);
  const sessionsRef = useRef<Session[]>([]);
  const collapsedSessionsRef = useRef<Set<string>>(new Set());
  const layoutTreeRef = useRef<LayoutNode | null>(layoutTree);
  const outerRef = useRef<HTMLDivElement>(null);
  const tileElementRefs = useRef(new Map<string, HTMLDivElement>());
  const outerSize = useElementSize(outerRef, !loading);
  const touchLike = useTouchLikeViewport();
  const minPane = useMemo(() => minPaneDimensions(termCols, termRows, fontSize), [termCols, termRows, fontSize]);
  const appendInExtension = useCallback((tree: LayoutNode | null, direction: SplitDirection, index: number, id: string) => {
    const extension = workspaceGeometry(tree, minPane, outerRef.current?.getBoundingClientRect())[direction];
    return appendWorkspaceSlot(tree, direction, index, extension.count, id, extension);
  }, [minPane]);

  useEffect(() => { sessionsRef.current = sessions; }, [sessions]);
  useEffect(() => { collapsedSessionsRef.current = collapsedSessions; }, [collapsedSessions]);
  useEffect(() => {
    layoutTreeRef.current = layoutTree;
    saveTilingTree(layoutTree);
  }, [layoutTree]);

  const {
    focusedSessionId,
    setFocusedSessionId,
    broadcastMode,
    broadcastScope,
    isBroadcastRecipient,
    setBroadcastRecipients,
    toggleBroadcastExclude,
  } = useInputBroadcast();

  const onBrowserGridWheel = useCallback((event: WheelEvent) => {
    const root = outerRef.current;
    return root ? panGridWheel(root, event) : false;
  }, []);

  useEffect(() => {
    const root = outerRef.current;
    if (root) {
      return installGridWheel(root, () => focusedSessionId && !collapsedSessions.has(focusedSessionId) ? focusedSessionId : null);
    }
  }, [focusedSessionId, collapsedSessions, loading]);

  const refreshManagedClients = useCallback(() => {
    void Promise.all([api.getClients(), api.getHosts()])
      .then(([clients, hosts]) => {
        setManagedClients(clients);
        setSavedHosts(hosts);
      })
      .catch(() => {});
  }, []);

  useEffect(() => {
    if (!canManageHosts) return;
    refreshManagedClients();
    const timer = window.setInterval(refreshManagedClients, 10000);
    return () => window.clearInterval(timer);
  }, [canManageHosts, refreshManagedClients]);

  const handleSessionStateChange = useCallback((id: string, state: Session['state']) => {
    setSessions(previous =>
      previous.some(session => session.id === id && session.state !== state)
        ? previous.map(session => (session.id === id ? { ...session, state } : session))
        : previous,
    );
  }, []);

  useEffect(() => () => { document.title = appName; }, [appName]);

  useEffect(() => {
    if (activePane !== 'terminals') return;
    const session = sessions.find(value => value.id === focusedSessionId) || sessions[0];
    if (!session) { document.title = appName; return; }
    const identity = sessionIdentity(session);
    document.title = `${identity.project ? identity.label : `Project not set / ${identity.name}`} · ${identity.host} — ${appName}`;
    if (focusedSessionId === session.id) {
      try { sessionStorage.setItem('webmux-focused-session', session.id); } catch { /* Live focus does not require storage. */ }
    }
  }, [activePane, appName, focusedSessionId, sessions]);

  const viewportAspect = () => {
    const el = outerRef.current;
    if (!el || el.clientHeight <= 0) return 16 / 9;
    return el.clientWidth / el.clientHeight;
  };

  // The empty startup state is not an authoritative inventory.
  useEffect(() => {
    if (!hasSessionInventory.current) return;
    const visibleIds = sessions.filter(s => !collapsedSessions.has(s.id)).map(s => s.id);
    setLayoutTree(prev => reconcileTree(prev, visibleIds, viewportAspect(), focusedSessionId));
    setZoomedSessionId(prev => (prev && visibleIds.includes(prev) ? prev : null));
  }, [sessions, collapsedSessions, focusedSessionId]);

  const loadSessions = useCallback(
    (requestedSessionId?: string) => {
      const remembered = readRememberedSessionId();
      if (requestedSessionId) {
        pendingRequestedSessionsRef.current.add(requestedSessionId);
        latestRequestedSessionRef.current = requestedSessionId;
      } else if (!hasSessionInventory.current && !latestRequestedSessionRef.current && remembered) {
        // A toolbar click can mount the local workspace after its live event.
        pendingRequestedSessionsRef.current.add(remembered);
        latestRequestedSessionRef.current = remembered;
      }
      const request = ++sessionRequestRef.current;
      api
        .getSessions()
        .then(loaded => {
          if (request !== sessionRequestRef.current) return;
          hasSessionInventory.current = true;
          setSessions(loaded);
          setCollapsedSessions(new Set(loaded.filter(s => s.minimized).map(s => s.id)));
          // A newer inventory supersedes the old reply, not its placement requests.
          const requestedIds = [...pendingRequestedSessionsRef.current];
          const targetId = requestedIds.length ? latestRequestedSessionRef.current
            : requestedSessionId || readRememberedSessionId();
          const target = loaded.find(session => session.id === targetId);
          const observed = requestedIds.flatMap(id => loaded.find(session => session.id === id) ?? []);
          const placements = observed.length ? observed : target ? [target] : [];
          setLayoutTree(previous => placements.reduce((tree, session) => {
            if (session.minimized || containsSession(tree, session.id)) return tree;
            const empty = firstEmptySlot(tree);
            if (tree && empty) return fillEmptySlot(tree, empty, session.id);
            return appendInExtension(tree, 'vertical', 0, session.id);
          }, previous));
          for (const session of observed) pendingRequestedSessionsRef.current.delete(session.id);
          if (target) {
            setFocusedSessionId(target.id);
            if (!target.minimized) {
              if (requestedSessionId || requestedIds.length) {
                setZoomedSessionId(previous => previous === target.id ? previous : null);
              }
              const seq = ++focusSeqRef.current;
              setFocusRequest({ id: target.id, seq });
              setSessionToReveal({ id: target.id, seq });
            }
          }
        })
        .catch(err => {
          if (request === sessionRequestRef.current) {
            setOperationError(`Could not load sessions: ${String(err)}`);
          }
        })
        .finally(() => {
          if (request === sessionRequestRef.current) setLoading(false);
        });
    },
    [appendInExtension, setFocusedSessionId],
  );

  useEffect(() => { loadSessions(); }, [loadSessions]);

  useEffect(() => {
    const reload = (event: Event) => {
      const requested = (event as CustomEvent<{ sessionId?: string }>).detail?.sessionId;
      loadSessions(typeof requested === 'string' ? requested : undefined);
    };
    window.addEventListener('webmux-sessions-changed', reload);
    return () => window.removeEventListener('webmux-sessions-changed', reload);
  }, [loadSessions]);

  // Smoothly scroll off-screen panes into the 2D virtual viewport when revealed
  useEffect(() => {
    if (!sessionToReveal) return;
    const outer = outerRef.current;
    const tileElement = tileElementRefs.current.get(sessionToReveal.id);
    if (!outer || !tileElement) return;
    const frame = requestAnimationFrame(() => {
      if (outer.clientWidth === 0 || outer.clientHeight === 0) return;
      revealSessionPane(outer, tileElement);
      setSessionToReveal(null);
    });
    return () => cancelAnimationFrame(frame);
  }, [sessionToReveal, sessions, layoutTree, outerSize.width, outerSize.height]);

  // Keyboard tiling shortcuts: Alt+Shift+Arrow to move focus between panes
  useEffect(() => {
    if (activePane !== 'terminals') return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (!event.altKey || !event.shiftKey || event.ctrlKey || event.metaKey) return;
      const map: Record<string, NavDirection> = {
        ArrowLeft: 'left',
        ArrowRight: 'right',
        ArrowUp: 'up',
        ArrowDown: 'down',
      };
      const dir = map[event.key];
      if (!dir || !focusedSessionId) return;
      const neighbor = findDirectionalNeighbor(layoutTreeRef.current, focusedSessionId, dir);
      if (!neighbor) return;
      event.preventDefault();
      event.stopPropagation();
      setZoomedSessionId(null);
      setFocusedSessionId(neighbor);
      const seq = ++focusSeqRef.current;
      setFocusRequest({ id: neighbor, seq });
      setSessionToReveal({ id: neighbor, seq });
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [activePane, focusedSessionId, setFocusedSessionId]);

  // Cancel pane drag on global mouseup / escape / blur
  useEffect(() => {
    if (!draggingId) return;
    const end = () => setDraggingId(null);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setDraggingId(null);
      }
    };
    window.addEventListener('mouseup', end);
    window.addEventListener('blur', end);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mouseup', end);
      window.removeEventListener('blur', end);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [draggingId]);

  const handleAddSession = useCallback(
    async (req: CreateSessionRequest) => {
      const session = await api.createSession(req);
      const splitReq = pendingSplit;
      setSessions(prev => [...prev, session]);
      if (splitReq?.slotId) {
        setLayoutTree(prev => prev ? fillEmptySlot(prev, splitReq.slotId!, session.id) : splitRoot(null, 'horizontal', session.id));
      } else if (splitReq?.atRoot) {
        setLayoutTree(prev => appendInExtension(prev, splitReq.direction, splitReq.index ?? 0, session.id));
      } else if (splitReq?.targetSessionId) {
        setLayoutTree(prev => splitSession(prev, splitReq.targetSessionId!, splitReq.direction, session.id, 'after', 0.5));
      }
      setPendingSplit(null);
      setZoomedSessionId(null);
      setFocusedSessionId(session.id);
      const seq = ++focusSeqRef.current;
      setFocusRequest({ id: session.id, seq });
      setSessionToReveal({ id: session.id, seq });
    },
    [appendInExtension, pendingSplit, setFocusedSessionId],
  );

  const handleToggleCollapse = useCallback((sessionId: string, nextMinimized?: boolean) => {
    const minimized = nextMinimized ?? !collapsedSessionsRef.current.has(sessionId);
    void api
      .setMinimized(sessionId, minimized)
      .then(() => {
        setCollapsedSessions(previous => {
          const next = new Set(previous);
          if (minimized) next.add(sessionId);
          else next.delete(sessionId);
          return next;
        });
        setSessions(previous => previous.map(session => (session.id === sessionId ? { ...session, minimized } : session)));
      })
      .catch(err => setOperationError(`Could not change session visibility: ${String(err)}`));
  }, []);

  const handleClose = useCallback(
    (id: string) => {
      const value = sessions.find(session => session.id === id);
      if (value?.local_lifecycle?.contract === 'webmux-local-provider-lifecycle/v1') {
        setLocalClose(value);
        return;
      }
      api
        .deleteSession(id, true)
        .then(() => api.getSessions())
        .then(setSessions)
        .catch(err => {
          const code = err instanceof ApiError && err.status === 409
            ? (err.body as { code?: string } | null)?.code
            : undefined;
          if (code === 'session-recovery-waiting' || code === 'session-window-keeps-terminal') {
            handleToggleCollapse(id, true);
          } else {
            setOperationError(`Could not delete session: ${String(err)}`);
          }
        });
    },
    [handleToggleCollapse, sessions],
  );

  const handleReconnect = useCallback(
    (id: string) => {
      const value = sessions.find(session => session.id === id);
      if (value?.external_attachment) {
        api
          .getExternalAttachment(id)
          .then(async preview => {
            if (preview.status !== 'approved') {
              setExternalReview({ session: value, preview });
              return;
            }
            const updated = await api.reconnectSession(id);
            setSessions(prev => prev.map(session => (session.id === id ? updated : session)));
          })
          .catch(err => setOperationError(`Could not reconnect: ${String(err)}`));
        return;
      }
      api
        .reconnectSession(id)
        .then(updated => {
          setSessions(prev => prev.map(s => (s.id === id ? updated : s)));
        })
        .catch(err => setOperationError(`Could not reconnect: ${String(err)}`));
    },
    [sessions],
  );

  const handleRename = useCallback((id: string, title: string) => {
    setSessions(prev => prev.map(s => (s.id === id ? { ...s, title } : s)));
    api.renameSession(id, title).catch(err => {
      setOperationError(`Could not rename: ${String(err)}`);
      api.getSessions().then(setSessions).catch(err2 => setOperationError(String(err2)));
    });
  }, []);

  const handleThemeChange = useCallback((id: string, theme: string | null) => {
    setThemeOverrides(prev => {
      const next = new Map(prev);
      if (theme) next.set(id, theme);
      else next.delete(id);
      saveSessionThemeOverrides(next);
      return next;
    });
  }, []);

  // Auto-scroll overrides
  useEffect(() => { setAutoScrollOverrides(new Map()); }, [globalAutoScrollVersion]);

  const handleAutoScrollToggle = useCallback(
    (sessionId: string) => {
      setAutoScrollOverrides(prev => {
        const next = new Map(prev);
        for (const s of sessionsRef.current) {
          if (!next.has(s.id)) next.set(s.id, globalAutoScroll);
        }
        next.set(sessionId, !next.get(sessionId));
        return next;
      });
    },
    [globalAutoScroll],
  );

  useEffect(() => {
    if (sessions.length === 0 || autoScrollOverrides.size === 0) return;
    const allOn = sessions.every(s => (autoScrollOverrides.get(s.id) ?? globalAutoScroll) === true);
    const anyOff = sessions.some(s => (autoScrollOverrides.get(s.id) ?? globalAutoScroll) === false);
    if (globalAutoScroll && anyOff) onGlobalAutoScrollChange(false);
    else if (!globalAutoScroll && allOn) onGlobalAutoScrollChange(true);
  }, [autoScrollOverrides, sessions, globalAutoScroll, onGlobalAutoScrollChange]);

  // Lock overrides
  useEffect(() => { setLockOverrides(new Map()); }, [globalLockVersion]);

  const handleLockToggle = useCallback(
    (sessionId: string) => {
      setLockOverrides(prev => {
        const next = new Map(prev);
        for (const s of sessionsRef.current) {
          if (!next.has(s.id)) next.set(s.id, globalLock);
        }
        next.set(sessionId, !next.get(sessionId));
        return next;
      });
    },
    [globalLock],
  );

  useEffect(() => {
    if (sessions.length === 0 || lockOverrides.size === 0) return;
    const allLocked = sessions.every(s => (lockOverrides.get(s.id) ?? globalLock) === true);
    const anyUnlocked = sessions.some(s => (lockOverrides.get(s.id) ?? globalLock) === false);
    if (globalLock && anyUnlocked) onGlobalLockChange(false);
    else if (!globalLock && allLocked) onGlobalLockChange(true);
  }, [lockOverrides, sessions, globalLock, onGlobalLockChange]);

  const handleBell = useCallback((sessionId: string) => {
    setBellSessions(prev => {
      const next = new Set(prev);
      next.add(sessionId);
      return next;
    });
  }, []);

  const handleRevealSession = useCallback(
    (sessionId: string) => {
      const reveal = () => {
        setCollapsedSessions(previous => {
          const next = new Set(previous);
          next.delete(sessionId);
          return next;
        });
        setSessions(previous => previous.map(session => (session.id === sessionId ? { ...session, minimized: false } : session)));
        setActivePane('terminals');
        setBellSessions(previous => {
          const next = new Set(previous);
          next.delete(sessionId);
          return next;
        });
        if (zoomedSessionId && zoomedSessionId !== sessionId) {
          setZoomedSessionId(sessionId);
        }
        setFocusedSessionId(sessionId);
        const seq = ++focusSeqRef.current;
        setFocusRequest({ id: sessionId, seq });
        setSessionToReveal({ id: sessionId, seq });
      };
      if (collapsedSessions.has(sessionId)) {
        void api
          .setMinimized(sessionId, false)
          .then(reveal)
          .catch(err => setOperationError(`Could not restore session: ${String(err)}`));
      } else {
        reveal();
      }
    },
    [collapsedSessions, setActivePane, setFocusedSessionId, zoomedSessionId],
  );

  const handleResizeSplit = useCallback((splitId: string, ratio: number) => {
    setLayoutTree(prev => setSplitRatio(prev, splitId, ratio));
  }, []);

  const handleDropPane = useCallback((sourceId: string, targetId: string, zone: DropZone) => {
    setDraggingId(null);
    suppressSlotClick.current = true;
    window.setTimeout(() => { suppressSlotClick.current = false; }, 0);
    setLayoutTree(prev => {
      if (!prev) return prev;
      if (!containsSession(prev, targetId)) return fillEmptySlot(vacateSession(prev, sourceId), targetId, sourceId);
      return moveSessionToZone(prev, sourceId, targetId, zone);
    });
  }, []);

  const handleTitleMouseDown = useCallback((sessionId: string, e: React.MouseEvent) => {
    if (e.button !== 0) return;
    e.preventDefault();
    setDraggingId(sessionId);
  }, []);

  const handleEqualize = useCallback(() => {
    setLayoutTree(prev => equalizeSplits(prev));
  }, []);

  const handleToggleZoom = useCallback(
    (id: string) => {
      setZoomedSessionId(prev => (prev === id ? null : id));
      setFocusedSessionId(id);
      setFocusRequest({ id, seq: ++focusSeqRef.current });
    },
    [setFocusedSessionId],
  );

  // Compute 2D virtual canvas dimensions so adding panes horizontally OR vertically
  // expands the scrollable canvas instead of crushing panes below readable size.
  const { canvasWidth, canvasHeight, horizontal: right, vertical: below } = useMemo(
    () => workspaceGeometry(layoutTree, minPane, outerSize),
    [layoutTree, minPane, outerSize],
  );
  const workspaceWidth = canvasWidth + right.extra + TILING_PADDING;
  const workspaceHeight = canvasHeight + below.extra + TILING_PADDING;

  const handleDropInExtension = (direction: SplitDirection, index: number) => {
    if (!draggingId) return;
    const id = draggingId;
    suppressSlotClick.current = true;
    window.setTimeout(() => { suppressSlotClick.current = false; }, 0);
    setDraggingId(null);
    const extension = direction === 'horizontal' ? right : below;
    setLayoutTree(prev => prev && containsSession(prev, id)
      ? appendWorkspaceSlot(vacateSession(prev, id), direction, index, extension.count, id, extension)
      : prev);
    const seq = ++focusSeqRef.current;
    setSessionToReveal({ id, seq });
  };

  const openSlot = (request: PendingSplitRequest) => {
    if (suppressSlotClick.current) { suppressSlotClick.current = false; return; }
    if (!draggingId) setPendingSplit(request);
  };

  const panWorkspace = (x: number, y: number) => {
    const outer = outerRef.current;
    if (!outer) return;
    outer.scrollBy({ left: x * minPane.w, top: y * minPane.h, behavior: 'smooth' });
  };

  const renderEmptySlot = (slotId: string) => (
    <button type="button" style={{ ...styles.addCell, position: 'relative', width: '100%', height: '100%' }}
      aria-label="Open terminal in empty slot" data-testid={`empty-slot-${slotId}`}
      onClick={() => openSlot({ direction: 'horizontal', slotId })}>
      {draggingId ? 'Drop terminal here' : '+ Open Terminal'}
    </button>
  );

  // Compute live viewport rect for fixed-position zoomed pane (so zoom fills the visible
  // browser viewport even when scrolled deep into the 2D virtual canvas)
  const zoomRect = useMemo(() => {
    if (!zoomedSessionId || !outerRef.current) return null;
    const rect = outerRef.current.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0
      ? { left: rect.left, top: rect.top, width: rect.width, height: rect.height }
      : null;
  }, [zoomedSessionId, outerSize.width, outerSize.height]);

  const sessionsById = useMemo(() => new Map(sessions.map(s => [s.id, s])), [sessions]);

  // Exact pane rectangles for the 2D virtual viewport minimap popup
  const overviewTiles = useMemo<WorkspaceOverviewTile[]>(() => {
    if (!layoutTree) return [];
    const innerW = Math.max(1, canvasWidth - TILING_PADDING * 2);
    const innerH = Math.max(1, canvasHeight - TILING_PADDING * 2);
    const rects = computeNormalizedRects(layoutTree);
    const out: WorkspaceOverviewTile[] = [];
    for (const [sid, r] of rects) {
      const s = sessionsById.get(sid);
      if (!s) continue;
      out.push({
        id: s.id,
        title: s.title,
        state: s.state,
        x: TILING_PADDING + r.x * innerW,
        y: TILING_PADDING + r.y * innerH,
        width: r.w * innerW,
        height: r.h * innerH,
      });
    }
    return out;
  }, [layoutTree, canvasWidth, canvasHeight, sessionsById]);

  const recipientLabels = broadcastRecipientLabels(sessions);
  const minimizedSessions = sessions.filter(s => collapsedSessions.has(s.id));

  const renderTileForSession = (session: Session, isMinimized: boolean) => (
    <Tile
      session={session}
      onGridWheel={onBrowserGridWheel}
      canManageHosts={canManageHosts}
      managedClient={
        savedHosts.some(
          host =>
            host.id === session.host_id &&
            host.hostname === session.hostname &&
            host.username === session.username &&
            (host.port || 22) === (session.port || 22),
        )
          ? managedClients.find(client => client.host_id && client.host_id === session.host_id)
          : undefined
      }
      onManagedClientChanged={refreshManagedClients}
      onSessionUpdated={updated =>
        setSessions(previous => previous.map(value => (value.id === updated.id ? updated : value)))
      }
      focusRequest={focusRequest?.id === session.id ? focusRequest.seq : 0}
      onStateChange={handleSessionStateChange}
      fontSize={fontSize}
      fontFamily={fontFamily}
      autoScroll={autoScrollOverrides.get(session.id) ?? globalAutoScroll}
      onAutoScrollToggle={handleAutoScrollToggle}
      locked={lockOverrides.get(session.id) ?? globalLock}
      onLockToggle={handleLockToggle}
      collapsed={isMinimized}
      onToggleCollapse={handleToggleCollapse}
      onBell={handleBell}
      onFocus={() =>
        setBellSessions(prev => {
          if (!prev.has(session.id)) return prev;
          const next = new Set(prev);
          next.delete(session.id);
          return next;
        })
      }
      onClose={handleClose}
      onReconnect={handleReconnect}
      onRename={handleRename}
      onTitleMouseDown={!zoomedSessionId ? handleTitleMouseDown : undefined}
      isDragging={draggingId === session.id}
      zoomed={zoomedSessionId === session.id}
      onToggleZoom={handleToggleZoom}
      onSplitHorizontal={id => setPendingSplit({ targetSessionId: id, direction: 'horizontal' })}
      onSplitVertical={id => setPendingSplit({ targetSessionId: id, direction: 'vertical' })}
      themes={themes}
      globalTheme={globalTheme}
      themeOverride={themeOverrides.get(session.id) ?? null}
      onThemeChange={handleThemeChange}
    />
  );

  if (loading) {
    return (
      <div style={styles.shell}>
        <div style={styles.loading}>Loading sessions{'\u2026'}</div>
      </div>
    );
  }

  return (
    <div style={styles.shell}>
      {operationError && (
        <div role="alert" style={styles.errorBanner}>
          {operationError}{' '}
          <button onClick={() => setOperationError('')}>Dismiss</button>
        </div>
      )}

      {broadcastMode && (
        <div
          role="group"
          aria-label="Type to All recipients"
          style={{
            padding: '5px 10px',
            background: '#3a2a1a',
            color: '#f1d494',
            display: 'flex',
            flexWrap: 'wrap',
            gap: 7,
            alignItems: 'center',
          }}
        >
          <strong>Type to All recipients</strong>
          {broadcastScope === 'selected' && <span>New sessions stay unselected until you choose them.</span>}
          <button
            type="button"
            onClick={() => setBroadcastRecipients(sessions.map(s => s.id), sessions.map(s => s.id))}
          >
            All
          </button>
          <button type="button" onClick={() => setBroadcastRecipients(sessions.map(s => s.id), [])}>
            None
          </button>
          {sessions.map(session => (
            <label key={session.id} style={{ whiteSpace: 'nowrap' }}>
              <input
                type="checkbox"
                checked={isBroadcastRecipient(session.id)}
                onChange={() => toggleBroadcastExclude(session.id)}
              />
              {recipientLabels.get(session.id)}
            </label>
          ))}
        </div>
      )}

      <SessionNavigator
        selected={focusedSessionId}
        entries={[...sessions]
          .sort((a, b) => sessionIdentity(a).label.localeCompare(sessionIdentity(b).label))
          .map(session => ({
            id: session.id,
            label: sessionIdentity(session).label,
            minimized: collapsedSessions.has(session.id),
            attention: bellSessions.has(session.id),
            detail: `${session.hostname || 'localhost'} · ${session.state} terminal · #${session.id.slice(0, 8)}`,
          }))}
        onSelect={handleRevealSession}
      >
        {sessions.length > 0 && (
          <>
            <button
              type="button"
              className="session-layout-action"
              onClick={() => setPendingSplit({ direction: 'horizontal', atRoot: true })}
              title="Add a new terminal pane to the right"
            >
              + Right
            </button>
            <button
              type="button"
              className="session-layout-action"
              onClick={() => setPendingSplit({ direction: 'vertical', atRoot: true })}
              title="Add a new terminal pane below (vertical axis)"
            >
              + Below
            </button>
          </>
        )}
        {layoutTree && layoutTree.kind === 'split' && (
          <button
            type="button"
            className="session-layout-action"
            onClick={handleEqualize}
            title="Equalize all split pane sizes"
          >
            Equalize
          </button>
        )}
        {zoomedSessionId && (
          <button
            type="button"
            onClick={() => setZoomedSessionId(null)}
            title="Restore tiled pane layout"
          >
            Exit zoom
          </button>
        )}
      </SessionNavigator>

      <div style={styles.hint}>
        <span role="group" aria-label="Pan workspace">
          <button type="button" aria-label="Pan workspace left" onClick={() => panWorkspace(-1, 0)}>←</button>
          <button type="button" aria-label="Pan workspace right" onClick={() => panWorkspace(1, 0)}>→</button>
          <button type="button" aria-label="Pan workspace up" onClick={() => panWorkspace(0, -1)}>↑</button>
          <button type="button" aria-label="Pan workspace down" onClick={() => panWorkspace(0, 1)}>↓</button>
        </span>{' '}
        Scroll: selected pane · Shift+scroll: pan grid · Drag divider: resize · Drag titlebar: move to an empty slot or dock/swap
      </div>

      <div ref={outerRef} style={styles.outer} data-testid="workspace-scroll">
        {layoutTree ? (
          <div style={{ position: 'relative', width: workspaceWidth, height: workspaceHeight }}>
            <div style={{ width: canvasWidth, height: canvasHeight }}>
              <TilingLayout
                tree={layoutTree}
                canvasWidth={canvasWidth}
                canvasHeight={canvasHeight}
                zoomRect={zoomRect}
                zoomedSessionId={zoomedSessionId}
                draggingSessionId={draggingId}
                onResizeSplit={handleResizeSplit}
                onDropPane={handleDropPane}
                renderPane={sid => {
                  const session = sessionsById.get(sid);
                  return session ? (
                    <div
                      key={sid}
                      ref={el => {
                        if (el) tileElementRefs.current.set(sid, el);
                        else tileElementRefs.current.delete(sid);
                      }}
                      data-testid={`tile-cell-${sid}`}
                      style={styles.paneFill}
                    >
                      {renderTileForSession(session, false)}
                    </div>
                  ) : renderEmptySlot(sid);
                }}
              />
            </div>
            {!zoomedSessionId && <>
              {Array.from({ length: right.count }, (_, index) => (
                <button key={`right-${index}`} type="button" data-testid={index === 0 ? 'add-cell-right' : `add-cell-right-${index}`}
                  aria-label={index === 0 ? 'Open terminal to the right' : `Open terminal to the right, slot ${index + 1}`}
                  style={{ ...styles.addCell, left: canvasWidth, top: TILING_PADDING + index * (right.slotLength + TILING_DIVIDER_SIZE),
                    width: right.extra, height: right.slotLength }}
                  onMouseUp={() => handleDropInExtension('horizontal', index)}
                  onClick={() => openSlot({ direction: 'horizontal', atRoot: true, index })}>
                  {draggingId ? 'Drop terminal here' : '+ Open Terminal'}
                </button>
              ))}
              {Array.from({ length: below.count }, (_, index) => (
                <button key={`below-${index}`} type="button" data-testid={index === 0 ? 'add-cell-below' : `add-cell-below-${index}`}
                  aria-label={index === 0 ? 'Open terminal below' : `Open terminal below, slot ${index + 1}`}
                  style={{ ...styles.addCell, left: TILING_PADDING + index * (below.slotLength + TILING_DIVIDER_SIZE), top: canvasHeight,
                    width: below.slotLength, height: below.extra }}
                  onMouseUp={() => handleDropInExtension('vertical', index)}
                  onClick={() => openSlot({ direction: 'vertical', atRoot: true, index })}>
                  {draggingId ? 'Drop terminal here' : '+ Open Terminal'}
                </button>
              ))}
            </>}
          </div>
        ) : (
          <div style={styles.emptyState}>
            <p style={{ margin: '0 0 14px', color: '#a8a8cc', fontSize: 14 }}>
              {sessions.length > 0
                ? 'All terminal panes are minimized. Select one in the bar above to restore it.'
                : 'No active terminal panes.'}
            </p>
            <button
              type="button"
              data-testid="add-cell-0-0"
              style={styles.emptyBtn}
              onClick={() => setPendingSplit({ direction: 'horizontal', atRoot: true })}
            >
              + Open Terminal
            </button>
            <span style={{ marginTop: 8, color: '#6b6b94', fontSize: 12 }}>
              Click to add a session
            </span>
          </div>
        )}

        {/* Keep minimized sessions mounted off-screen so scrollback and WS survive */}
        {minimizedSessions.map(session => (
          <div
            key={session.id}
            data-testid={`tile-cell-${session.id}`}
            style={{
              position: 'fixed',
              left: -9999,
              top: -9999,
              width: minPane.w,
              height: minPane.h,
              pointerEvents: 'none',
              visibility: 'hidden',
            }}
          >
            {renderTileForSession(session, true)}
          </div>
        ))}
      </div>

      {!zoomedSessionId && (
        <WorkspaceOverview
          scrollRef={outerRef}
          tiles={overviewTiles}
          gridW={layoutTree ? workspaceWidth : canvasWidth}
          gridH={layoutTree ? workspaceHeight : canvasHeight}
          alwaysShow={!touchLike}
          inline={touchLike}
        />
      )}

      {localClose && (
        <LocalTerminalCloseDialog
          key={localClose.id}
          session={localClose}
          onClose={() => setLocalClose(null)}
          onChanged={() => loadSessions()}
        />
      )}
      {externalReview && (
        <ExternalAttachmentDialog
          key={externalReview.session.id}
          {...externalReview}
          onClose={() => setExternalReview(null)}
          onReconnected={value => setSessions(prev => prev.map(s => (s.id === value.id ? value : s)))}
        />
      )}
      {pendingSplit && (
        <ConnectionDialog
          localFirst
          onConnect={handleAddSession}
          onClose={() => setPendingSplit(null)}
        />
      )}
    </div>
  );
}

const styles: Record<string, React.CSSProperties> = {
  shell: {
    position: 'relative',
    display: 'flex',
    flexDirection: 'column',
    flex: 1,
    minHeight: 0,
    overflow: 'hidden',
    background: '#0d0d1a',
  },
  outer: {
    position: 'relative',
    flex: 1,
    minHeight: 0,
    overflowX: 'auto',
    overflowY: 'auto',
    background: '#0d0d1a',
  },
  hint: {
    padding: '2px 10px',
    fontSize: 11,
    color: '#55557a',
    background: '#0d0d1a',
    borderBottom: '1px solid #181833',
    userSelect: 'none',
    flexShrink: 0,
  },
  paneFill: {
    width: '100%',
    height: '100%',
    minWidth: 0,
    minHeight: 0,
    display: 'flex',
  },
  errorBanner: {
    padding: '6px 10px',
    background: '#3a1620',
    color: '#ffd0d8',
    fontSize: 12,
  },
  loading: {
    color: '#888',
    fontSize: 14,
    padding: 32,
    textAlign: 'center',
  },
  addCell: {
    position: 'absolute',
    border: '1px dashed #44446a',
    borderRadius: 6,
    background: '#111122',
    color: '#9999bb',
    fontSize: 14,
    cursor: 'pointer',
  },
  emptyState: {
    width: '100%',
    height: '100%',
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'center',
    justifyContent: 'center',
    padding: 32,
    boxSizing: 'border-box',
  },
  emptyBtn: {
    background: '#2a2a5a',
    border: '1px solid #7c6af7',
    borderRadius: 6,
    color: '#e8e8ff',
    padding: '10px 18px',
    fontSize: 14,
    cursor: 'pointer',
  },
};
