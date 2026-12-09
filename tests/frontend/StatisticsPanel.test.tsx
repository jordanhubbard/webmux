import { describe, it, expect, vi, afterEach } from 'vitest';
import { fireEvent, render, screen, cleanup } from '@testing-library/react';
import { chartPath, formatRate, StatisticsPanel } from '@frontend/components/StatisticsPanel';
import { FloatingPanel } from '@frontend/components/FloatingPanel';
import { api } from '@frontend/utils/api';
vi.mock('@frontend/utils/api', () => ({ api: { getStatistics: vi.fn() } }));
afterEach(() => { cleanup(); vi.clearAllMocks(); });
describe('Resource statistics', () => {
  it('leaves missing samples and long observation gaps disconnected', () => {
    const end = 1800000;
    expect(chartPath([end - 45000, end - 30000, end - 15000, end], [10, null, 20, 30], end, 100).match(/M/g)).toHaveLength(2);
    expect(chartPath([end - 60000, end], [10, 20], end, 100).match(/M/g)).toHaveLength(2);
    expect(formatRate(null)).toBe('Unavailable');
    expect(formatRate(0)).toBe('0 B/s');
    expect(formatRate(2048)).toBe('2.0 KiB/s');
  });
  it('shows all configured nodes including unavailable peers and only selected device rates', async () => {
    vi.mocked(api.getStatistics).mockResolvedValue({ observed_at: new Date().toISOString(), nodes: [
      { id: 'local', name: 'Puck', history: { capacity: 120, interval_seconds: 15, samples: [{ at: new Date().toISOString(), cpu_percent: null, memory_used_bytes: 1024, memory_total_bytes: 2048, network: [{ name: 'en0', read_bytes_per_second: 1, write_bytes_per_second: 2 }, { name: 'en1', read_bytes_per_second: 3, write_bytes_per_second: 4 }], io: [] }] } },
      { id: 'sparky', name: 'Sparky', error: 'Statistics API unavailable: update this server' },
    ] });
    const mounted = render(<StatisticsPanel />);
    await screen.findByText('Puck');
    expect(screen.getByText('Sparky')).toBeVisible();
    expect(screen.getByText(/update this server/)).toBeVisible();
    expect(screen.getByText('Network · en1')).toBeVisible();
    fireEvent.change(screen.getByLabelText('Network interface on Puck'), { target: { value: 'en0' } });
    expect(screen.getByText('Network · en0')).toBeVisible();
    expect(screen.getByText('Receive: 1 B/s')).toBeVisible();
    const signal = vi.mocked(api.getStatistics).mock.calls[0][0];
    mounted.unmount();
    expect(signal?.aborted).toBe(true);
  });
  it('keeps a hidden modeless panel out of layout while preserving its contents', () => {
    const close = vi.fn();
    const view = render(<FloatingPanel id="stats" title="Statistics" visible onClose={close}><input aria-label="Retained input" defaultValue="keep" /></FloatingPanel>);
    expect(screen.getByRole('dialog')).toHaveAttribute('aria-modal', 'false');
    fireEvent.keyDown(screen.getByLabelText('Retained input'), { key: 'Escape' });
    expect(close).toHaveBeenCalledOnce();
    view.rerender(<FloatingPanel id="stats" title="Statistics" visible={false} onClose={close}><input aria-label="Retained input" defaultValue="keep" /></FloatingPanel>);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.getElementById('stats')).toHaveAttribute('hidden');
    expect(screen.getByLabelText('Retained input')).toHaveValue('keep');
  });
});
