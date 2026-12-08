import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SettingsDialog } from '@frontend/components/SettingsDialog';
import { api } from '@frontend/utils/api';

vi.mock('@frontend/utils/api', () => ({
  api: {
    getConfig: vi.fn(),
    getMigrationPolicy: vi.fn().mockResolvedValue({allow_source:false,allow_receive:false,automatic:false,peers:[],validation_policies:[],revision:'m1',managed_linux_supported:false,path:'config/handoff.yaml'}),
    updateMigrationPolicy: vi.fn(),
    getEvaluatorGuidance: vi.fn().mockResolvedValue({content:'# Skills',revision:'g1',path:'config/AGENTS.md',default_content:'# Starter skills'}),
    updateEvaluatorGuidance: vi.fn(),
    getClaudeCoordinatorConfig: vi.fn().mockResolvedValue({profile:{version:1,enabled:false,owner:'owner',native_uid:1000,config_directory:'',session_ids:[],allow_advice:false},supported:false,mode_active:false,scope:'conversation_advice',native_version:'2.1.337'}),
 getEvaluatorConfig: vi.fn().mockResolvedValue({version:1,revision:"unconfigured",provider:"",base_url:"",model:"",key_configured:false,configured:false}),
    updateConfig: vi.fn(),
  },
}));

const config = {
  app: {
    name: 'WebMux',
    http_port: 8080,
    https_port: 8443,
    secure_mode: true,
    trusted_http_allowed: false,
    default_term: {
      cols: 80,
      rows: 24,
      font_size: 14,
      font_family: 'ui-monospace, monospace',
    },
    terminal_grid: { max_cols: null, max_rows: 4 },
    session_logging: { enabled: false },
    coordination: { enabled_providers: [] as string[], default_launch_provider: 'webmux' as const, default_view: 'all' as const },
    transport: { prefer_mosh: false, ssh_fallback: true, mosh_server_path: '' },
    ui: { default_pane: 'terminals' },
  },
};

const workspaceOptions = [
  { value: 'terminals', label: 'Terminals' },
  { value: 'desktops', label: 'Desktops' },
];

describe('SettingsDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    (api.getConfig as ReturnType<typeof vi.fn>).mockResolvedValue(config);
    (api.updateConfig as ReturnType<typeof vi.fn>).mockImplementation(async update => ({
      app: {
        ...config.app,
        ...update.app,
        default_term: { ...config.app.default_term, ...update.app.default_term },
        terminal_grid: { ...config.app.terminal_grid, ...update.app.terminal_grid },
        session_logging: { ...config.app.session_logging, ...update.app.session_logging },
        coordination: { ...config.app.coordination, ...update.app.coordination },
        transport: { ...config.app.transport, ...update.app.transport },
        ui: { ...config.app.ui, ...update.app.ui },
      },
    }));
  });

  it('loads and saves login lifetime independently of browser inactivity', async () => {
    vi.mocked(api.getConfig).mockResolvedValue({ ...config, app: { ...config.app, login_lifetime_minutes: 1440 } });
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={vi.fn()} />);
    const lifetime = await screen.findByLabelText(/^Login lifetime \(minutes\)/);
    expect((lifetime as HTMLInputElement).value).toBe('1440');
    fireEvent.change(lifetime, { target: { value: '2880' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
    await waitFor(() => expect(api.updateConfig).toHaveBeenCalledWith({ app: { login_lifetime_minutes: 2880 } }));
  });

  it('loads persisted settings and enables transcript logging', async () => {
    const onSaved = vi.fn();
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={onSaved} />);

    expect(await screen.findByDisplayValue('WebMux')).toBeDefined();
    const logging = screen.getByRole('checkbox', { name: /Log terminal sessions to disk/ });
    expect((logging as HTMLInputElement).checked).toBe(false);
    fireEvent.click(logging);
    fireEvent.change(screen.getByLabelText('Application name'), { target: { value: 'Operations Mux' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));

    await waitFor(() => {
      expect(api.updateConfig).toHaveBeenCalledWith({
        app: {
          name: 'Operations Mux',
          session_logging: { enabled: true },
        },
      });
      expect(onSaved).toHaveBeenCalledTimes(1);
    });
    expect(await screen.findByText('Settings saved')).toBeDefined();
  });

  it('manages hosted fonts and host switcher entries', async () => {
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={vi.fn()} />);
    await screen.findByDisplayValue('WebMux');

    fireEvent.click(screen.getByRole('button', { name: 'Add font face' }));
    fireEvent.change(screen.getByLabelText('Font 1 family'), { target: { value: 'Fixture Mono' } });
    fireEvent.change(screen.getByLabelText('Font 1 source'), { target: { value: 'fonts/fixture.woff2' } });
    fireEvent.change(screen.getByLabelText('Font 1 weight'), { target: { value: '400' } });
    fireEvent.click(screen.getByRole('checkbox', { name: /Show configured WebMux hosts/ }));
    fireEvent.change(screen.getByLabelText(/Allowed hostname suffixes/), { target: { value: 'example.com' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add host' }));
    fireEvent.change(screen.getByLabelText('Host 1 ID'), { target: { value: 'lab' } });
    fireEvent.change(screen.getByLabelText('Host 1 label'), { target: { value: 'Lab' } });
    fireEvent.change(screen.getByLabelText('Host 1 hostname'), { target: { value: 'webmux.example.com' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));

    await waitFor(() => expect(api.updateConfig).toHaveBeenCalledWith({
      app: {
        font_faces: [{ family: 'Fixture Mono', source: 'fonts/fixture.woff2', weight: '400' }],
        ui: {
          host_switcher: {
            enabled: true,
            suffixes: ['example.com'],
            hosts: [{ id: 'lab', label: 'Lab', hostname: 'webmux.example.com' }],
          },
        },
      },
    }));
  });

  it('validates terminal dimensions before saving', async () => {
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={vi.fn()} />);
    fireEvent.change(await screen.findByLabelText('Default columns'), { target: { value: '12' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));

    expect(await screen.findByText('Columns must be between 40 and 240')).toBeDefined();
    expect(api.updateConfig).not.toHaveBeenCalled();
  });

  it('describes built-in WebMux coordination', async () => {
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={vi.fn()} />);
    expect(await screen.findByText(/WebMux provides built-in terminal coordination/)).toBeDefined();
    expect(screen.queryByLabelText('Default launch owner')).toBeNull();
    expect(screen.queryByLabelText('External coordinator')).toBeNull();
  });

  it('saves an idle session timeout in whole minutes and clears it back to Never', async () => {
    const onSaved = vi.fn();
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={onSaved} />);
    await screen.findByDisplayValue('WebMux');
    const field = screen.getByLabelText(/Idle session timeout/) as HTMLInputElement;
    expect(field.value).toBe('');
    fireEvent.change(field, { target: { value: '45' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
    await waitFor(() => expect(api.updateConfig).toHaveBeenCalledWith({ app: { ui: { idle_timeout_minutes: 45 } } }));
    expect(await screen.findByText('Settings saved')).toBeDefined();
    expect((screen.getByLabelText(/Idle session timeout/) as HTMLInputElement).value).toBe('45');
    fireEvent.change(screen.getByLabelText(/Idle session timeout/), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
    await waitFor(() => expect(api.updateConfig).toHaveBeenLastCalledWith({ app: { ui: { idle_timeout_minutes: 0 } } }));
  });

  it('rejects a malformed idle session timeout before calling the API', async () => {
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={vi.fn()} />);
    await screen.findByDisplayValue('WebMux');
    for (const bad of ['abc', '1.5', '-3', '0', '10081']) {
      fireEvent.change(screen.getByLabelText(/Idle session timeout/), { target: { value: bad } });
      fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
      expect(await screen.findByText(/Idle session timeout must be/)).toBeDefined();
    }
    expect(api.updateConfig).not.toHaveBeenCalled();
  });

  it('reports save errors without closing the dialog', async () => {
    (api.updateConfig as ReturnType<typeof vi.fn>).mockRejectedValue(new Error('Admin privileges required'));
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={vi.fn()} />);
    await screen.findByDisplayValue('WebMux');
    fireEvent.click(screen.getByRole('checkbox', { name: /Log terminal sessions to disk/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));

    expect(await screen.findByText('Admin privileges required')).toBeDefined();
    expect(screen.getByRole('dialog', { name: 'Settings' })).toBeDefined();
  });
  it('saves a custom idle timeout and explicitly restores Never', async () => {
    render(<SettingsDialog workspaceOptions={workspaceOptions} onClose={vi.fn()} onSaved={vi.fn()} />);
    await screen.findByDisplayValue('WebMux');
    expect((screen.getByLabelText(/Idle session timeout/) as HTMLInputElement).value).toBe('');
    fireEvent.change(screen.getByLabelText(/Idle session timeout/), { target: { value: '45' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
    await waitFor(() => expect(api.updateConfig).toHaveBeenCalledWith({ app: { ui: { idle_timeout_minutes: 45 } } }));
    await screen.findByText('Settings saved');
    fireEvent.change(screen.getByLabelText(/Idle session timeout/), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }));
    await waitFor(() => expect(api.updateConfig).toHaveBeenLastCalledWith({ app: { ui: { idle_timeout_minutes: 0 } } }));
  });

});
