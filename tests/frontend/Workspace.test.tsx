import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react';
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

function renderWorkspace() {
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
          globalLock={false}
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

  it('shows empty state and opens connection dialog on + Open Terminal', async () => {
    renderWorkspace();
    const btn = await screen.findByRole('button', { name: '+ Open Terminal' });
    fireEvent.click(btn);
    expect(await screen.findByRole('dialog')).toBeDefined();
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
    expect(terminalMounts).toHaveBeenCalledTimes(2);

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

  it('minimizes a terminal and restores it from the session navigator without remounting', async () => {
    vi.mocked(api.getSessions).mockResolvedValue([
      makeSession({ id: 's1', title: 'pane-one' }),
      makeSession({ id: 's2', title: 'pane-two' }),
    ]);

    renderWorkspace();
    const cell1 = await screen.findByTestId('tile-cell-s1');
    expect(terminalMounts).toHaveBeenCalledTimes(2);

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
});
