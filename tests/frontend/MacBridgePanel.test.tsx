import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { MacBridgePanel, SessionWindow } from '@frontend/components/MacBridgePanel';
import { macSessionTitle, remoteWindowSessionId } from '@frontend/utils/macSession';
import type { MacBridgeStatus } from '@frontend/utils/macSession';

const mocks = vi.hoisted(() => ({ local: vi.fn(), peer: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: { getMacBridge: mocks.local, getPeerMacBridge: mocks.peer } }));
vi.mock('@frontend/components/Terminal', () => ({ Terminal: ({ sessionId }: { sessionId: string }) => <div data-testid="remote-terminal">{sessionId}</div> }));

const absent: MacBridgeStatus = { contract: 'webmux.mac.bridge.v1', discovered: false, enabled: false, personalities: [] };

beforeEach(() => {
  vi.clearAllMocks();
  mocks.local.mockResolvedValue(absent);
  mocks.peer.mockResolvedValue(absent);
});

describe('mac bridge', () => {
  it('explains reader authorization after successful service discovery', async () => {
    mocks.local.mockResolvedValue({ ...absent, discovered: true, detail: 'mac discovered; a scoped reader connection is required' });
    render(<MacBridgePanel />);
    expect(await screen.findByRole('status')).toHaveTextContent('a scoped reader connection is required');
    expect(screen.getByRole('button', { name: 'Open Hermes session' })).toBeDisabled();
  });

  it('disables mac-only UI when mac is absent', async () => {
    render(<MacBridgePanel />);
    expect(await screen.findByRole('status')).toHaveTextContent('mac not discovered');
    expect(screen.getByRole('button', { name: 'Open Hermes session' })).toBeDisabled();
    expect(screen.queryByRole('region', { name: /mac session/ })).not.toBeInTheDocument();
  });

  it('shows discovered and enabled and opens a Hermes window labeled with the reported personality', async () => {
    mocks.local.mockResolvedValue({
      contract: 'webmux.mac.bridge.v1', discovered: true, enabled: true, host: 'puck.local',
      personalities: [{ id: 'h-rocky', name: 'rocky', host: 'puck.local' }],
    });
    render(<MacBridgePanel />);
    expect(await screen.findByRole('status')).toHaveTextContent('mac discovered and enabled');
    fireEvent.click(screen.getByRole('button', { name: 'Open rocky' }));
    const window = screen.getByRole('region', { name: 'mac session · rocky' });
    expect(window).toHaveTextContent('mac session · rocky');
    expect(window.querySelector('[data-testid="remote-terminal"]')).toHaveTextContent('h-rocky');
  });

  it('uses the personality mac reported instead of the expected host pairing', async () => {
    // Expected result on sparky is natasha. This report says otherwise, and the window must follow the report.
    mocks.local.mockResolvedValue({
      contract: 'webmux.mac.bridge.v1', discovered: true, enabled: true,
      personalities: [{ id: 'h1', name: 'not-natasha', host: 'sparky.local' }],
    });
    render(<MacBridgePanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Open not-natasha' }));
    expect(screen.getByRole('region', { name: macSessionTitle('not-natasha') })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Open natasha' })).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'mac session · natasha' })).not.toBeInTheDocument();
  });

  it('opens a peer webmux session as a remote window', () => {
    render(<SessionWindow sessionId={remoteWindowSessionId('remote', 'same-id')} label="Other host · Builder" onHide={() => {}} />);
    const terminal = screen.getByTestId('remote-terminal');
    expect(terminal).toHaveTextContent('@remote/same-id');
    expect(terminal.textContent).not.toMatch(/persona-instances|mac\/bridge/i);
    expect(screen.getByRole('region', { name: 'Other host · Builder' })).toBeInTheDocument();
  });

  it('opens a remote Hermes session as the same kind of window once mac is enabled', async () => {
    // Expected fleet reports: puck/rocky, sparky/natasha, madmax/bullwinkle.
    const reported: Record<string, string> = { puck: 'rocky', sparky: 'natasha', madmax: 'bullwinkle' };
    mocks.local.mockResolvedValue({ contract: 'webmux.mac.bridge.v1', discovered: true, enabled: true, personalities: [] });
    mocks.peer.mockImplementation(async (id: string) => ({
      contract: 'webmux.mac.bridge.v1', discovered: true, enabled: true,
      personalities: [{ id: `h-${reported[id]}`, name: reported[id] }],
    }));
    render(<MacBridgePanel peers={[
      { id: 'puck', name: 'puck' },
      { id: 'sparky', name: 'sparky' },
      { id: 'madmax', name: 'madmax' },
    ]} />);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Open bullwinkle on madmax' })).toBeEnabled());
    fireEvent.click(screen.getByRole('button', { name: 'Open natasha on sparky' }));
    const window = screen.getByRole('region', { name: 'mac session · natasha' });
    expect(window).toHaveTextContent('mac session · natasha');
    expect(window.querySelector('[data-testid="remote-terminal"]')).toHaveTextContent('@sparky/h-natasha');
    expect(mocks.peer).toHaveBeenCalledWith('sparky');
  });
});

describe('worker MAC connection', () => {
  it('shows a connected worker without offering an unverified Hermes session', async () => {
    mocks.local.mockResolvedValue({ ...absent, discovered: true, connection: 'worker_connected', detail: 'MAC worker Builder: connected to hub; Hermes session attachment is not configured' });
    render(<MacBridgePanel />);
    expect(await screen.findByRole('status')).toHaveTextContent('MAC worker Builder: connected to hub');
    expect(screen.getByRole('button', { name: 'Open Hermes session' })).toBeDisabled();
    expect(screen.queryByRole('region', { name: /mac session/ })).not.toBeInTheDocument();
  });

  it.each([
    ['hub_unavailable', 'MAC hub is unavailable'],
    ['authentication_failed', 'MAC hub authentication failed; renew the dedicated WebMux read credential'],
    ['identity_mismatch', 'MAC worker registration does not match this machine'],
    ['worker_inactive', 'MAC worker is offline, stale or deleted'],
  ])('shows %s separately from missing multicast discovery', async (connection, detail) => {
    mocks.local.mockResolvedValue({ ...absent, connection, detail });
    render(<MacBridgePanel />);
    expect(await screen.findByRole('status')).toHaveTextContent(detail);
    expect(screen.getByRole('button', { name: 'Open Hermes session' })).toBeDisabled();
  });
});
