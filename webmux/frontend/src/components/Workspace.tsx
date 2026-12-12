import { useState, useEffect, useCallback, useRef } from 'react';
import { Tile } from './Tile';
import { TilingLayout } from './TilingLayout';
import { SessionNavigator } from './SessionNavigator';
import { LocalTerminalCloseDialog } from './LocalTerminalCloseDialog';
import { ExternalAttachmentDialog } from './ExternalAttachmentDialog';
import { ConnectionDialog } from './ConnectionDialog';
import { api, type ExternalTmuxPreview } from '../utils/api';
import { useInputBroadcast } from '../contexts/InputBroadcastContext';
import { useWorkspacePane } from '../contexts/WorkspacePaneContext';
import { sessionIdentity } from '../utils/sessionIdentity';
import { broadcastRecipientLabels } from '../utils/broadcastProjects';
import type { Session, CreateSessionRequest, NamedTheme, ManagedClient, HostEntry } from '../types';
import { loadSessionThemeOverrides, saveSessionThemeOverrides } from '../utils/themes';
import {
  equalizeSplits,
  findDirectionalNeighbor,
  loadSavedTilingTree,
  moveSessionToZone,
  reconcileTree,
  saveTilingTree,
  setSplitRatio,
  splitSession,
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
}

export function Workspace({
  appName = 'WebMux',
  canManageHosts = true,
  fontSize,
  fontFamily,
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

  const [layoutTree, setLayoutTree] = useState<LayoutNode | null>(() => loadSavedTilingTree());

  const sessionRequestRef = useRef(0);
  const focusSeqRef = useRef(0);
  const sessionsRef = useRef<Session[]>([]);
  const collapsedSessionsRef = useRef<Set<string>>(new Set());
  const layoutTreeRef = useRef<LayoutNode | null>(layoutTree);
  const containerRef = useRef<HTMLDivElement>(null);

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
      sessionStorage.setItem('webmux-focused-session', session.id);
    }
  }, [activePane, appName, focusedSessionId, sessions]);

  const viewportAspect = () => {
    const el = containerRef.current;
    if (!el || el.clientHeight <= 0) return 16 / 9;
    return el.clientWidth / el.clientHeight;
  };

  // Keep BSP tree reconciled whenever visible sessions change
  useEffect(() => {
    const visibleIds = sessions.filter(s => !collapsedSessions.has(s.id)).map(s => s.id);
    setLayoutTree(prev => reconcileTree(prev, visibleIds, viewportAspect(), focusedSessionId));
    setZoomedSessionId(prev => (prev && visibleIds.includes(prev) ? prev : null));
  }, [sessions, collapsedSessions, focusedSessionId]);

  const loadSessions = useCallback(
    (requestedSessionId?: string) => {
      const request = ++sessionRequestRef.current;
      api
        .getSessions()
        .then(loaded => {
          if (request !== sessionRequestRef.current) return;
          setSessions(loaded);
          setCollapsedSessions(new Set(loaded.filter(s => s.minimized).map(s => s.id)));
          const remembered = sessionStorage.getItem('webmux-focused-session');
          const targetId = requestedSessionId || remembered;
          const target = loaded.find(session => session.id === targetId);
          if (target) {
            setFocusedSessionId(target.id);
            if (!target.minimized) {
              setFocusRequest({ id: target.id, seq: ++focusSeqRef.current });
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
    [setFocusedSessionId],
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
      setFocusRequest({ id: neighbor, seq: ++focusSeqRef.current });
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
      if (splitReq?.targetSessionId) {
        setLayoutTree(prev => splitSession(prev, splitReq.targetSessionId!, splitReq.direction, session.id, 'after', 0.5));
      }
      setPendingSplit(null);
      setZoomedSessionId(null);
      setFocusedSessionId(session.id);
      setFocusRequest({ id: session.id, seq: ++focusSeqRef.current });
    },
    [pendingSplit, setFocusedSessionId],
  );

  const handleClose = useCallback(
    (id: string) => {
      const value = sessions.find(session => session.id === id);
      if (value?.local_lifecycle?.contract === 'webmux-local-provider-lifecycle/v1') {
        setLocalClose(value);
        return;
      }
      api
        .deleteSession(id)
        .then(() => api.getSessions())
        .then(setSessions)
        .catch(err => setOperationError(`Could not delete session: ${String(err)}`));
    },
    [sessions],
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

  const handleToggleCollapse = useCallback((sessionId: string) => {
    const minimized = !collapsedSessionsRef.current.has(sessionId);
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
        setFocusRequest({ id: sessionId, seq: ++focusSeqRef.current });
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
    setLayoutTree(prev => moveSessionToZone(prev, sourceId, targetId, zone));
  }, []);

  const handleTitleMouseDown = useCallback((sessionId: string, e: React.MouseEvent) => {
    if (e.button !== 0) return;
    e.preventDefault();
    setDraggingId(sessionId);
  }, []);

  const handleEqualize = useCallback(() => {
    setLayoutTree(prev => equalizeSplits(prev));
  }, []);

  const handleToggleZoom = useCallback((id: string) => {
    setZoomedSessionId(prev => (prev === id ? null : id));
    setFocusedSessionId(id);
    setFocusRequest({ id, seq: ++focusSeqRef.current });
  }, [setFocusedSessionId]);

  const recipientLabels = broadcastRecipientLabels(sessions);
  const sessionsById = new Map(sessions.map(s => [s.id, s]));
  const minimizedSessions = sessions.filter(s => collapsedSessions.has(s.id));

  const renderTileForSession = (session: Session, isMinimized: boolean) => (
    <Tile
      session={session}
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
        <button
          type="button"
          onClick={() => setPendingSplit({ targetSessionId: focusedSessionId ?? undefined, direction: 'horizontal' })}
          title="Open a new terminal pane"
        >
          + New terminal
        </button>
        {layoutTree && layoutTree.kind === 'split' && (
          <button
            type="button"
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

      <div ref={containerRef} style={styles.viewport}>
        {layoutTree ? (
          <TilingLayout
            tree={layoutTree}
            zoomedSessionId={zoomedSessionId}
            draggingSessionId={draggingId}
            onResizeSplit={handleResizeSplit}
            onDropPane={handleDropPane}
            renderPane={sid => {
              const session = sessionsById.get(sid);
              return session ? (
                <div key={sid} data-testid={`tile-cell-${sid}`} style={styles.paneFill}>
                  {renderTileForSession(session, false)}
                </div>
              ) : null;
            }}
          />
        ) : (
          <div style={styles.emptyState}>
            <p style={{ margin: '0 0 14px', color: '#a8a8cc', fontSize: 14 }}>
              {sessions.length > 0
                ? 'All terminal panes are minimized. Select one in the bar above to restore it.'
                : 'No active terminal panes.'}
            </p>
            <button
              type="button"
              style={styles.emptyBtn}
              onClick={() => setPendingSplit({ direction: 'horizontal' })}
            >
              + Open Terminal
            </button>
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
              width: 640,
              height: 400,
              pointerEvents: 'none',
              visibility: 'hidden',
            }}
          >
            {renderTileForSession(session, true)}
          </div>
        ))}
      </div>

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
  viewport: {
    position: 'relative',
    flex: 1,
    minHeight: 0,
    display: 'flex',
    overflow: 'hidden',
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
  emptyState: {
    flex: 1,
    display: 'flex',
    flexDirection: 'column',
    alignItems: 'center',
    justifyContent: 'center',
    padding: 32,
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
