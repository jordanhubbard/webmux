import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { GraphicsWorkspace } from '@frontend/components/GraphicsWorkspace';
import { VncViewer } from '@frontend/components/VncViewer';
import { VncFullscreen } from '@frontend/components/VncFullscreen';
import { api } from '@frontend/utils/api';
import type { RdpSession, VncSession } from '@frontend/types';

type DesktopSession = VncSession | RdpSession;
type Protocol = DesktopSession['kind'];

vi.mock('@frontend/utils/api', () => ({
  api: {
    getHosts: vi.fn(), getVncSessions: vi.fn(), getRdpSessions: vi.fn(),
    createVncSession: vi.fn(), createRdpSession: vi.fn(),
    deleteVncSession: vi.fn(), deleteRdpSession: vi.fn(),
    reconnectVncSession: vi.fn(), reconnectRdpSession: vi.fn(),
    moveVncSession: vi.fn(), moveRdpSession: vi.fn(),
  },
}));

// Keep the shipped workspace, dialogs and tiles; isolate native viewer transports.
vi.mock('@frontend/components/VncViewer', () => ({
  VncViewer: vi.fn(({ sessionId }: { sessionId: string }) => <div data-testid={`viewer-${sessionId}`} />),
}));
vi.mock('@frontend/components/RdpViewer', () => ({
  RdpViewer: ({ sessionId }: { sessionId: string }) => <div data-testid={`viewer-${sessionId}`} />,
}));
vi.mock('@frontend/components/VncFullscreen', () => ({
  VncFullscreen: vi.fn(({ onBack, onDisconnect }: { onBack: () => void; onDisconnect: () => void }) => (
    <div data-testid="vnc-fullscreen"><button onClick={onBack}>Back</button><button onClick={onDisconnect}>Disconnect</button></div>
  )),
}));
vi.mock('@frontend/components/RdpFullscreen', () => ({
  RdpFullscreen: ({ onBack, onDisconnect }: { onBack: () => void; onDisconnect: () => void }) => (
    <div data-testid="rdp-fullscreen"><button onClick={onBack}>Back</button><button onClick={onDisconnect}>Disconnect</button></div>
  ),
}));

function session(kind: Protocol, id: string, overrides: Partial<DesktopSession> = {}): DesktopSession {
  const common = {
    id, owner: 'testuser', host_id: '', hostname: `${id}.example.com`, row: 0, col: 0,
    state: 'connected' as const, created_at: '', updated_at: '', title: id, persistent: true,
  };
  return kind === 'vnc'
    ? { ...common, kind, vnc_port: 5900, ...overrides } as VncSession
    : { ...common, kind, rdp_port: 3389, rdp_username: 'alice', rdp_domain: '', ...overrides } as RdpSession;
}

function inventory(sessions: DesktopSession[]) {
  vi.mocked(api.getVncSessions).mockResolvedValue(sessions.filter((value): value is VncSession => value.kind === 'vnc'));
  vi.mocked(api.getRdpSessions).mockResolvedValue(sessions.filter((value): value is RdpSession => value.kind === 'rdp'));
}

function cell(id: string): HTMLElement {
  return screen.getByTestId(`viewer-${id}`).closest<HTMLElement>('[data-desktop-session]')!;
}

function expectPosition(id: string, row: number, col: number) {
  expect(cell(id).style.gridRow).toBe(String(row + 1));
  expect(cell(id).style.gridColumn).toBe(String(col + 1));
}

async function chooseProtocol(kind: Protocol, row = 0, col = 0) {
  fireEvent.click(await screen.findByTestId(`add-cell-${row}-${col}`));
  const picker = screen.getByRole('dialog', { name: 'Add Graphics Session' });
  fireEvent.click(within(picker).getByRole('button', { name: new RegExp(kind.toUpperCase()) }));
  return screen.getByRole('dialog', { name: `Connect to ${kind.toUpperCase()} Desktop` });
}

function dragTo(sourceId: string, target: DesktopSession) {
  // jsdom has no layout. Supply the grid origin and drag to the target cell center.
  vi.spyOn(cell(sourceId).parentElement!, 'getBoundingClientRect').mockReturnValue({ left: 100, top: 50 } as DOMRect);
  fireEvent.mouseDown(within(cell(sourceId)).getByTitle(sourceId), { button: 0, clientX: 120, clientY: 70 });
  fireEvent.mouseMove(document, { clientX: 100 + 8 + target.col * 328 + 160, clientY: 50 + 8 + target.row * 276 + 134 });
  fireEvent.mouseUp(document);
}

const move = (kind: Protocol) => kind === 'vnc' ? api.moveVncSession : api.moveRdpSession;

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(api.getHosts).mockResolvedValue([]);
  inventory([]);
  vi.mocked(api.deleteVncSession).mockResolvedValue(undefined);
  vi.mocked(api.deleteRdpSession).mockResolvedValue(undefined);
  vi.mocked(api.moveVncSession).mockResolvedValue({} as VncSession);
  vi.mocked(api.moveRdpSession).mockResolvedValue({} as RdpSession);
});

describe('GraphicsWorkspace lifecycle', () => {
  it('waits for both inventories before displaying the desktop grid', async () => {
    let finish!: (sessions: RdpSession[]) => void;
    vi.mocked(api.getRdpSessions).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
    render(<GraphicsWorkspace />);
    expect(screen.getByText(/Loading sessions/)).toBeVisible();
    finish([]);
    expect(await screen.findByTestId('add-cell-0-0')).toBeVisible();
  });

  it('reports inventory failure instead of hiding it behind an empty grid', async () => {
    vi.mocked(api.getVncSessions).mockRejectedValueOnce(new Error('inventory unavailable'));
    render(<GraphicsWorkspace />);
    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load desktops: Error: inventory unavailable');
  });

  it('renders both protocols, preserves their positions and selects clicked desktops', async () => {
    inventory([session('vnc', 'v1'), session('rdp', 'r1', { row: 1, col: 2 })]);
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-r1');
    expectPosition('v1', 0, 0);
    expectPosition('r1', 1, 2);
    fireEvent.mouseDown(cell('r1'));
    expect(cell('r1')).toHaveAttribute('data-selected', 'true');
    expect(cell('v1')).toHaveAttribute('data-selected', 'false');
  });

  it.each(['vnc', 'rdp'] as const)('can dismiss the picker and cancel the %s dialog without creating a desktop', async kind => {
    render(<GraphicsWorkspace />);
    fireEvent.click(await screen.findByTestId('add-cell-0-0'));
    const picker = screen.getByRole('dialog', { name: 'Add Graphics Session' });
    fireEvent.click(within(picker).getByRole('button', { name: 'Close add graphics session' }));
    expect(screen.queryByRole('dialog')).toBeNull();

    const dialog = await chooseProtocol(kind);
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(api.createVncSession).not.toHaveBeenCalled();
    expect(api.createRdpSession).not.toHaveBeenCalled();
  });

  it('keeps a new VNC password in browser memory for thumbnail and fullscreen views', async () => {
    inventory([session('rdp', 'r1')]);
    vi.mocked(api.createVncSession).mockResolvedValueOnce(session('vnc', 'new-vnc', { col: 1 }) as VncSession);
    const view = render(<GraphicsWorkspace />);
    const dialog = await chooseProtocol('vnc', 0, 1);
    fireEvent.change(within(dialog).getByPlaceholderText('hostname or IP'), { target: { value: 'new-vnc.example.com' } });
    fireEvent.change(within(dialog).getByPlaceholderText('Leave blank if none'), { target: { value: 'browser-only-password' } });
    fireEvent.click(within(dialog).getByRole('button', { name: /^Connect$/ }));
    await screen.findByTestId('viewer-new-vnc');
    expect(api.createVncSession).toHaveBeenCalledWith({ hostname: 'new-vnc.example.com', vnc_port: 5900, vnc_username: undefined, row: 0, col: 1 });
    expect(vi.mocked(VncViewer).mock.calls.slice(-1)[0][0]).toMatchObject({ sessionId: 'new-vnc', vncPassword: 'browser-only-password' });
    fireEvent.doubleClick(screen.getByTestId('viewer-new-vnc'));
    expect(screen.getByTestId('vnc-fullscreen')).toBeVisible();
    expect(vi.mocked(VncFullscreen).mock.calls.slice(-1)[0][0]).toMatchObject({ vncPassword: 'browser-only-password' });
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(screen.getByTestId('viewer-new-vnc')).toBeVisible();
    view.unmount();
    inventory([session('vnc', 'new-vnc')]);
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-new-vnc');
    expect(vi.mocked(VncViewer).mock.calls.slice(-1)[0][0].vncPassword).toBeUndefined();
  });

  it('passes an RDP password to session creation and places the returned desktop', async () => {
    vi.mocked(api.createRdpSession).mockResolvedValueOnce(session('rdp', 'new-rdp') as RdpSession);
    render(<GraphicsWorkspace />);
    const dialog = await chooseProtocol('rdp');
    fireEvent.change(within(dialog).getByPlaceholderText('hostname or IP'), { target: { value: 'new-rdp.example.com' } });
    fireEvent.change(within(dialog).getByPlaceholderText('e.g. Administrator'), { target: { value: 'alice' } });
    fireEvent.change(within(dialog).getByPlaceholderText('Windows password'), { target: { value: 'rdp-password' } });
    fireEvent.click(within(dialog).getByRole('button', { name: /^Connect$/ }));
    await screen.findByTestId('viewer-new-rdp');
    expect(api.createRdpSession).toHaveBeenCalledWith({ hostname: 'new-rdp.example.com', rdp_port: 3389, rdp_username: 'alice', rdp_domain: undefined, rdp_password: 'rdp-password', row: 0, col: 0 });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it.each(['vnc', 'rdp'] as const)('deletes a %s desktop and removes its tile', async kind => {
    inventory([session(kind, 'desktop')]);
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-desktop');
    fireEvent.click(within(cell('desktop')).getByTitle('Close'));
    await waitFor(() => expect(screen.queryByTestId('viewer-desktop')).toBeNull());
    expect(kind === 'vnc' ? api.deleteVncSession : api.deleteRdpSession).toHaveBeenCalledWith('desktop');
  });

  it.each(['vnc', 'rdp'] as const)('keeps a %s desktop visible if deletion fails', async kind => {
    inventory([session(kind, 'desktop')]);
    vi.mocked(kind === 'vnc' ? api.deleteVncSession : api.deleteRdpSession).mockRejectedValueOnce(new Error('delete refused'));
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-desktop');
    fireEvent.click(within(cell('desktop')).getByTitle('Close'));
    expect(await screen.findByRole('alert')).toHaveTextContent('delete refused');
    expect(screen.getByTestId('viewer-desktop')).toBeVisible();
  });

  it.each(['vnc', 'rdp'] as const)('reconnects a %s desktop and applies its updated state', async kind => {
    inventory([session(kind, 'desktop', { state: 'disconnected' })]);
    const updated = session(kind, 'desktop');
    if (kind === 'vnc') vi.mocked(api.reconnectVncSession).mockResolvedValueOnce(updated as VncSession);
    else vi.mocked(api.reconnectRdpSession).mockResolvedValueOnce(updated as RdpSession);
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-desktop');
    fireEvent.click(within(cell('desktop')).getByTitle('Reconnect'));
    await waitFor(() => expect(within(cell('desktop')).queryByTitle('Reconnect')).toBeNull());
    expect(kind === 'vnc' ? api.reconnectVncSession : api.reconnectRdpSession).toHaveBeenCalledWith('desktop');
  });

  it.each(['vnc', 'rdp'] as const)('disconnects a fullscreen %s desktop through its lifecycle API', async kind => {
    inventory([session(kind, 'desktop')]);
    render(<GraphicsWorkspace />);
    fireEvent.doubleClick(await screen.findByTestId('viewer-desktop'));
    expect(screen.getByTestId(`${kind}-fullscreen`)).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
    await waitFor(() => expect(screen.queryByTestId(`${kind}-fullscreen`)).toBeNull());
    expect(kind === 'vnc' ? api.deleteVncSession : api.deleteRdpSession).toHaveBeenCalledWith('desktop');
    expect(screen.queryByTestId('viewer-desktop')).toBeNull();
    expect(await screen.findByTestId('add-cell-0-0')).toBeVisible();
  });
});

describe('GraphicsWorkspace layout persistence', () => {
  it.each([['vnc', 'vnc'], ['rdp', 'rdp'], ['vnc', 'rdp'], ['rdp', 'vnc']] as const)(
    'swaps %s and %s desktops and persists both positions', async (sourceKind, targetKind) => {
      const source = session(sourceKind, 'source', { row: 1, col: 2 });
      const target = session(targetKind, 'target', { row: 3, col: 4 });
      inventory([source, target]);
      render(<GraphicsWorkspace />);
      await screen.findByTestId('viewer-source');
      dragTo('source', target);
      await waitFor(() => expect(move(targetKind)).toHaveBeenLastCalledWith('target', 1, 2));
      expect(move(sourceKind)).toHaveBeenNthCalledWith(1, 'source', 3, 4);
      expect(api.moveVncSession).toHaveBeenCalledTimes(Number(sourceKind === 'vnc') + Number(targetKind === 'vnc'));
      expect(api.moveRdpSession).toHaveBeenCalledTimes(Number(sourceKind === 'rdp') + Number(targetKind === 'rdp'));
      expectPosition('source', 3, 4);
      expectPosition('target', 1, 2);
      expect(api.getVncSessions).toHaveBeenCalledTimes(1);
      expect(api.getRdpSessions).toHaveBeenCalledTimes(1);
    },
  );

  it('reloads both inventories when the first write fails without writing either desktop again', async () => {
    const source = session('rdp', 'source');
    const target = session('vnc', 'target', { col: 1 });
    inventory([source, target]);
    vi.mocked(api.moveRdpSession).mockRejectedValueOnce(new Error('source move refused'));
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-source');
    dragTo('source', target);

    expect(await screen.findByRole('alert')).toHaveTextContent('Could not save layout: Error: source move refused');
    expect(api.getRdpSessions).toHaveBeenCalledTimes(2);
    expect(api.getVncSessions).toHaveBeenCalledTimes(2);
    expect(api.moveRdpSession).toHaveBeenCalledExactlyOnceWith('source', 0, 1);
    expect(api.moveVncSession).not.toHaveBeenCalled();
    await waitFor(() => expectPosition('source', 0, 0));
    expectPosition('target', 0, 1);
  });

  it('compensates a failed second move and reloads authoritative positions for both protocols', async () => {
    const target = session('rdp', 'target', { col: 1 });
    inventory([session('vnc', 'source'), target]);
    vi.mocked(api.moveRdpSession).mockRejectedValueOnce(new Error('target move refused'));
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-source');
    inventory([session('vnc', 'source', { row: 2, col: 3 }), session('rdp', 'target', { row: 4, col: 5 })]);
    dragTo('source', target);
    await waitFor(() => expect(api.getVncSessions).toHaveBeenCalledTimes(2));
    expect(api.moveVncSession).toHaveBeenNthCalledWith(1, 'source', 0, 1);
    expect(api.moveVncSession).toHaveBeenNthCalledWith(2, 'source', 0, 0);
    const [firstMove, undoMove] = vi.mocked(api.moveVncSession).mock.invocationCallOrder;
    expect(firstMove).toBeLessThan(vi.mocked(api.moveRdpSession).mock.invocationCallOrder[0]);
    expect(undoMove).toBeGreaterThan(vi.mocked(api.moveRdpSession).mock.invocationCallOrder[0]);
    await waitFor(() => expectPosition('source', 2, 3));
    expectPosition('target', 4, 5);
    expect(screen.getByRole('alert')).toHaveTextContent('target move refused');
  });

  it('reloads saved state even when compensating a partial move also fails', async () => {
    const target = session('rdp', 'target', { col: 1 });
    inventory([session('vnc', 'source'), target]);
    vi.mocked(api.moveVncSession).mockResolvedValueOnce({} as VncSession).mockRejectedValueOnce(new Error('undo refused'));
    vi.mocked(api.moveRdpSession).mockRejectedValueOnce(new Error('target refused'));
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-source');
    inventory([session('vnc', 'source', { row: 1, col: 2 }), target]);
    dragTo('source', target);
    await waitFor(() => expectPosition('source', 1, 2));
    expect(screen.getByRole('alert')).toHaveTextContent('Move partially saved; rollback failed');
  });

  it('reports an authoritative reload failure instead of claiming the layout was restored', async () => {
    const target = session('rdp', 'target', { col: 1 });
    inventory([session('vnc', 'source'), target]);
    vi.mocked(api.moveRdpSession).mockRejectedValueOnce(new Error('target refused'));
    render(<GraphicsWorkspace />);
    await screen.findByTestId('viewer-source');
    vi.mocked(api.getRdpSessions).mockRejectedValueOnce(new Error('reload refused'));
    dragTo('source', target);
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('Could not reload saved layout. Reload the page before moving more sessions.'));
  });
});
