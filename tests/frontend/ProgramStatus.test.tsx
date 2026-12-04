import { describe, it, expect, vi } from 'vitest';
import { render, screen, act } from '@testing-library/react';
import { Tile } from '@frontend/components/Tile';
import { InputBroadcastProvider } from '@frontend/contexts/InputBroadcastContext';
import type { ProgramStatus, Session, WebSocketMessage } from '@frontend/types';
import type { ReactNode } from 'react';

const term = vi.hoisted(() => ({ emit: (_m: unknown) => {} }));

vi.mock('@frontend/components/Terminal', async () => {
  const { forwardRef, useImperativeHandle } = await import('react');
  return {
    Terminal: forwardRef((props: { onProgramStatus?: (m: unknown) => void }, ref) => {
      useImperativeHandle(ref, () => ({}));
      term.emit = m => props.onProgramStatus?.(m);
      return <div>Terminal Mock</div>;
    }),
  };
});

const wrapper = ({ children }: { children: ReactNode }) => <InputBroadcastProvider>{children}</InputBroadcastProvider>;

const session = (program_status?: ProgramStatus): Session => ({
  id: 's1', kind: 'terminal', minimized: false, owner: 'u', transport: 'ssh', host_id: '', hostname: 'h',
  username: 'u', key_id: '', cols: 80, rows: 24, row: 0, col: 0, state: 'connected', created_at: '',
  updated_at: '', title: 't', persistent: true, program_status,
});

const status = (o: Partial<ProgramStatus> = {}): ProgramStatus => ({
  state: 'working', source: 'reported', updated_at: '2026-01-01T00:00:00Z', stale: false, records: 1, ...o,
});

const show = (s?: ProgramStatus) =>
  render(<Tile session={session(s)} fontSize={14} onClose={vi.fn()} onReconnect={vi.fn()} onRename={vi.fn()} />, { wrapper });

describe('program status indicator', () => {
  it('renders nothing when absent', () => {
    show();
    expect(screen.queryByRole('status')).toBeNull();
  });

  it.each([
    [status({ state: 'working', progress: 40 }), 'working 40%'],
    [status({ state: 'blocked', kind: 'permission' }), 'blocked: permission'],
    [status({ state: 'idle' }), 'idle'],
    [status({ state: 'done' }), 'done'],
    [status({ state: 'error' }), 'error'],
  ])('renders %# state label', (s, label) => {
    show(s);
    const el = screen.getByRole('status');
    expect(el).toHaveTextContent(label);
    expect(el).toHaveAttribute('aria-label', `Program status: ${label}`);
  });

  it('marks stale status as stale and dimmed', () => {
    show(status({ stale: true }));
    const el = screen.getByRole('status');
    expect(el).toHaveTextContent('working (stale)');
    expect(el.style.opacity).toBe('0.5');
  });

  it('applies and clears websocket events', () => {
    show();
    act(() => term.emit({ type: 'program_status', session_id: 's1', state: 'blocked', kind: 'auth', source: 'reported', stale: false, records: 2 } satisfies WebSocketMessage));
    expect(screen.getByRole('status')).toHaveTextContent('blocked: auth');
    act(() => term.emit({ type: 'program_status', session_id: 's1', cleared: true }));
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('renders hostile strings inertly as text', () => {
    const evil = '<img src=x onerror=alert(1)>';
    const { container } = show(status({ app: evil, title: evil, message: evil }));
    expect(container.querySelector('img')).toBeNull();
    expect(screen.getByRole('status').getAttribute('title')).toContain(evil);
  });
});
