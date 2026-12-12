import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, act, fireEvent } from '@testing-library/react';

// Mock useAuth before importing App
const mockAuth = {
  isAuthenticated: false,
  isLoading: true,
  authStatus: null as { mode: string; bootstrap_required: boolean } | null,
  error: null as string | null,
  username: null as string | null,
  isAdmin: false,
  sessionExpiresAt: null as number | null,
  sessionExpired: false,
  isRefreshing: false,
  login: vi.fn(),
  bootstrap: vi.fn(),
  refreshSession: vi.fn(),
  logout: vi.fn(),
};

vi.mock('@frontend/hooks/useAuth', () => ({
  useAuth: () => mockAuth,
}));

vi.mock('@frontend/utils/api', () => ({
  api: {
    getStatistics: vi.fn().mockResolvedValue({nodes:[],observed_at:new Date().toISOString()}),
    getMigrationPolicy: vi.fn().mockResolvedValue({allow_source:false,allow_receive:false,automatic:false,peers:[],validation_policies:[],revision:'fixture-policy',managed_linux_supported:false,path:'config/handoff.yaml'}),
    getOperatingMode: vi.fn().mockResolvedValue({contract:'webmux-operation-mode/v1',mode:'coordinator',revision:'fixture',terminal_services:true,model_required:true,model_connection:'not_configured'}),
    getEvaluator: vi.fn().mockResolvedValue({mission:'fixed mission',status:'blocked',blocker_code:'not_configured',blocker:'Configure model connection in Settings',provider:'',model:'',entries:[],omitted:0,calls_this_hour:0}),
    getEvaluatorGuidance: vi.fn().mockResolvedValue({content:'# Fixture steering skills',revision:'fixture-guidance',path:'config/AGENTS.md',default_content:'# Fixture steering skills'}),
    getEvaluatorConfig: vi.fn().mockResolvedValue({model_calls_per_hour:6,resume_paused_goals:false,version:1,revision:'unconfigured',provider:'',base_url:'',model:'',configured:false,key_configured:false}),
    getClaudeCoordinatorConfig: vi.fn().mockResolvedValue({profile:{version:1,enabled:false,owner:'owner',native_uid:1000,config_directory:'',session_ids:[],allow_advice:false},supported:false,mode_active:false,scope:'conversation_advice',native_version:'2.1.337'}),
    getServers: vi.fn().mockResolvedValue({ version: 1, servers: [{ id: 'local', name: 'WebMux' }] }),
    getMacBridge: vi.fn().mockResolvedValue({ contract: 'webmux.mac.bridge.v1', discovered: false, enabled: false, personalities: [] }),
    getPeerMacBridge: vi.fn().mockResolvedValue({ contract: 'webmux.mac.bridge.v1', discovered: false, enabled: false, personalities: [] }),
    getMacSetup: vi.fn().mockResolvedValue({ status: { supported: false } }),
    getConfig: vi.fn().mockResolvedValue({
      app: {
        name: 'webmux',
        http_port: 8080,
        https_port: 8443,
        secure_mode: false,
        trusted_http_allowed: true,
        default_term: { cols: 80, rows: 24, font_size: 14 },
      },
    }),
    getSessions: vi.fn().mockResolvedValue([]),
    getCoordination: vi.fn().mockResolvedValue({ agents: [], messages: [] }),
	getClients: vi.fn().mockResolvedValue([]),
    getHosts: vi.fn().mockResolvedValue([]),
    getKeys: vi.fn().mockResolvedValue([]),
    getAuthStatus: vi.fn().mockResolvedValue({ mode: 'none', bootstrap_required: false }),
    updateConfig: vi.fn().mockResolvedValue({}),
    getAllAgentSessions: vi.fn().mockResolvedValue([]),
    getAgentSessions: vi.fn().mockResolvedValue([]),
    attachAgentSession: vi.fn(),
    createAgentScratch: vi.fn(),
    deleteSession: vi.fn(),
  },
}));

// Mock Terminal
vi.mock('@frontend/components/Terminal', () => ({
  Terminal: () => <div>Terminal Mock</div>,
}));

// GraphicsWorkspace pulls in @novnc/novnc and guacamole-common-js which use
// ESM top-level await incompatible with Vitest's Node.js loader; mock it out.
vi.mock('@frontend/components/GraphicsWorkspace', () => ({
  GraphicsWorkspace: () => <div>GraphicsWorkspace Mock</div>,
}));

import App from '@frontend/App';
import { api } from '@frontend/utils/api';

const defaultConfig = {
  app: {
    name: 'webmux',
    http_port: 8080,
    https_port: 8443,
    secure_mode: false,
    trusted_http_allowed: true,
    default_term: { cols: 80, rows: 24, font_size: 14 },
    terminal_grid: { max_cols: null, max_rows: null },
    ui: {
      default_pane: 'terminals',
      host_switcher: { enabled: false, suffixes: [], hosts: [] },
    },
    agents: {
      enabled: false,
      combined_pane: true,
      disable_in_multi_user_mode: true,
      definitions: [],
    },
  },
};

const mockSession = {
  kind: 'terminal' as const,
  minimized: false,
  id: 's1',
  owner: 'u1',
  transport: 'ssh' as const,
  host_id: '',
  hostname: 'h1',
  username: 'u1',
  key_id: '',
  cols: 80,
  rows: 24,
  row: 0,
  col: 0,
  port: 22,
  state: 'connected' as const,
  created_at: '',
  updated_at: '',
  title: 'u1@h1',
  persistent: true,
};

describe('App', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem('webmux-reviewer-visible');
 vi.mocked(api.getOperatingMode).mockResolvedValue({contract:"webmux-operation-mode/v1",mode:"coordinator",revision:"fixture",terminal_services:true,model_required:true,model_connection:"not_configured"});
    document.documentElement.style.removeProperty('--webmux-mono-font');
    (api.getConfig as ReturnType<typeof vi.fn>).mockResolvedValue(defaultConfig);
    (api.getSessions as ReturnType<typeof vi.fn>).mockResolvedValue([]);
    mockAuth.isAuthenticated = false;
    mockAuth.isLoading = true;
    mockAuth.authStatus = null;
    mockAuth.error = null;
    mockAuth.sessionExpiresAt = null;
    mockAuth.sessionExpired = false;
  });

  it('shows loading state', async () => {
    render(<App />);
    expect(screen.getByText('Loading...')).toBeDefined();
    // Let pending effects settle to avoid act() warnings.
    await act(async () => {});
  });

  it('shows login page when not authenticated', async () => {
    mockAuth.isLoading = false;
    mockAuth.authStatus = { mode: 'local', bootstrap_required: false };
    render(<App />);
    expect(screen.getByText('WebMux')).toBeDefined();
    expect(screen.getByRole('button', { name: /sign in/i })).toBeDefined();
    // Let pending effects settle to avoid act() warnings.
    await act(async () => {});
  });

  it('shows workspace when authenticated', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    render(<App />);
    await waitFor(() => {
      expect(screen.getAllByText('Click to add a session')[0]).toBeDefined();
    });
  });

  it('hides and restores the mounted reviewer without changing server configuration', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    const mounted = render(<App />);
    fireEvent.click(await screen.findByRole('button', { name: 'Steering' }));
    const reviewer = await screen.findByRole('region', { name: 'Independent evaluator' });
    const question = screen.getByLabelText('Ask about the review');
    fireEvent.change(question, { target: { value: 'Explain the latest steering' } });
    fireEvent.click(screen.getByRole('button', { name: 'Steering' }));
    expect(reviewer).not.toBeVisible();
    expect(reviewer).toBeInTheDocument();
    expect(document.getElementById('webmux-reviewer')).toHaveAttribute('hidden');
    expect(localStorage.getItem('webmux-reviewer-visible')).toBe('false');
    expect(screen.getByRole('button', { name: 'Steering' })).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(screen.getByRole('button', { name: 'Steering' }));
    expect(reviewer).toBeVisible();
    expect(screen.getByLabelText('Ask about the review')).toBe(question);
    expect(question).toHaveValue('Explain the latest steering');
    expect(api.updateConfig).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Steering' }));
    mounted.unmount();
    render(<App />);
    await screen.findByRole('button', { name: 'Steering' });
    expect(screen.queryByRole('region', { name: 'Independent evaluator' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Steering' }));
    expect(screen.getByRole('region', { name: 'Independent evaluator' })).toBeVisible();
  });

  it('keeps polling the reviewer while its pane is hidden', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    vi.useFakeTimers();
    const mounted = render(<App />);
    try {
      await act(async () => {});
      expect(screen.getByRole('button', { name: 'Steering' })).toHaveAttribute('aria-expanded', 'false');
      const calls = vi.mocked(api.getEvaluator).mock.calls.length;
      await act(async () => { await vi.advanceTimersByTimeAsync(15000); });
      expect(vi.mocked(api.getEvaluator).mock.calls.length).toBeGreaterThan(calls);
      expect(screen.queryByRole('region', { name: 'Independent evaluator' })).toBeNull();
      expect(api.updateConfig).not.toHaveBeenCalled();
    } finally { mounted.unmount(); vi.useRealTimers(); }
  });

  it('toggles statistics from the menu without changing or replacing the grid', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    let finishSessions!: (value: Awaited<ReturnType<typeof api.getSessions>>) => void;
    vi.mocked(api.getSessions).mockImplementationOnce(() => new Promise(resolve => { finishSessions = resolve; }));
    render(<App />);
    const button = await screen.findByRole('button', { name: 'Resources' });
    // The toolbar is available while the initial session list is still loading.
    expect(screen.queryAllByText('Click to add a session')).toHaveLength(0);
    await act(async () => { finishSessions([]); });
    const grid = (await screen.findAllByText('Click to add a session'))[0];
    expect(api.getStatistics).not.toHaveBeenCalled();
    fireEvent.click(button);
    expect(screen.getByRole('button', { name: 'Resources' })).toHaveAttribute('aria-expanded', 'true');
    expect(await screen.findByRole('dialog', { name: 'Resources' })).toBeVisible();
    expect(grid).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Resources' }));
    expect(screen.queryByRole('dialog', { name: 'Resources' })).toBeNull();
    expect(grid).toBeVisible();
    expect(api.updateConfig).not.toHaveBeenCalled();
  });

  it('keeps optional MAC/Hermes status out of the grid and opens it from More', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    render(<App />);
    await screen.findByRole('button', { name: 'More' });
    expect(screen.queryByRole('region', { name: 'mac bridge' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'More' }));
    fireEvent.click(screen.getByRole('button', { name: 'MAC / Hermes' }));
    expect(await screen.findByRole('dialog', { name: 'MAC / Hermes' })).toBeVisible();
    expect(screen.getByRole('region', { name: 'mac bridge' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Close mac / hermes panel' }));
    expect(screen.queryByRole('region', { name: 'mac bridge' })).toBeNull();
  });

  it('reveals the local terminal grid for an explicitly opened managed session', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    vi.mocked(api.getSessions).mockResolvedValue([mockSession]);
    render(<App />);
    fireEvent.click(await screen.findByRole('button', { name: 'Desktops' }));
    expect(screen.getByText('GraphicsWorkspace Mock')).toBeVisible();
    fireEvent(window, new CustomEvent('webmux-sessions-changed', { detail: { sessionId: 's1' } }));
    await waitFor(() => expect(screen.getByText('GraphicsWorkspace Mock')).not.toBeVisible());
    expect(screen.getByText('Terminal Mock')).toBeVisible();
    expect(sessionStorage.getItem('webmux-server-view')).toBe('local');
  });

  it('opens coordination on demand and preserves the terminal grid between tabs', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    vi.mocked(api.getCoordination).mockResolvedValue({ enabledProviders: [], defaultLaunchProvider: 'webmux', defaultView: 'all', projects: [], message: 'WebMux provides built-in terminal coordination and agent messaging.' });
    render(<App />);
    await screen.findAllByText('Click to add a session');
    expect(api.getCoordination).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: 'Mac permissions' })).toBeNull();
    fireEvent.click(await screen.findByRole('button', { name: 'Coordination' }));
    expect(await screen.findByRole('heading', { name: 'Coordination' })).toBeVisible();
    expect(screen.getByRole('region', { name: 'Coordination' })).toBeVisible();
    expect(screen.queryByRole('dialog')).toBeNull();
    const mounts = vi.mocked(api.getSessions).mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: 'Terminals' }));
    expect(screen.queryByRole('region', { name: 'Coordination' })).toBeNull();
    expect(screen.getAllByText('Click to add a session')).toHaveLength(4);
    expect(api.getSessions).toHaveBeenCalledTimes(mounts);
  });

  it('keeps terminal services visible and all coordinator UI dormant in terminal mode', async () => {
    mockAuth.isLoading=false;mockAuth.isAuthenticated=true;mockAuth.authStatus={mode:'none',bootstrap_required:false};
    vi.mocked(api.getOperatingMode).mockResolvedValue({contract:'webmux-operation-mode/v1',mode:'terminal',revision:'terminal',terminal_services:true,model_required:false,model_connection:'off'});
    render(<App />);
    await screen.findByText('Terminal mode');
    expect(screen.getAllByText('Click to add a session')).toHaveLength(4);
    expect(screen.queryByRole('region',{name:'Independent evaluator'})).not.toBeInTheDocument();
    expect(screen.queryByRole('button',{name:/^Coordination$/})).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^(Show|Hide) reviewer$/ })).toBeNull();
    expect(api.getEvaluator).not.toHaveBeenCalled();expect(api.getCoordination).not.toHaveBeenCalled();expect(api.getAllAgentSessions).not.toHaveBeenCalled();
    expect(screen.getByRole('button',{name:/^Add server$/})).toBeVisible();
  });

  it('opens application settings from the gear in trusted mode', async ({ onTestFailed }) => {
    const startedAt = performance.now();
    const cpuAtStart = process.cpuUsage();
    const timings: Record<string, { elapsedMs: number; processCpuMs: number }> = {};
    const mark = (phase: string) => {
      const cpu = process.cpuUsage(cpuAtStart);
      timings[phase] = {
        elapsedMs: Math.round(performance.now() - startedAt),
        processCpuMs: Math.round((cpu.user + cpu.system) / 1000),
      };
    };
    onTestFailed(() => {
      mark('failure reported');
      console.error('Settings dialog test timings', JSON.stringify(timings));
    });

    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    render(<App />);
    mark('App rendered');

    const more = await screen.findByRole('button', { name: 'More' });
    mark('More button found');
    fireEvent.click(more);
    mark('More clicked');
    const settings = await screen.findByRole('button', { name: 'Settings' });
    mark('Settings button found');
    fireEvent.click(settings);
    mark('Settings clicked');

    expect(await screen.findByRole('dialog', { name: 'Settings' })).toBeDefined();
    mark('Settings dialog found');
    expect(await screen.findByText('Log terminal sessions to disk')).toBeDefined();
    mark('Settings content found');
  });

  it('shows a blocking timeout dialog and returns to sign in', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'local', bootstrap_required: false };
    mockAuth.sessionExpired = true;
    render(<App />);

    expect(await screen.findByRole('dialog', { name: 'Session timed out' })).toBeDefined();
    fireEvent.click(screen.getByRole('button', { name: 'Return to sign in' }));
    expect(mockAuth.logout).toHaveBeenCalledTimes(1);
  });

  it('hides the Agents pane by default', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };

    render(<App />);

    await waitFor(() => {
      expect(screen.getAllByText('Click to add a session')[0]).toBeDefined();
    });
    expect(screen.queryByText('Agents')).toBeNull();
    expect(api.getAllAgentSessions).not.toHaveBeenCalled();
  });

  it('shows configured Agents pane when app.agents is enabled', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    (api.getConfig as ReturnType<typeof vi.fn>).mockResolvedValue({
      app: {
        ...defaultConfig.app,
        ui: {
          default_pane: 'agents',
          host_switcher: { enabled: false, suffixes: [], hosts: [] },
        },
        agents: {
          enabled: true,
          combined_pane: true,
          disable_in_multi_user_mode: true,
          definitions: [
            {
              id: 'codex',
              label: 'Codex',
              plural_label: 'Codex Sessions',
              badge: 'CODEX',
              tmux_socket: 'codex',
              workspace: 'agent-codex',
              enabled: true,
            },
          ],
        },
      },
    });
    (api.getAllAgentSessions as ReturnType<typeof vi.fn>).mockResolvedValue([]);

    render(<App />);

    await waitFor(() => {
      expect(screen.getByText('Agents')).toBeDefined();
    });
    await waitFor(() => {
      expect(api.getAllAgentSessions).toHaveBeenCalledTimes(1);
    });
    expect(await screen.findByText('No agent sessions')).toBeDefined();
  });

  it('loads config after authentication and applies terminal grid limits', async () => {
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = false;
    mockAuth.authStatus = { mode: 'local', bootstrap_required: false };
    (api.getConfig as ReturnType<typeof vi.fn>).mockResolvedValue({
      app: {
        ...defaultConfig.app,
        terminal_grid: { max_cols: null, max_rows: 1 },
      },
    });
    (api.getSessions as ReturnType<typeof vi.fn>).mockResolvedValue([mockSession]);

    const { rerender } = render(<App />);
    expect(screen.getByRole('button', { name: /sign in/i })).toBeDefined();
    expect(api.getConfig).not.toHaveBeenCalled();

    mockAuth.isAuthenticated = true;
    await act(async () => {
      rerender(<App />);
    });

    await waitFor(() => {
      expect(api.getConfig).toHaveBeenCalledTimes(1);
      expect(screen.getAllByText('u1@h1').length).toBeGreaterThan(0);
    });
    await waitFor(() => {
      expect(screen.getByTestId('add-cell-0-1')).toBeDefined();
      expect(screen.queryByTestId('add-cell-1-0')).toBeNull();
    });
  });

  it('applies configured terminal font family and keeps it when saving font size', async () => {
    const fontStack = '"Test Fixture Mono", Monaco, ui-monospace, Menlo, Consolas, "Liberation Mono", monospace';
    mockAuth.isLoading = false;
    mockAuth.isAuthenticated = true;
    mockAuth.authStatus = { mode: 'none', bootstrap_required: false };
    (api.getConfig as ReturnType<typeof vi.fn>).mockResolvedValue({
      app: {
        ...defaultConfig.app,
        default_term: { cols: 80, rows: 24, font_size: 14, font_family: fontStack },
      },
    });

    render(<App />);

    await waitFor(() => {
      expect(document.documentElement.style.getPropertyValue('--webmux-mono-font')).toBe(fontStack);
    });

    fireEvent.click(screen.getByRole('button', { name: 'Display' }));
    fireEvent.click(screen.getByText('A+'));
    await waitFor(() => {
      expect(api.updateConfig).toHaveBeenCalledWith({
        app: {
          default_term: {
            cols: 80,
            rows: 24,
            font_size: 15,
            font_family: fontStack,
          },
        },
      });
    });
  });
});
