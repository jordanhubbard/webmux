import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, render, screen, fireEvent, waitFor, within } from '@testing-library/react';
import { forwardRef, useEffect, useImperativeHandle } from 'react';
import { Workspace } from '@frontend/components/Workspace';
import { InputBroadcastProvider, useInputBroadcast } from '@frontend/contexts/InputBroadcastContext';
import { WorkspacePaneProvider } from '@frontend/contexts/WorkspacePaneContext';
import type { Session } from '@frontend/types';

vi.mock('@frontend/utils/api', () => ({
  api: {
    getSessions: vi.fn().mockResolvedValue([]),
    createSession: vi.fn(),
    deleteSession: vi.fn(),
    moveSession: vi.fn().mockResolvedValue(undefined),
    reconnectSession: vi.fn(),
    renameSession: vi.fn(),
    setMinimized: vi.fn().mockResolvedValue(undefined),
    getHosts: vi.fn().mockResolvedValue([]),
    getKeys: vi.fn().mockResolvedValue([]),
    getClients: vi.fn().mockResolvedValue([]),
    getTemplates: vi.fn().mockResolvedValue([]),
    getSessionRecovery: vi.fn().mockResolvedValue({
      session_id: 's1',
      hostname: 'h1',
      transport: 'ssh',
      lifecycle_owner: 'local-shell',
      history: '',
      history_available: false,
      shell_ready: false,
      message: '',
      can_resume_cli: false,
      can_replay: false,
    }),
  },
}));

const terminalMounts = vi.fn();
const terminalFocus = vi.fn();

vi.mock('@frontend/components/Terminal', () => ({
  Terminal: forwardRef(function MockTerminal(
    { sessionId, onFocusGained }: { sessionId: string; onFocusGained?: () => void },
    ref,
  ) {
    const { setFocusedSessionId } = useInputBroadcast();
    useEffect(() => {
      terminalMounts(sessionId);
    }, [sessionId]);
    useImperativeHandle(ref, () => ({
      focus: () => {
        terminalFocus(sessionId);
        setFocusedSessionId(sessionId);
        onFocusGained?.();
      },
      scrollToBottom: vi.fn(),
      scrollPages: vi.fn(),
      isAtBottom: () => true,
      sendInput: vi.fn(),
      pasteInput: vi.fn(),
      uploadFiles: vi.fn(),
      openSearch: vi.fn(),
      copySelection: vi.fn(),
      pasteFromDesktop: vi.fn(),
      toggleTranscript: vi.fn(),
      acknowledgeBrowser: vi.fn(),
    }));
    return (
      <div
        data-testid={`mock-terminal-${sessionId}`}
        data-terminal-session={sessionId}
        onClick={() => {
          setFocusedSessionId(sessionId);
          onFocusGained?.();
        }}
      >
        Terminal {sessionId}
      </div>
    );
  }),
}));

import { api } from '@frontend/utils/api';

const makeSession = (overrides: Partial<Session> = {}): Session => ({
  id: 's1',
  kind: 'terminal',
  owner: 'owner',
  transport: 'ssh',
  host_id: 'h1',
  hostname: 'host1',
  username: 'alice',
  key_id: '',
  cols: 80,
  rows: 24,
  row: 0,
  col: 0,
  state: 'connected',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
  title: 'alice@host1',
  persistent: true,
  minimized: false,
  ...overrides,
});

function renderWorkspace(globalLock = false) {
  return render(
    <WorkspacePaneProvider>
      <InputBroadcastProvider>
        <Workspace
          fontSize={14}
          termCols={80}
          termRows={24}
          globalAutoScroll={true}
          globalAutoScrollVersion={0}
          onGlobalAutoScrollChange={vi.fn()}
          globalLock={globalLock}
          globalLockVersion={0}
          onGlobalLockChange={vi.fn()}
        />
      </InputBroadcastProvider>
    </WorkspacePaneProvider>,
  );
}

describe('Workspace (Ghostty + BSP Tiling Window Manager)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    sessionStorage.clear();
    vi.mocked(api.getSessions).mockResolvedValue([]);
  });

  it.each([false, true])('preserves every new terminal placement across overlapping inventories (initial handoff: %s)', async initialHandoff => {
    localStorage.setItem('webmux-tiling-layout-v1', JSON.stringify({ kind: 'leaf', sessionId: 's1' }));
    const first = makeSession({ id: 'new-first' });
    const second = makeSession({ id: 'new-second' });
    let finishStale!: (sessions: Session[]) => void;
    const staleInventory = new Promise<Session[]>(resolve => { finishStale = resolve; });
    if (initialHandoff) {
      // The toolbar can create a terminal while a connected-server view is mounted.
      sessionStorage.setItem('webmux-focused-session', first.id);
      vi.mocked(api.getSessions).mockReturnValueOnce(staleInventory);
      renderWorkspace();
    } else {
      vi.mocked(api.getSessions).mockResolvedValueOnce([makeSession()]);
      renderWorkspace();
      await screen.findByTestId('mock-terminal-s1');
      vi.mocked(api.getSessions).mockReturnValueOnce(staleInventory);
      window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: first.id } }));
    }
    vi.mocked(api.getSessions).mockResolvedValueOnce([makeSession(), first, second]);
    window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: second.id } }));
    await screen.findByTestId('mock-terminal-new-second');
    await screen.findByTestId('mock-terminal-new-first');
    const saved = JSON.parse(localStorage.getItem('webmux-tiling-layout-v1')!);
    expect(saved.direction).toBe('vertical');
    expect(saved.second).toEqual({ kind: 'leaf', sessionId: second.id });
    expect(saved.first.first).toEqual({ kind: 'leaf', sessionId: 's1' });
    expect(saved.first.second).toEqual({ kind: 'leaf', sessionId: first.id });
    expect(terminalFocus).toHaveBeenLastCalledWith(second.id);

    await act(async () => { finishStale([makeSession(), first]); });
    expect(screen.getByTestId('mock-terminal-new-second')).toBeDefined();
    expect(JSON.parse(localStorage.getItem('webmux-tiling-layout-v1')!)).toEqual(saved);
    expect(terminalFocus).toHaveBeenLastCalledWith(second.id);
  });

  it('keeps the latest requested focus when an older queued session is observed later', async () => {
    localStorage.setItem('webmux-tiling-layout-v1', JSON.stringify({ kind: 'leaf', sessionId: 's1' }));
    vi.mocked(api.getSessions).mockResolvedValueOnce([makeSession()]);
    renderWorkspace();
    await screen.findByTestId('mock-terminal-s1');
    const first = makeSession({ id: 'new-first' });
    const second = makeSession({ id: 'new-second' });
    vi.mocked(api.getSessions).mockReturnValueOnce(new Promise(() => {}));
    window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: first.id } }));
    vi.mocked(api.getSessions).mockResolvedValueOnce([makeSession(), second]);
    window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: second.id } }));
    await screen.findByTestId('mock-terminal-new-second');
    expect(terminalFocus).toHaveBeenLastCalledWith(second.id);

    vi.mocked(api.getSessions).mockResolvedValueOnce([makeSession(), first, second]);
    window.dispatchEvent(new Event('webmux-sessions-changed'));
    await screen.findByTestId('mock-terminal-new-first');
    expect(terminalFocus).toHaveBeenLastCalledWith(second.id);
  });

  it('does not move or restore a minimized session when seeding remembered focus', async () => {
    const saved = JSON.stringify({ kind: 'leaf', sessionId: 's1' });
    localStorage.setItem('webmux-tiling-layout-v1', saved);
    sessionStorage.setItem('webmux-focused-session', 'minimized');
    vi.mocked(api.getSessions).mockResolvedValueOnce([makeSession(), makeSession({ id: 'minimized', minimized: true })]);
    renderWorkspace();
    await screen.findByTestId('mock-terminal-s1');
    expect(localStorage.getItem('webmux-tiling-layout-v1')).toBe(saved);
    expect(screen.getByTestId('tile-cell-minimized')).toHaveStyle({ visibility: 'hidden' });
  });

  it('loads and reveals a live terminal request when session storage is unavailable', async () => {
    vi.mocked(api.getSessions).mockResolvedValueOnce([makeSession()]);
    renderWorkspace();
    await screen.findByTestId('mock-terminal-s1');
    const getItem = Storage.prototype.getItem;
    const blockedRead = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(function (this: Storage, key) {
      if (this === sessionStorage) throw new Error('storage blocked');
      return getItem.call(this, key);
    });
    const setItem = Storage.prototype.setItem;
    const blockedWrite = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key, value) {
      if (this === sessionStorage) throw new Error('storage blocked');
      setItem.call(this, key, value);
    });
    try {
      vi.mocked(api.getSessions).mockResolvedValueOnce([makeSession(), makeSession({ id: 'new' })]);
      window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: 'new' } }));
      await screen.findByTestId('mock-terminal-new');
      expect(terminalFocus).toHaveBeenLastCalledWith('new');
      expect(screen.queryByRole('alert')).toBeNull();
    } finally {
      blockedRead.mockRestore();
      blockedWrite.mockRestore();
    }
  });

  it('exits zoom and focuses a toolbar-created terminal in the next empty position', async () => {
    localStorage.setItem('webmux-tiling-layout-v1', JSON.stringify({
      kind: 'split', id: 'row', direction: 'horizontal', ratio: 0.5,
      first: { kind: 'leaf', sessionId: 's1' }, second: { kind: 'empty', id: 'free' },
    }));
    vi.mocked(api.getSessions).mockResolvedValue([makeSession()]);
    renderWorkspace();
    const first = await screen.findByTestId('tile-cell-s1');
    fireEvent.click(within(first).getByRole('button', { name: 'Zoom pane' }));
    expect(screen.getByRole('button', { name: 'Exit zoom' })).toBeInTheDocument();
    vi.mocked(api.getSessions).mockResolvedValue([makeSession(), makeSession({ id: 'new' })]);
    window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: 'new' } }));
    await screen.findByTestId('mock-terminal-new');
    expect(screen.queryByRole('button', { name: 'Exit zoom' })).not.toBeInTheDocument();
    expect(terminalFocus).toHaveBeenLastCalledWith('new');
    const saved = JSON.parse(localStorage.getItem('webmux-tiling-layout-v1')!);
    expect(saved.first.sessionId).toBe('s1');
    expect(saved.second.sessionId).toBe('new');
    expect(saved.ratio).toBe(0.5);
  });

  it('moves a terminal into the extension and leaves a usable empty slot behind', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([makeSession()]);
    renderWorkspace();
    const tile = await screen.findByTestId('tile-cell-s1');
    const title = tile.querySelector<HTMLElement>('[data-testid="tile-title"]') || within(tile).getByText('alice@host1');
    fireEvent.mouseDown(title, { button: 0 });
    const right = screen.getByTestId('add-cell-right');
    fireEvent.mouseUp(right);
    fireEvent.click(right);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Open terminal in empty slot' })).toBeDefined());
    expect(screen.queryByRole('dialog')).toBeNull();
    const saved = JSON.parse(localStorage.getItem('webmux-tiling-layout-v1')!);
    expect(saved.first.kind).toBe('empty');
    expect(saved.second.sessionId).toBe('s1');
  });

  it('provides buttons for panning a full terminal width or height', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([makeSession()]);
    renderWorkspace();
    const outer = await screen.findByTestId('workspace-scroll');
    await screen.findByTestId('tiling-workspace');
    outer.scrollBy = vi.fn();
    fireEvent.click(screen.getByRole('button', { name: 'Pan workspace right' }));
    expect(outer.scrollBy).toHaveBeenLastCalledWith(expect.objectContaining({ left: expect.any(Number), top: 0 }));
    fireEvent.click(screen.getByRole('button', { name: 'Pan workspace down' }));
    expect(outer.scrollBy).toHaveBeenLastCalledWith(expect.objectContaining({ top: expect.any(Number), left: 0 }));
    const canvas = screen.getByTestId('tiling-workspace');
    const extension = screen.getByTestId('add-cell-right');
    expect(parseFloat(extension.style.width)).toBeGreaterThanOrEqual(parseFloat(canvas.style.width) - 12);
    expect(parseFloat(screen.getByTestId('add-cell-below').style.height)).toBeGreaterThanOrEqual(parseFloat(canvas.style.height) - 12);
  });

  it('shows empty state and opens connection dialog on + Open Terminal', async () => {
    renderWorkspace();
    const btn = await screen.findByRole('button', { name: '+ Open Terminal' });
    fireEvent.click(btn);
    expect(await screen.findByRole('dialog')).toBeDefined();
  });

  it('keeps the saved layout until the initial session inventory arrives', async () => {
    const saved = JSON.stringify({
      kind: 'split', id: 'saved-split', direction: 'vertical', ratio: 0.62,
      first: { kind: 'leaf', sessionId: 's2' },
      second: { kind: 'leaf', sessionId: 's1' },
    });
    localStorage.setItem('webmux-tiling-layout-v1', saved);
    let resolveInventory!: (sessions: Session[]) => void;
    const inventory = new Promise<Session[]>(resolve => { resolveInventory = resolve; });
    vi.mocked(api.getSessions).mockReturnValueOnce(inventory);
    renderWorkspace();
    expect(localStorage.getItem('webmux-tiling-layout-v1')).toBe(saved);

    resolveInventory([makeSession(), makeSession({ id: 's2' })]);
    await screen.findByTestId('mock-terminal-s1');
    expect(localStorage.getItem('webmux-tiling-layout-v1')).toBe(saved);
  });

  it('opens the add-session dialog from empty rectangles beside existing panes', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([makeSession()]);
    renderWorkspace();
    const right = await screen.findByTestId('add-cell-right');
    expect(screen.getByTestId('add-cell-below')).toBeDefined();
    fireEvent.click(right);
    expect(await screen.findByRole('dialog')).toBeDefined();
    expect(screen.getByTestId('tile-cell-s1')).toBeDefined();
  });

  it('tiles multiple sessions into resizable split panes with draggable divider and Equalize', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([
      makeSession({ id: 's1', title: 'pane-one' }),
      makeSession({ id: 's2', title: 'pane-two' }),
    ]);

    renderWorkspace();
    expect(await screen.findByTestId('tiling-workspace')).toBeDefined();
    expect(screen.getByTestId('tile-cell-s1')).toBeDefined();
    expect(screen.getByTestId('tile-cell-s2')).toBeDefined();

    // Resizable divider is rendered between the two panes
    const separator = screen.getByRole('separator');
    expect(separator).toBeDefined();

    // Equalize button appears when a split exists
    const equalizeBtn = screen.getByRole('button', { name: 'Equalize' });
    fireEvent.click(equalizeBtn);
    expect(screen.getByTestId('tile-cell-s1')).toBeDefined();
    expect(screen.getByTestId('tile-cell-s2')).toBeDefined();
  });

  it('splits a specific pane horizontally when clicking its split button', async () => {
    const s1 = makeSession({ id: 's1', title: 'pane-one' });
    vi.mocked(api.getSessions).mockResolvedValue([s1]);

    renderWorkspace();
    await screen.findByTestId('tile-cell-s1');

    const splitBtn = screen.getByRole('button', { name: 'Split pane right' });
    fireEvent.click(splitBtn);
    expect(await screen.findByRole('dialog')).toBeDefined();
  });

  it('zooms and restores a pane without remounting any terminal instance', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([
      makeSession({ id: 's1', title: 'pane-one' }),
      makeSession({ id: 's2', title: 'pane-two' }),
    ]);

    renderWorkspace();
    const cell1 = await screen.findByTestId('tile-cell-s1');
    await waitFor(() => expect(terminalMounts).toHaveBeenCalledTimes(2));

    const zoomBtn = within(cell1).getByRole('button', { name: 'Zoom pane' });
    fireEvent.click(zoomBtn);

    expect(screen.getByRole('button', { name: 'Exit zoom' })).toBeDefined();
    expect(document.querySelector('[data-tiling-pane="s1"][data-zoomed="true"]')).not.toBeNull();
    // Neither terminal was remounted during zoom!
    expect(terminalMounts).toHaveBeenCalledTimes(2);

    fireEvent.click(screen.getByRole('button', { name: 'Exit zoom' }));
    expect(document.querySelector('[data-zoomed="true"]')).toBeNull();
    expect(terminalMounts).toHaveBeenCalledTimes(2);
  });

  it('closes a successfully exited window when its saved visibility changes', async () => {
    const exited = makeSession({ id: 's1' });
    const sibling = makeSession({ id: 's2', col: 1 });
    vi.mocked(api.getSessions).mockResolvedValue([exited, sibling]);
    renderWorkspace(true);
    await screen.findByTestId('tile-cell-s1');
    vi.mocked(api.getSessions).mockResolvedValue([
      { ...exited, state: 'disconnected', minimized: true }, sibling,
    ]);

    fireEvent(window, new Event('webmux-sessions-changed'));

    await waitFor(() => expect(screen.getByTestId('tile-cell-s1')).not.toBeVisible());
    expect(screen.getByTestId('tile-cell-s2')).toBeVisible();
    expect(api.deleteSession).not.toHaveBeenCalled();
  });

  it('minimizes a terminal and restores it from the session navigator without remounting', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([
      makeSession({ id: 's1', title: 'pane-one' }),
      makeSession({ id: 's2', title: 'pane-two' }),
    ]);

    renderWorkspace();
    const cell1 = await screen.findByTestId('tile-cell-s1');
    await waitFor(() => expect(terminalMounts).toHaveBeenCalledTimes(2));

    // Open Tools -> Minimize window
    fireEvent.click(within(cell1).getByRole('button', { name: 'Session tools' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Minimize window' }));

    await waitFor(() => {
      expect(api.setMinimized).toHaveBeenCalledWith('s1', true);
    });

    // Open session menu and click minimized session to restore
    fireEvent.click(screen.getByRole('button', { name: 'Go to session' }));
    fireEvent.click(screen.getByTestId('session-option-s1'));
    await waitFor(() => {
      expect(api.setMinimized).toHaveBeenCalledWith('s1', false);
      expect(terminalFocus).toHaveBeenCalledWith('s1');
    });
  });

  it.each([
    { state: 'waiting', session: makeSession({ transport: 'local', recovery: { pending: true, disposition: 'waiting' } }) },
    { state: 'unavailable', session: makeSession({ transport: 'local', local_lifecycle: { contract: 'webmux-local-provider-lifecycle/v1', state: 'unavailable' } }) },
  ])('closes a locked $state window and keeps its saved session', async ({ session }) => {
    vi.mocked(api.getSessions).mockResolvedValue([
      session,
      makeSession({ id: 's2', col: 1 }),
    ]);
    renderWorkspace(true);

    const waiting = await screen.findByTestId('tile-cell-s1');
    const active = await screen.findByTestId('tile-cell-s2');
    expect(within(active).getByTitle('Window is locked')).toBeDisabled();
    fireEvent.click(within(waiting).getByRole('button', { name: /^Close window$/ }));
    await waitFor(() => expect(screen.getByTestId('tile-cell-s1')).not.toBeVisible());
    expect(api.setMinimized).toHaveBeenCalledWith('s1', true);
    expect(api.deleteSession).not.toHaveBeenCalled();
    expect(screen.getByTestId('tile-cell-s2')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Go to session' }));
    fireEvent.click(screen.getByTestId('session-option-s1'));
    await waitFor(() => expect(screen.getByTestId('tile-cell-s1')).toBeVisible());
    expect(api.setMinimized).toHaveBeenCalledWith('s1', false);
  });

  it('highlights the session menu entry for the focused terminal and navigates via Alt+Shift+Arrow', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([
      makeSession({ id: 's1', title: 'left-pane' }),
      makeSession({ id: 's2', title: 'right-pane' }),
    ]);

    renderWorkspace();
    await screen.findByTestId('tile-cell-s1');

    fireEvent.click(screen.getByTestId('mock-terminal-s1'));
    fireEvent.click(screen.getByRole('button', { name: 'Go to session' }));
    await waitFor(() => {
      expect(screen.getByTestId('session-option-s1')).toHaveAttribute('aria-current', 'true');
    });

    // Navigate right via Alt+Shift+ArrowRight
    fireEvent.keyDown(window, { key: 'ArrowRight', altKey: true, shiftKey: true });
    await waitFor(() => {
      expect(screen.getByTestId('session-option-s2')).toHaveAttribute('aria-current', 'true');
    });
    expect(terminalFocus).toHaveBeenCalledWith('s2');
  });

  it('expands the 2D virtual viewport, renders the minimap popup, and pans on Shift+wheel', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([
      makeSession({ id: 's1', title: 'pane-1' }),
      makeSession({ id: 's2', title: 'pane-2' }),
      makeSession({ id: 's3', title: 'pane-3' }),
      makeSession({ id: 's4', title: 'pane-4' }),
    ]);

    renderWorkspace();
    await screen.findByTestId('tile-cell-s4');

    const outer = screen.getByTestId('workspace-scroll');
    Object.defineProperty(outer, 'clientWidth', { configurable: true, value: 1000 });
    Object.defineProperty(outer, 'clientHeight', { configurable: true, value: 600 });
    Object.defineProperty(outer, 'scrollWidth', { configurable: true, value: 2400 });
    Object.defineProperty(outer, 'scrollHeight', { configurable: true, value: 1200 });
    fireEvent(window, new Event('resize'));

    // 2D virtual viewport minimap popup appears
    expect(await screen.findByTitle('Workspace overview — click or drag to jump')).toBeDefined();

    // Shift+scroll pans the 2D virtual canvas in both X and Y
    outer.scrollLeft = 0;
    outer.scrollTop = 0;
    const wheel = new WheelEvent('wheel', {
      bubbles: true,
      cancelable: true,
      shiftKey: true,
      deltaX: 120,
      deltaY: 80,
    });
    outer.dispatchEvent(wheel);
    expect(wheel.defaultPrevented).toBe(true);
    expect(outer.scrollLeft).toBe(120);
    expect(outer.scrollTop).toBe(80);

    // + Below button opens connection dialog for adding panes on the vertical axis
    fireEvent.click(screen.getByRole('button', { name: '+ Below' }));
    expect(await screen.findByRole('dialog')).toBeDefined();
  });
});
