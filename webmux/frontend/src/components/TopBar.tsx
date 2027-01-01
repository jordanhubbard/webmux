import { useOperatingMode } from '../contexts/OperatingModeContext';
import { useEffect, useState, useRef, type ReactNode } from 'react';
import type { AuthState } from '../hooks/useAuth';
import type { AgentDefinition, HostSwitcherConfig, NamedTheme } from '../types';
import { useInputBroadcast } from '../contexts/InputBroadcastContext';
import { useWorkspacePane } from '../contexts/WorkspacePaneContext';
import { HelpDialog } from './HelpDialog';
import { Dialog } from './Dialog';
import { MacPermissions } from './MacPermissions';
import './TopBar.css';
import { api } from '../utils/api';
import { USBForwardDialog } from './USBForwardDialog';

function getHostSwitchContext(hostSwitcher?: HostSwitcherConfig) {
  if (!hostSwitcher?.enabled || hostSwitcher.hosts.length === 0) return null;
  const hostname = window.location.hostname.toLowerCase();
  const suffixes = hostSwitcher.suffixes.map(suffix => suffix.toLowerCase());
  if (suffixes.length > 0 && !suffixes.some(suffix => hostname === suffix || hostname.endsWith(`.${suffix}`))) {
    return null;
  }
  const protocol = window.location.protocol || 'https:';
  const current = hostSwitcher.hosts.find(host => host.hostname.toLowerCase() === hostname);
  return {
    currentId: current?.id ?? null,
    hosts: hostSwitcher.hosts.map(host => ({
      ...host,
      href: `${protocol}//${host.hostname}/`,
    })),
  };
}

interface TopBarProps {
  onShowIntegrations?: () => void;
  statisticsVisible?: boolean;
  onToggleStatistics?: () => void;
  reviewerVisible?: boolean;
  onToggleReviewer?: () => void;
  serverSelector?: ReactNode;
  onManageServers?: () => void;
  onAddServer?: () => void;
  onRefreshServers?: () => Promise<void>;
  remoteServersActive?: boolean;
  auth: AuthState;
  appName: string;
  fontSize: number;
  onFontSizeChange: (size: number) => void;
  termCols: number;
  termRows: number;
  onTermSizeChange: (cols: number, rows: number) => void;
  onManageUsers: () => void;
  onManageSettings: () => void;
  canManageSettings: boolean;
  secureMode: boolean;
  currentUser: string | null;
  themes?: NamedTheme[];
  globalTheme?: string | null;
  onGlobalThemeChange?: (name: string | null) => void;
  globalAutoScroll: boolean;
  onGlobalAutoScrollChange: (on: boolean) => void;
  globalLock: boolean;
  onGlobalLockChange: (on: boolean) => void;
  agentDefinitions?: AgentDefinition[];
  combinedAgentPane?: boolean;
  hostSwitcher?: HostSwitcherConfig;
}

export function TopBar({
  auth,
  appName,
  fontSize,
  onFontSizeChange,
  termCols,
  termRows,
  onTermSizeChange,
  onManageUsers,
  onManageSettings,
  canManageSettings,
  secureMode,
  currentUser,
  themes = [],
  globalTheme = null,
  onGlobalThemeChange,
  globalAutoScroll,
  onGlobalAutoScrollChange,
  globalLock,
  onGlobalLockChange,
  agentDefinitions = [],
  combinedAgentPane = true,
  hostSwitcher,
  serverSelector,
  onManageServers,
  onAddServer,
  onRefreshServers,
  remoteServersActive = false,
  onShowIntegrations,
  statisticsVisible = false,
  onToggleStatistics,
  reviewerVisible = false,
  onToggleReviewer,
}: TopBarProps) {
  const operating = useOperatingMode();
  const { broadcastMode, setBroadcastMode } = useInputBroadcast();
  const { activePane, setActivePane } = useWorkspacePane();
  const [creatingTerminal, setCreatingTerminal] = useState(false);
  const creatingTerminalRef = useRef(false);
  const [terminalError, setTerminalError] = useState('');
  const [refreshingServers, setRefreshingServers] = useState(false);
  const [showHelp, setShowHelp] = useState(false);
  const [showUSB, setShowUSB] = useState(false);
  const [showOptions, setShowOptions] = useState(false);
  const [showDisplay, setShowDisplay] = useState(false);
  const [editingSize, setEditingSize] = useState(false);
  const [sizeInput, setSizeInput] = useState('');
  const sizeInputRef = useRef<HTMLInputElement>(null);
  const hostSwitchContext = getHostSwitchContext(hostSwitcher);
  const [now, setNow] = useState(Date.now());

  useEffect(() => {
    if (activePane !== 'terminals') document.title = `${activePane === 'coordination' ? 'Coordination' : activePane === 'desktops' ? 'Desktops' : 'Agents'} — ${appName}`;
  }, [activePane, appName]);

  useEffect(() => {
    if (!auth.sessionExpiresAt) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [auth.sessionExpiresAt]);

  const remainingSeconds = auth.sessionExpiresAt
    ? Math.max(0, Math.ceil((auth.sessionExpiresAt - now) / 1000))
    : null;
  const remainingLabel = remainingSeconds === null
    ? null
    : `${Math.floor(remainingSeconds / 3600).toString().padStart(2, '0')}:${Math.floor((remainingSeconds % 3600) / 60).toString().padStart(2, '0')}:${(remainingSeconds % 60).toString().padStart(2, '0')}`;

  const commitSize = () => {
    const match = sizeInput.match(/^\s*(\d+)\s*[x×]\s*(\d+)\s*$/i);
    if (match) {
      const cols = Math.max(40, Math.min(240, parseInt(match[1], 10)));
      const rows = Math.max(10, Math.min(80, parseInt(match[2], 10)));
      onTermSizeChange(cols, rows);
    }
    setEditingSize(false);
  };

  return (
    <>
      {showHelp && <HelpDialog onClose={() => setShowHelp(false)} />}
      {showUSB && <USBForwardDialog onClose={() => setShowUSB(false)} />}
      {showDisplay && <Dialog title="Terminal display" subtitle="Appearance, starting size and behavior for your terminals" onClose={() => setShowDisplay(false)} width={520}>
        <div className="toolbar-options">
        {activePane === 'terminals' && (
          <div style={styles.fontControls}>
            <button
              style={styles.iconBtn}
              onClick={() => onFontSizeChange(Math.max(8, fontSize - 1))}
              title="Decrease font size"
            >
              A-
            </button>
            <span style={styles.fontSize}>{fontSize}px</span>
            <button
              style={styles.iconBtn}
              onClick={() => onFontSizeChange(Math.min(32, fontSize + 1))}
              title="Increase font size"
            >
              A+
            </button>
          </div>
        )}

        {activePane === 'terminals' && themes.length > 0 && onGlobalThemeChange && (
          <select
            style={styles.themeSelect}
            value={globalTheme ?? ''}
            onChange={e => onGlobalThemeChange(e.target.value || null)}
            title="Global terminal theme (per-session override available on each tile)"
          >
            <option value="">Default</option>
            {themes.map(t => (
              <option key={t.name} value={t.name}>{t.name}</option>
            ))}
          </select>
        )}

        {activePane === 'terminals' && !remoteServersActive && (
          <div style={styles.termSizeControls}>
            <button
              style={styles.iconBtn}
              onClick={() => onTermSizeChange(Math.max(40, termCols - 10), termRows)}
              title="Decrease columns"
            >
              C-
            </button>
            {editingSize ? (
              <input
                ref={sizeInputRef}
                value={sizeInput}
                onChange={e => setSizeInput(e.target.value)}
                onBlur={commitSize}
                onKeyDown={e => {
                  if (e.key === 'Enter') commitSize();
                  if (e.key === 'Escape') setEditingSize(false);
                }}
                style={{ ...styles.termSize, background: '#0d0d1a', border: '1px solid #7c6af7', borderRadius: 2, color: '#fff', outline: 'none', width: 70, textAlign: 'center', padding: '0 4px' }}
              />
            ) : (
              <span
                style={{ ...styles.termSize, cursor: 'pointer' }}
                onClick={() => { setSizeInput(`${termCols}x${termRows}`); setEditingSize(true); setTimeout(() => sizeInputRef.current?.select(), 0); }}
                title="Click to set size (e.g. 120x40)"
              >{termCols}×{termRows}</span>
            )}
            <button
              style={styles.iconBtn}
              onClick={() => onTermSizeChange(Math.min(240, termCols + 10), termRows)}
              title="Increase columns"
            >
              C+
            </button>
            <button
              style={styles.iconBtn}
              onClick={() => onTermSizeChange(termCols, Math.max(10, termRows - 5))}
              title="Decrease rows"
            >
              R-
            </button>
            <button
              style={styles.iconBtn}
              onClick={() => onTermSizeChange(termCols, Math.min(80, termRows + 5))}
              title="Increase rows"
            >
              R+
            </button>
          </div>
        )}

        {!remoteServersActive && <>
        <button
          style={{
            ...styles.broadcastBtn,
            background: globalAutoScroll ? '#1a3a2a' : '#1a1a3a',
            color: globalAutoScroll ? '#50fa7b' : '#aaa',
            borderColor: globalAutoScroll ? '#50fa7b' : '#333366',
          }}
          onMouseDown={e => e.preventDefault()}
          onClick={() => onGlobalAutoScrollChange(!globalAutoScroll)}
          title={globalAutoScroll ? 'Auto-scroll: ON — terminals follow output' : 'Auto-scroll: OFF — terminals stay in place'}
        >
          {globalAutoScroll ? 'Auto-scroll: ON' : 'Auto-scroll: OFF'}
        </button>
        <button
          style={{
            ...styles.broadcastBtn,
            background: globalLock ? '#3a2a1a' : '#1a1a3a',
            color: globalLock ? '#e8a030' : '#aaa',
            borderColor: globalLock ? '#e8a030' : '#333366',
          }}
          onMouseDown={e => e.preventDefault()}
          onClick={() => onGlobalLockChange(!globalLock)}
          title={globalLock ? 'Lock: ON — protects terminals from accidental removal' : 'Lock: OFF — windows can be closed'}
        >
          {globalLock ? '\ud83d\udd12 Locked' : '\ud83d\udd13 Unlocked'}
        </button>
        </>}
        </div>
      </Dialog>}
      {showOptions && <Dialog title="More" subtitle="Host tools and your account" onClose={() => setShowOptions(false)} width={520}>
        <div className="toolbar-options">
          <button style={styles.iconBtn} onClick={() => setShowUSB(true)} title="Set up USB redirection" aria-label="USB redirection">USB redirection</button>
          {onShowIntegrations && <button style={styles.iconBtn} onClick={() => { setShowOptions(false); onShowIntegrations(); }} title="Optional MAC service and Hermes sessions">MAC / Hermes</button>}
          {canManageSettings && <MacPermissions compact />}
        <div style={{
          ...styles.modeBadge,
          background: secureMode ? '#1a3a2a' : '#3a2a0a',
          borderColor: secureMode ? '#2a6a4a' : '#8a6a0a',
          color: secureMode ? '#4aaa6a' : '#caaa4a',
        }}>
          {secureMode ? 'Secure' : 'Trusted'}
        </div>

        {auth.isAuthenticated && auth.authStatus?.mode !== 'none' && (
          <>
            {remainingLabel && (
              <span style={styles.sessionTimer} title="Time remaining in this login session">
                Session {remainingLabel}
              </span>
            )}
            <button
              style={styles.iconBtn}
              onClick={() => auth.refreshSession().catch(() => {})}
              disabled={auth.isRefreshing}
              title="Refresh login session"
            >
              {auth.isRefreshing ? 'Refreshing...' : 'Refresh session'}
            </button>
            {currentUser && <span style={styles.userBadge}>{currentUser}</span>}
            {auth.isAdmin && (
              <button style={styles.iconBtn} onClick={onManageUsers} title="Add or remove accounts">
                Users
              </button>
            )}
            <button style={styles.iconBtn} onClick={auth.logout} title="Sign out">
              Sign out
            </button>
          </>
        )}
        <button style={styles.helpBtn} onClick={() => setShowHelp(true)} title="Usage help">?</button>
        {hostSwitchContext && (
          <div style={styles.hostSwitcher} data-testid="host-switcher" aria-label="Switch WebMux host">
            {hostSwitchContext.hosts.map(host => (
              host.id === hostSwitchContext.currentId ? (
                <span
                  key={host.id}
                  style={{ ...styles.hostSwitchButton, ...styles.hostSwitchCurrent }}
                  data-testid="host-switch-current"
                  title={`${host.label ?? host.id} is the current host`}
                >
                  {host.label ?? host.id}
                </span>
              ) : (
                <a
                  key={host.id}
                  href={host.href}
                  style={styles.hostSwitchButton}
                  data-testid="host-switch-link"
                  title={`Open ${host.label ?? host.id}`}
                >
                  {host.label ?? host.id}
                </a>
              )
            ))}
          </div>
        )}
        </div>
      </Dialog>}
      <div className="webmux-topbar" style={styles.bar}>
        <div style={styles.left}>
          <span style={styles.logo}>{'\u25a6'} {appName.toLowerCase() === 'webmux' ? 'WebMux' : appName}</span>
          <button type="button" style={styles.iconBtn} disabled={creatingTerminal}
            title="Open a localhost terminal in the next available workspace slot"
            onClick={() => {
              if (creatingTerminalRef.current) return;
              creatingTerminalRef.current = true;
              setCreatingTerminal(true);
              setTerminalError('');
              void api.createSession({ transport: 'local', hostname: 'localhost', username: '', row: 0, col: 0 })
                .then(session => {
                  try { sessionStorage.setItem('webmux-focused-session', session.id); } catch { /* Navigation also uses the live event. */ }
                  setActivePane('terminals');
                  window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: session.id } }));
                })
                .catch(error => setTerminalError(`Could not open localhost terminal: ${String(error)}`))
                .finally(() => { creatingTerminalRef.current = false; setCreatingTerminal(false); });
            }}>{creatingTerminal ? 'Opening terminal…' : '+ New Terminal'}</button>
          {terminalError && <span role="alert">{terminalError} <button type="button" onClick={() => setTerminalError('')}>Dismiss</button></span>}
          <div id="webmux-session-navigation" style={{ display: 'contents' }} />
          {onToggleStatistics && <button type="button" className="panel-toggle" aria-pressed={statisticsVisible} aria-expanded={statisticsVisible} aria-controls="webmux-statistics" onClick={onToggleStatistics} title={statisticsVisible ? 'Hide resources' : 'Show resources'}>
            <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true"><path d="M2 14V8h3v6M7 14V3h3v11M12 14V6h3v8" /></svg> Resources
          </button>}
          {operating.coordinator && onToggleReviewer && <button type="button" className="panel-toggle" aria-pressed={reviewerVisible}
            aria-expanded={reviewerVisible} aria-controls="webmux-reviewer" onClick={onToggleReviewer}
            title="Show or hide steering. The independent reviewer continues monitoring and steering while hidden.">
            <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-hidden="true"><circle cx="8" cy="8" r="6"/><path d="m10 5-1 4-3 2 1-4z"/></svg> Steering
          </button>}
          {canManageSettings && onManageServers && <div className="cluster-controls" role="group" aria-label="WebMux cluster">
            <span>Cluster</span>
            {serverSelector}
            {onAddServer && <button style={styles.iconBtn} onClick={onAddServer}>Add server</button>}
            <button style={styles.iconBtn} onClick={onManageServers} title="Manage server connections, automatic coordination and incoming access grants">Manage servers</button>
            {onRefreshServers && <button style={styles.iconBtn} disabled={refreshingServers} onClick={() => {
              setRefreshingServers(true);
              // The application displays directory errors beside the workspace.
              void onRefreshServers().catch(() => {}).finally(() => setRefreshingServers(false));
            }}>{refreshingServers ? 'Refreshing servers…' : 'Refresh servers'}</button>}
          </div>}
        <button
          onClick={() => setActivePane('terminals')}
          style={{
            background: activePane === 'terminals' ? '#7c6af7' : '#1a1a3a',
            color: '#fff',
            border: '1px solid #333366',
            borderRadius: 4,
            padding: '4px 12px',
            cursor: 'pointer',
            fontSize: 13,
          }}
        >
          Terminals
        </button>
        <button
          onClick={() => setActivePane('desktops')}
          style={{
            background: activePane === 'desktops' ? '#5a9af7' : '#1a1a3a',
            color: '#fff',
            border: '1px solid #333366',
            borderRadius: 4,
            padding: '4px 12px',
            cursor: 'pointer',
            fontSize: 13,
          }}
        >
          Desktops
        </button>
        {agentDefinitions.length > 0 && combinedAgentPane && (
          <button
            onClick={() => setActivePane('agents')}
            style={{
              background: activePane === 'agents' ? '#4aaa6a' : '#1a1a3a',
              color: '#fff',
              border: '1px solid #333366',
              borderRadius: 4,
              padding: '4px 12px',
              cursor: 'pointer',
              fontSize: 13,
            }}
          >
            Agents
          </button>
        )}
        {agentDefinitions.length > 0 && !combinedAgentPane && agentDefinitions.map(definition => (
          <button
            key={definition.id}
            onClick={() => setActivePane(definition.workspace)}
            style={{
              background: activePane === definition.workspace ? '#4aaa6a' : '#1a1a3a',
              color: '#fff',
              border: '1px solid #333366',
              borderRadius: 4,
              padding: '4px 12px',
              cursor: 'pointer',
              fontSize: 13,
            }}
          >
            {definition.plural_label}
          </button>
        ))}

          <span aria-label="Current operating mode" title={operating.error || 'Choose the server operating mode in Settings'} style={{ fontSize: 11, color: '#a9bec7', padding: '0 6px' }}>{operating.value ? operating.coordinator ? 'Agent coordinator' : 'Terminal mode' : 'Mode unverified'}</span>
          {canManageSettings && operating.coordinator && <button style={{ ...styles.iconBtn, background: activePane === 'coordination' ? '#7c6af7' : '#1a1a3a' }} aria-pressed={activePane === 'coordination'} onClick={() => setActivePane('coordination')}>Coordination</button>}
        </div>
        <div style={styles.right}>
          {activePane === 'terminals' && !remoteServersActive && <>
        <button
          style={{
            ...styles.broadcastBtn,
            background: broadcastMode ? '#e8a030' : '#1a1a3a',
            color: broadcastMode ? '#000' : '#aaa',
            borderColor: broadcastMode ? '#e8a030' : '#333366',
          }}
          onMouseDown={e => e.preventDefault()}
          onClick={() => setBroadcastMode(!broadcastMode)}
          title={broadcastMode ? 'Type to All: ON — choose recipients above the grid' : 'Type to All: OFF — input goes to focused pane only'}
        >
          {broadcastMode ? 'Type to All: ON' : 'Type to All'}
        </button>

            <button style={styles.iconBtn} onClick={() => setShowDisplay(true)}>Display</button>
          </>}
          {canManageSettings && (
            <button
              style={styles.settingsBtn}
              onClick={onManageSettings}
              title="Application settings"
              aria-label="Settings"
            >
              <span aria-hidden="true">⚙</span>
            </button>
          )}
          <button style={styles.iconBtn} onClick={() => setShowOptions(true)}>More</button>
        </div>
      </div>
    </>
  );
}

const styles: Record<string, React.CSSProperties> = {
  bar: {
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'space-between',
    minHeight: 44,
    background: '#12122a',
    borderBottom: '1px solid #333366',
    padding: '0 16px',
    flexShrink: 0,
    zIndex: 100,
    gap: 8,
    minWidth: 0,
    overflowX: 'auto',
    overflowY: 'hidden',
    WebkitOverflowScrolling: 'touch',
  },
  left: {
    display: 'flex',
    alignItems: 'center',
    gap: 8,
    flex: '0 0 auto',
  },
  logo: {
    fontSize: 16,
    fontWeight: 700,
    color: '#7c6af7',
    letterSpacing: 1,
  },
  settingsBtn: {
    border: '1px solid #44446a',
    borderRadius: 4,
    padding: '4px 9px',
    minWidth: 36,
    minHeight: 32,
    background: '#20203b',
    color: '#d8d8e8',
    cursor: 'pointer',
    fontSize: 20,
    lineHeight: 1.1,
  },
  broadcastBtn: {
    border: '1px solid',
    borderRadius: 4,
    padding: '5px 12px',
    fontSize: 12,
    fontWeight: 600,
    cursor: 'pointer',
    transition: 'background 0.15s, color 0.15s, border-color 0.15s',
  },
  right: {
    display: 'flex',
    alignItems: 'center',
    gap: 12,
    flex: '0 0 auto',
  },
  fontControls: {
    display: 'flex',
    alignItems: 'center',
    gap: 4,
  },
  iconBtn: {
    background: '#1a1a3a',
    border: '1px solid #333366',
    borderRadius: 4,
    padding: '4px 8px',
    color: '#aaa',
    fontSize: 12,
    cursor: 'pointer',
  },
  attentionBadge: {
    display: 'inline-block',
    minWidth: 16,
    marginLeft: 5,
    padding: '0 4px',
    borderRadius: 8,
    background: '#a2783e',
    color: '#fff4d0',
    fontSize: 10,
    fontWeight: 700,
    textAlign: 'center',
  },
  fontSize: {
    color: '#aaa',
    fontSize: 12,
    minWidth: 36,
    textAlign: 'center',
  },
  termSizeControls: {
    display: 'flex',
    alignItems: 'center',
    gap: 4,
  },
  themeSelect: {
    background: '#1a1a3a',
    color: '#aaa',
    border: '1px solid #333366',
    borderRadius: 4,
    fontSize: 12,
    padding: '3px 6px',
    cursor: 'pointer',
    maxWidth: 140,
  },
  termSize: {
    color: '#aaa',
    fontSize: 12,
    minWidth: 48,
    textAlign: 'center',
    fontFamily: 'var(--webmux-mono-font)',
  },
  modeBadge: {
    border: '1px solid',
    borderRadius: 4,
    padding: '3px 8px',
    fontSize: 11,
    fontWeight: 600,
    letterSpacing: 0.3,
  },
  userBadge: {
    color: '#7c6af7',
    fontSize: 12,
    fontWeight: 600,
  },
  sessionTimer: {
    color: '#aaa',
    fontFamily: 'var(--webmux-mono-font)',
    fontSize: 12,
    whiteSpace: 'nowrap',
  },
  helpBtn: {
    background: '#1a1a3a',
    border: '1px solid #333366',
    borderRadius: '50%',
    width: 22,
    height: 22,
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'center',
    color: '#7c6af7',
    fontSize: 13,
    fontWeight: 700,
    cursor: 'pointer',
    flexShrink: 0,
    padding: 0,
    lineHeight: 1,
  },
  hostSwitcher: {
    display: 'flex',
    alignItems: 'center',
    gap: 4,
    borderLeft: '1px solid #333366',
    paddingLeft: 8,
  },
  hostSwitchButton: {
    background: '#1a1a3a',
    border: '1px solid #333366',
    borderRadius: 4,
    color: '#aaa',
    fontSize: 11,
    fontWeight: 600,
    lineHeight: 1,
    padding: '4px 7px',
    textDecoration: 'none',
    whiteSpace: 'nowrap',
  },
  hostSwitchCurrent: {
    background: '#1f3f2c',
    borderColor: '#4aaa6a',
    color: '#f2fff5',
  },
};
