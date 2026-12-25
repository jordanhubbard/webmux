import { useState, useCallback, useEffect, useRef } from 'react';
import { Terminal, type TerminalHandle } from './Terminal';
import { AuthHandoff } from './AuthHandoff';
import { BrowserCompanion } from './BrowserCompanion';
import { TerminalActions } from './TerminalActions';
import { Dialog } from './Dialog';
import { MACProjectDialog } from './MACProjectDialog';
import { ManagedHostDialog } from './ManagedHostDialog';
import { ReconnectOverlay } from './ReconnectOverlay';
import { TerminalScrollStrip, SCROLL_STRIP_WIDTH } from './TerminalScrollStrip';
import { useTouchLikeViewport } from '../utils/viewport';
import { useInputBroadcast } from '../contexts/InputBroadcastContext';
import { clipboardFiles } from '../utils/terminalClipboard';
import { sessionIdentity } from '../utils/sessionIdentity';
import { api } from '../utils/api';
import { ProgramStatusBadge } from './ProgramStatusBadge';
import { applyProgramStatusEvent } from '../utils/programStatus';
import type { Session, ConnectionState, NamedTheme, ManagedClient, ProgramStatus, WebSocketMessage } from '../types';

interface TileProps {
  session: Session;
  onGridWheel?: (event: WheelEvent) => boolean;
  canManageHosts?: boolean;
  managedClient?: ManagedClient;
  onManagedClientChanged?: () => void;
  onSessionUpdated?: (session: Session) => void;
  focusRequest?: number;
  fontSize: number;
  fontFamily?: string;
  autoScroll?: boolean;
  onAutoScrollToggle?: (id: string) => void;
  locked?: boolean;
  onLockToggle?: (id: string) => void;
  collapsed?: boolean;
  onToggleCollapse?: (id: string, minimized?: boolean) => void;
  onBell?: (id: string) => void;
  onFocus?: () => void;
  onClose: (id: string) => void;
  onReconnect: (id: string) => void;
  onStateChange?: (id: string, state: ConnectionState) => void;
  onRename: (id: string, title: string) => void;
  onTitleMouseDown?: (sessionId: string, e: React.MouseEvent) => void;
  isDragging?: boolean;
  isDropTarget?: boolean;
  zoomed?: boolean;
  onToggleZoom?: (id: string) => void;
  onSplitHorizontal?: (id: string) => void;
  onSplitVertical?: (id: string) => void;
  themes?: NamedTheme[];
  globalTheme?: string | null;
  themeOverride?: string | null;
  onThemeChange?: (id: string, theme: string | null) => void;
}

export function Tile({
  session,
  onGridWheel,
  canManageHosts = true,
  managedClient,
  onManagedClientChanged,
  onSessionUpdated,
  focusRequest = 0,
  fontSize,
  fontFamily,
  autoScroll = true,
  onAutoScrollToggle,
  locked = false,
  onLockToggle,
  collapsed = false,
  onToggleCollapse,
  onBell,
  onFocus: onTileFocus,
  onClose,
  onReconnect,
  onStateChange,
  onRename,
  onTitleMouseDown,
  isDragging,
  isDropTarget,
  zoomed = false,
  onToggleZoom,
  onSplitHorizontal,
  onSplitVertical,
  themes = [],
  globalTheme = null,
  themeOverride = null,
  onThemeChange,
}: TileProps) {
  const [state, setState] = useState<ConnectionState>(session.state);
  const [liveRecovery, setLiveRecovery] = useState<Session['recovery']>();
  const recovery = liveRecovery && (liveRecovery.revision ?? -1) >= (session.recovery?.revision ?? -1)
    ? liveRecovery : session.recovery;
  const recoveryFailed = recovery?.disposition === 'native-recovery-failed';
  const recoveryWaiting = recovery?.pending || recovery?.disposition === 'waiting';
  const handleRecoveryStatus = useCallback((next: NonNullable<Session['recovery']>) => {
    setLiveRecovery(previous => (next.revision ?? -1) >= (previous?.revision ?? -1) ? next : previous);
  }, []);
  const closeKeepsSession = !!onToggleCollapse && (
    recoveryWaiting || recoveryFailed || session.local_lifecycle?.state === 'unavailable'
  );
  const closeDisabled = locked && !closeKeepsSession;
  const [viewerState, setViewerState] = useState<ConnectionState>('connecting');
  const [viewerGeneration, setViewerGeneration] = useState(0);
  const handleTransportChange = useCallback((connected: boolean) => {
    setViewerState(connected ? 'connected' : 'disconnected');
  }, []);
  const [browserNavigation, setBrowserNavigation] = useState<{ url: string } | null>(null);
  const [showTools, setShowTools] = useState(false);
  const [showProjectActivity, setShowProjectActivity] = useState(false);
  const [showBrowser, setShowBrowser] = useState(false);
  const [showManagedHost, setShowManagedHost] = useState(false);
  const [handoff, setHandoff] = useState<{ url: string; requestId?: string; key: number } | null>(null);
  const [viewerCount, setViewerCount] = useState(1);
  const [transcriptEnabled, setTranscriptEnabled] = useState(false);
  const [editing, setEditing] = useState(false);
  const [editValue, setEditValue] = useState(session.title);
  const [projectLabel, setProjectLabel] = useState(session.project_label);
  const [showProject, setShowProject] = useState(false);
  const [projectDraft, setProjectDraft] = useState('');
  const [projectError, setProjectError] = useState('');
  const [savingProject, setSavingProject] = useState(false);
  const [programStatus, setProgramStatus] = useState<ProgramStatus | undefined>(session.program_status);
  useEffect(() => { setProgramStatus(session.program_status); }, [session.program_status]);
  const handleProgramStatus = useCallback((msg: WebSocketMessage) => {
    setProgramStatus(prev => applyProgramStatusEvent(msg, prev));
  }, []);
  const identity = sessionIdentity({ ...session, project_label: projectLabel });
  useEffect(() => { setProjectLabel(session.project_label); }, [session.project_label]);
  const editProject = () => { setProjectDraft(projectLabel || ''); setProjectError(''); setShowTools(false); setShowProject(true); };
  const { focusedSessionId, broadcastMode, isBroadcastRecipient, toggleBroadcastExclude } = useInputBroadcast();
  const isExcluded = !isBroadcastRecipient(session.id);
  const termHandleRef = useRef<TerminalHandle>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const showScrollStrip = useTouchLikeViewport();

  const isFocused = focusedSessionId === session.id;

  useEffect(() => {
    if (focusRequest) termHandleRef.current?.focus();
  }, [focusRequest]);

  useEffect(() => {
    setState(session.state);
  }, [session.state]);

  const handleStateChange = useCallback((newState: ConnectionState) => {
    setState(newState);
    onStateChange?.(session.id, newState);
  }, [onStateChange, session.id]);

  const handleViewerUpdate = useCallback((count: number, _owner?: string) => {
    setViewerCount(count);
  }, []);

  const handleFocusGained = useCallback(() => {
    onTileFocus?.();
  }, [onTileFocus]);

  const handleChromeMouseDown = useCallback((e: React.MouseEvent) => {
    if ((e.target as HTMLElement).closest('button')) return;
    if ((e.target as HTMLElement).closest('input')) return;
    if ((e.target as HTMLElement).closest('select')) return;
    onTitleMouseDown?.(session.id, e);
  }, [onTitleMouseDown, session.id]);

  const commitRename = useCallback(() => {
    const trimmed = editValue.trim();
    if (trimmed && trimmed !== session.title) {
      onRename(session.id, trimmed);
    } else {
      setEditValue(session.title);
    }
    setEditing(false);
  }, [editValue, session.id, session.title, onRename]);

  const handleTitleDoubleClick = useCallback((e: React.MouseEvent) => {
    e.stopPropagation();
    setEditValue(session.title);
    setEditing(true);
    setTimeout(() => inputRef.current?.select(), 0);
  }, [session.title]);

  const [fileDragOver, setFileDragOver] = useState(false);

  const handleFileDrop = useCallback((e: React.DragEvent) => {
    if (!Array.from(e.dataTransfer.types).includes('Files')) return;
    e.preventDefault(); e.stopPropagation(); setFileDragOver(false);
    termHandleRef.current?.uploadFiles(clipboardFiles(e.dataTransfer));
  }, []);

  const recoveryLabel = state === 'connected' && (
    recoveryFailed ? 'Recovery failed' : recoveryWaiting ? 'Waiting for recovery' : undefined
  );
  const indicatorTitle = recoveryLabel || `Terminal connection: ${state}`;
  const stateColor = recoveryLabel ? (recoveryFailed ? '#ff5555' : '#caaa4a') :
    state === 'connected' ? '#4aaa6a' :
    state === 'connecting' ? '#caaa4a' :
    state === 'error' ? '#ff5555' : '#888888';

  const stateIcon = recoveryLabel ? (recoveryFailed ? '\u2717' : '\u25d0') :
    state === 'connected' ? '\u25cf' :
    state === 'connecting' ? '\u25d0' :
    state === 'error' ? '\u2717' : '\u25cb';

  const borderColor = isDropTarget
    ? '#7c6af7'
    : broadcastMode
      ? (isExcluded ? '#333366' : '#e8a030')
      : isFocused
        ? '#7c6af7'
        : '#333366';

  return (
    <div
      onWheel={e => { if (!e.shiftKey) e.stopPropagation(); }}
      onDragOver={e => { if (!Array.from(e.dataTransfer.types).includes('Files')) return; e.preventDefault(); e.stopPropagation(); e.dataTransfer.dropEffect = 'copy'; setFileDragOver(true); }}
      onDragLeave={e => { e.preventDefault(); e.stopPropagation(); setFileDragOver(false); }}
      onDrop={handleFileDrop}
      style={{
        ...styles.tile,
        borderColor: fileDragOver ? '#50fa7b' : borderColor,
        boxShadow: fileDragOver
          ? '0 0 12px rgba(80, 250, 123, 0.6)'
          : isDropTarget
          ? '0 0 12px rgba(124, 106, 247, 0.6)'
          : broadcastMode
            ? (isExcluded ? 'none' : '0 0 8px rgba(232, 160, 48, 0.4)')
            : isFocused
              ? '0 0 8px rgba(124, 106, 247, 0.4)'
              : 'none',
        opacity: isDragging ? 0.35 : 1,
      }}>
      <div
        style={{
          ...styles.chrome,
          cursor: onTitleMouseDown ? 'grab' : 'default',
        }}
        onMouseDown={handleChromeMouseDown}
      >
        <div style={styles.chromeLeft}>
          <span
            style={{ ...styles.stateIndicator, color: stateColor }}
            role="img"
            aria-label={indicatorTitle}
            title={indicatorTitle}
          >{stateIcon}</span>
          {editing ? (
            <input
              ref={inputRef}
              value={editValue}
              onChange={e => setEditValue(e.target.value)}
              onBlur={commitRename}
              onKeyDown={e => {
                if (e.key === 'Enter') commitRename();
                if (e.key === 'Escape') { setEditValue(session.title); setEditing(false); }
                e.stopPropagation();
              }}
              style={styles.titleInput}
              maxLength={128}
            />
          ) : (
            <span
              data-testid="session-title"
              style={styles.title}
              title={`Project: ${identity.project || 'not set'}\nSession: ${identity.name}\nHost: ${identity.host}\nSource: ${identity.source}${identity.workspace ? `\nRegistered workspace: ${identity.workspace}` : ''}\nDouble-click to rename session`}
              onDoubleClick={handleTitleDoubleClick}
            >{identity.label}</span>
          )}
          <span style={styles.transport}>{session.transport.toUpperCase()}</span>
          <ProgramStatusBadge status={programStatus} />
          {session.transport === 'ssh' && managedClient && <span style={{ ...styles.transport, color: managedClient.online ? '#50fa7b' : '#aaa' }} title={`Managed host ${managedClient.online ? 'connected' : 'offline'}`}>Host {managedClient.online ? '●' : '○'}</span>}
          {session.external_attachment && <span aria-label="Saved attachment" title={`${identity.source} · ${identity.project} · ${identity.name} · ${identity.host} · ${session.id}`} style={{ ...styles.transport, color: '#c5b8ff' }}>{identity.source}</span>}
          <button style={{ ...styles.browserBtn, flexShrink: 0 }} onClick={editProject}>{identity.project ? 'Edit project' : 'Set project'}</button>
        </div>
        <div style={styles.chromeRight}>
          <button style={styles.browserBtn} aria-label="Session tools" title="Session tools" onClick={() => setShowTools(true)}>Tools</button>
          <TerminalActions sessionId={session.id} terminalRef={termHandleRef} transcriptEnabled={transcriptEnabled} connected={state === 'connected'} showProjectActivity={false} />
          {broadcastMode && (
            <button
              style={{
                ...styles.chromeBtn,
                color: isExcluded ? '#666' : '#e8a030',
                fontSize: 10,
              }}
              onClick={() => toggleBroadcastExclude(session.id)}
              title={isExcluded ? 'Excluded from broadcast (click to include)' : 'Included in broadcast (click to exclude)'}
            >{isExcluded ? '\u25cb' : '\u25cf'}</button>
          )}
          {viewerCount > 1 && (
            <span style={styles.viewers} title={`${viewerCount} viewers`}>
              {viewerCount}
            </span>
          )}
          <button
            style={{ ...styles.chromeBtn, color: autoScroll ? '#50fa7b' : '#666', fontSize: 10 }}
            onClick={() => onAutoScrollToggle?.(session.id)}
            title={autoScroll ? 'Auto-scroll: ON (click to disable)' : 'Auto-scroll: OFF (click to enable)'}
          >{'\u21d3'}</button>
          <button
            style={{ ...styles.chromeBtn, color: '#8888cc' }}
            onClick={() => termHandleRef.current?.scrollToBottom()}
            title="Scroll to bottom"
          >&#8595;</button>
          {onSplitHorizontal && (
            <button
              style={{ ...styles.chromeBtn, color: '#9a9ae0', fontSize: 11 }}
              onClick={() => onSplitHorizontal(session.id)}
              aria-label="Split pane right"
              title="Split pane right"
            >{'\u25eb'}</button>
          )}
          {onSplitVertical && (
            <button
              style={{ ...styles.chromeBtn, color: '#9a9ae0', fontSize: 11 }}
              onClick={() => onSplitVertical(session.id)}
              aria-label="Split pane down"
              title="Split pane down"
            >{'\u2b13'}</button>
          )}
          {onToggleZoom && (
            <button
              style={{ ...styles.chromeBtn, color: zoomed ? '#7c6af7' : '#9a9ae0', fontSize: 11 }}
              onClick={() => onToggleZoom(session.id)}
              aria-label={zoomed ? 'Restore pane size' : 'Zoom pane'}
              title={zoomed ? 'Restore pane size' : 'Zoom pane to full view'}
            >{zoomed ? '\u2921' : '\u2922'}</button>
          )}

          <button
            style={{ ...styles.chromeBtn, color: locked ? '#e8a030' : '#666', fontSize: 10 }}
            onClick={() => onLockToggle?.(session.id)}
            title={locked ? 'Locked (click to unlock)' : 'Unlocked (click to lock)'}
          >{locked ? '\ud83d\udd12' : '\ud83d\udd13'}</button>
          {(state === 'disconnected' || state === 'error') && session.local_lifecycle?.operation_id && (
            <button style={{ ...styles.chromeBtn, color: '#caaa4a' }} onClick={() => onClose(session.id)} title="Review original local stop">Review stop</button>
          )}
          {(state === 'disconnected' || state === 'error') && !session.local_lifecycle?.operation_id && (
            <button style={{ ...styles.chromeBtn, color: '#caaa4a' }} onClick={() => onReconnect(session.id)} title={session.external_attachment ? 'Reconnect viewer transport' : 'Reconnect'}>{'\u21ba'}</button>
          )}
        </div>
        <button
          type="button"
          style={{
            ...styles.chromeBtn,
            ...styles.closeBtn,
            color: closeDisabled ? '#444' : '#ff8888',
            cursor: closeDisabled ? 'not-allowed' : 'pointer',
          }}
          disabled={closeDisabled}
          onClick={() => {
            if (closeKeepsSession) onToggleCollapse?.(session.id, true);
            else onClose(session.id);
          }}
          aria-label="Close window"
          title={closeKeepsSession ? 'Close window and keep the saved session' : closeDisabled ? 'Window is locked' : session.external_attachment ? 'Close saved viewer' : session.local_lifecycle ? 'Hide or stop local terminal' : 'Close'}
        >{'\u2715'}</button>
      </div>

      {handoff && <AuthHandoff key={handoff.key} session={session} url={handoff.url}
        onDismiss={() => { if (handoff.requestId) termHandleRef.current?.acknowledgeBrowser(handoff.requestId); setHandoff(null); termHandleRef.current?.focus(); }}
        onCompanion={url => { setBrowserNavigation({ url }); setShowBrowser(true); }} />}
      {showTools && <Dialog title="Session tools" subtitle={session.title} onClose={() => setShowTools(false)} width={440}>
        <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', padding: 20, alignItems: 'center' }}>
          <p style={{ width: '100%', margin: 0 }}>Project: <strong>{identity.project || 'Not set'}</strong><br />Session: {identity.name}<br />Host: {identity.host}<br />Source: {identity.source}{identity.workspace && <><br />Registered workspace: <code>{identity.workspace}</code></>}</p>
          <button style={styles.browserBtn} onClick={editProject}>Edit project label</button>
          <button style={styles.browserBtn} disabled={session.id.startsWith('@')}
            title={session.id.startsWith('@') ? 'Open the owning server to view this project' : undefined}
            onClick={() => { setShowTools(false); setShowProjectActivity(true); }}>Project activity</button>
          {onToggleCollapse && <button style={styles.browserBtn} onClick={() => { setShowTools(false); onToggleCollapse(session.id); }}>{collapsed ? 'Restore window' : 'Minimize window'}</button>}
          {session.local_lifecycle && <button style={styles.browserBtn} onClick={() => { setShowTools(false); onClose(session.id); }}>Review terminal stop</button>}
          {canManageHosts && session.transport === 'ssh' && <button style={styles.browserBtn} onClick={() => { setShowTools(false); setShowManagedHost(true); }} title="View or link a WebMux host client">Host</button>}
          <button style={styles.browserBtn} title="Open an interactive browser on this terminal’s host" aria-expanded={showBrowser} onClick={() => { setShowTools(false); setShowBrowser(true); }}>Open browser</button>
          <button style={styles.browserBtn} onClick={() => { setShowTools(false); setHandoff({ url: '', key: Date.now() }); }}>Sign in</button>
          {themes.length > 0 && onThemeChange && (
            <select
              style={styles.themeSelect}
              value={themeOverride ?? ''}
              onChange={e => onThemeChange(session.id, e.target.value || null)}
              title={themeOverride ? `Theme override: ${themeOverride}` : `Using global theme${globalTheme ? ` (${globalTheme})` : ''}`}
              onMouseDown={e => e.stopPropagation()}
            >
              <option value="">{globalTheme ? `\u25bd ${globalTheme}` : '\u25bd (default)'}</option>
              {themes.map(t => (
                <option key={t.name} value={t.name}>{t.name}</option>
              ))}
            </select>
          )}
        </div>
      </Dialog>}
      {showProjectActivity && <MACProjectDialog key={session.id} sessionId={session.id} onClose={() => setShowProjectActivity(false)} />}
      {showProject && <Dialog title="Project label" subtitle={session.title} onClose={() => setShowProject(false)} dismissible={!savingProject} width={440}>
        <form style={{ padding: 20 }} onSubmit={event => {
          event.preventDefault(); setSavingProject(true); setProjectError('');
          void api.setSessionProject(session.id, projectDraft.trim()).then(updated => {
            setProjectLabel(updated.project_label); onSessionUpdated?.(updated); setShowProject(false);
          }).catch(err => setProjectError(String(err))).finally(() => setSavingProject(false));
        }}>
          <p>Name this window’s project so you can recognize it across reconnects and restarts. Changing directory does not change this label. Leave the name blank to clear it.</p>
          <label>Project name<input data-dialog-autofocus value={projectDraft} onChange={event => setProjectDraft(event.target.value)} maxLength={128} style={{ width: '100%', boxSizing: 'border-box', margin: '8px 0 16px' }} /></label>
          {projectError && <p role="alert">{projectError}</p>}
          <button type="submit" disabled={savingProject}>{savingProject ? 'Saving…' : 'Save project label'}</button>
        </form>
      </Dialog>}
      {showBrowser && <BrowserCompanion session={session} navigation={browserNavigation} onGridWheel={onGridWheel} onAuthentication={url => { setShowBrowser(false); setHandoff({ url, key: Date.now() }); }} onHide={() => { setBrowserNavigation(null); setShowBrowser(false); termHandleRef.current?.focus(); }} />}
      {showManagedHost && <ManagedHostDialog session={session} client={managedClient} onClose={() => setShowManagedHost(false)} onChanged={() => onManagedClientChanged?.()} onSessionUpdated={updated => onSessionUpdated?.(updated)} />}
      <div style={{ ...styles.termContainer, display: collapsed ? 'none' : undefined }}>
        {/* Inset the terminal region so the scroll strip never overlaps text */}
        <div style={{ ...styles.termRegion, right: showScrollStrip ? SCROLL_STRIP_WIDTH : 0 }}>
          {(state === 'disconnected' || state === 'error' || viewerState === 'disconnected') && (
            <ReconnectOverlay
              label={state === 'connected' ? 'Reconnect viewer' : 'Reconnect'}
              detail={state === 'connected' ? 'Viewer disconnected. The terminal provider still reports connected.' : undefined}
              onReconnect={() => {
                if (state === 'connected') {
                  setViewerState('connecting');
                  setViewerGeneration(value => value + 1);
                } else onReconnect(session.id);
              }}
            />
          )}
          <Terminal
            key={viewerGeneration}
            ref={termHandleRef}
            onOpenLink={(url, requestId) => { setHandoff(previous => requestId && previous?.requestId === requestId ? previous : { url, requestId, key: Date.now() }); }}
            sessionId={session.id}
            fontSize={fontSize}
            fontFamily={fontFamily}
            state={viewerState === 'connected' ? state : viewerState}
            autoScroll={autoScroll}
            onStateChange={handleStateChange}
            onTransportChange={handleTransportChange}
            onViewerUpdate={handleViewerUpdate}
            onFocusGained={handleFocusGained}
            theme={themes.find(t => t.name === (themeOverride ?? globalTheme))?.theme}
            onBell={() => onBell?.(session.id)}
            onTranscriptChange={setTranscriptEnabled}
            onProgramStatus={handleProgramStatus}
            onRecoveryStatus={handleRecoveryStatus}
          />
        </div>
        {/* Touch-only scroll strip */}
        {showScrollStrip && <TerminalScrollStrip onScroll={d => termHandleRef.current?.scrollPages(d)} />}
      </div>
    </div>
  );
}

const styles: Record<string, React.CSSProperties> = {
  tile: {
    display: 'flex',
    flexDirection: 'column',
    width: '100%',
    height: '100%',
    border: '2px solid #333366',
    borderRadius: 6,
    overflow: 'hidden',
    background: '#0d0d1a',
    transition: 'border-color 0.15s, box-shadow 0.15s, opacity 0.15s',
    boxSizing: 'border-box',
  },
  chrome: {
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'space-between',
    height: 30,
    paddingLeft: 8,
    background: '#16163a',
    borderBottom: '1px solid #2a2a5a',
    flexShrink: 0,
    userSelect: 'none',
  },
  chromeLeft: {
    display: 'flex',
    alignItems: 'center',
    gap: 6,
    overflow: 'hidden',
    flex: '1 1 auto',
    minWidth: 0,
  },
  stateIndicator: {
    fontSize: 10,
    flexShrink: 0,
  },
  title: {
    fontSize: 12,
    color: '#ccc',
    overflow: 'hidden',
    textOverflow: 'ellipsis',
    whiteSpace: 'nowrap',
    maxWidth: 300,
    cursor: 'text',
  },
  titleInput: {
    fontSize: 12,
    color: '#fff',
    background: '#0d0d1a',
    border: '1px solid #7c6af7',
    borderRadius: 2,
    padding: '0 4px',
    outline: 'none',
    maxWidth: 300,
    fontFamily: 'inherit',
  },
  transport: {
    fontSize: 9,
    color: '#7c6af7',
    background: '#1a1a3a',
    padding: '1px 4px',
    borderRadius: 2,
    flexShrink: 0,
  },
  chromeRight: {
    display: 'flex',
    alignItems: 'center',
    gap: 2,
    minWidth: 0,
    overflowX: 'auto',
    scrollbarWidth: 'none',
    whiteSpace: 'nowrap',
  },
  closeBtn: {
    flex: '0 0 28px',
    alignSelf: 'stretch',
    marginLeft: 4,
  },
  viewers: {
    fontSize: 10,
    color: '#888',
    marginRight: 4,
  },
  browserBtn: {
    background: '#39306b',
    border: '1px solid #9b8cff',
    color: '#fff',
    fontSize: 12,
    cursor: 'pointer',
    padding: '3px 7px',
    borderRadius: 4,
    lineHeight: 1,
  },
  chromeBtn: {
    background: 'none',
    border: 'none',
    color: '#666',
    fontSize: 12,
    cursor: 'pointer',
    padding: '2px 4px',
    borderRadius: 2,
    lineHeight: 1,
  },
  themeSelect: {
    background: '#1a1a3a',
    color: '#aaa',
    border: '1px solid #333366',
    borderRadius: 3,
    fontSize: 10,
    padding: '1px 4px',
    cursor: 'pointer',
    maxWidth: 100,
  },
  termContainer: {
    position: 'relative',
    flex: 1,
    overflow: 'hidden',
  },
  // Positioned region holding the terminal, inset when the scroll strip shows
  termRegion: {
    position: 'absolute',
    top: 0,
    left: 0,
    bottom: 0,
  },
};
