import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { fireEvent, render, screen, cleanup } from '@testing-library/react';
import { chartPath, formatRate, StatisticsPanel, StackedBar } from '@frontend/components/StatisticsPanel';
import { FloatingPanel } from '@frontend/components/FloatingPanel';
import { api, type ResourceSample, type ResourceHistory } from '@frontend/utils/api';
vi.mock('@frontend/utils/api', () => ({ api: { getStatistics: vi.fn() } }));
beforeEach(() => { localStorage.removeItem('webmux-resource-range'); });
afterEach(() => { cleanup(); vi.clearAllMocks(); });
const sample: ResourceSample = { at: new Date().toISOString(), cpu_percent: 40, memory_used_bytes: 1024, memory_total_bytes: 2048, network: [{ name: 'en0', read_bytes_per_second: 1, write_bytes_per_second: 2 }, { name: 'en1', read_bytes_per_second: 3, write_bytes_per_second: 4 }], io: [{ name: 'disk0', read_bytes_per_second: 10, write_bytes_per_second: 20 }] };
const history: ResourceHistory = { range: 'day', start: new Date(Date.now() - 86400000).toISOString(), end: sample.at, capacity: 512, interval_seconds: 180, samples: [sample], latest: sample, storage: { engine: 'prometheus-tsdb', persistent: true, retention_days: 45 } };
describe('Resource statistics', () => {
  it('leaves missing samples and long observation gaps disconnected', () => {
    const end = 1800000;
    expect(chartPath([end - 45000, end - 30000, end - 15000, end], [10, null, 20, 30], 0, end, 100, 15).match(/M/g)).toHaveLength(2);
    expect(chartPath([end - 60000, end], [10, 20], 0, end, 100, 15).match(/M/g)).toHaveLength(2);
    expect(formatRate(null)).toBe('Unavailable'); expect(formatRate(0)).toBe('0 B/s'); expect(formatRate(2048)).toBe('2.0 KiB/s');
  });
  it('shows line history beside live stacked resources and selects day/week/month', async () => {
    vi.mocked(api.getStatistics).mockImplementation(async range => ({ observed_at: new Date().toISOString(), nodes: [
      { id: 'local', name: 'Puck', history: { ...history, range: range ?? 'day' } },
      { id: 'sparky', name: 'Sparky', error: 'Statistics API unavailable: update this server' },
    ] }));
    const mounted = render(<StatisticsPanel />);
    await screen.findByText('Puck');
    expect(screen.getByRole('region', { name: 'Resource history on Puck' })).toBeVisible();
    expect(screen.getByRole('region', { name: 'Live resources on Puck' })).toBeVisible();
    expect(screen.getAllByRole('img', { name: /line chart/ })).toHaveLength(4);
    expect(screen.getAllByRole('img', { name: /stacked bar/ })).toHaveLength(4);
    expect(screen.getByText('Sparky')).toBeVisible(); expect(screen.getByText(/update this server/)).toBeVisible();
    expect(screen.getByText('Network · en1')).toBeVisible();
    fireEvent.change(screen.getByLabelText('Network interface on Puck'), { target: { value: 'en0' } });
    expect(screen.getByText('Network · en0')).toBeVisible(); expect(screen.getByText('Receive: 1 B/s')).toBeVisible();
    const signal = vi.mocked(api.getStatistics).mock.calls[0][1];
    fireEvent.change(screen.getByLabelText('Resource history interval'), { target: { value: 'week' } });
    await screen.findByRole('img', { name: 'CPU line chart over the selected week' }); expect(api.getStatistics).toHaveBeenLastCalledWith('week', expect.any(AbortSignal)); expect(signal?.aborted).toBe(true);
    fireEvent.change(screen.getByLabelText('Resource history interval'), { target: { value: 'month' } });
    await screen.findByRole('img', { name: 'CPU line chart over the selected month' }); expect(api.getStatistics).toHaveBeenLastCalledWith('month', expect.any(AbortSignal));
    const lastSignal = vi.mocked(api.getStatistics).mock.calls[2][1]; mounted.unmount(); expect(lastSignal?.aborted).toBe(true);
  });
  it('keeps missing bar measurements distinct from measured zero', () => {
    const view = render(<StackedBar title="Network" maximum={100} format={formatRate} segments={[{ name: 'Receive', value: null, color: '#aaa' }]} />);
    expect(screen.getByText('Unavailable')).toBeVisible();
    view.rerender(<StackedBar title="Network" maximum={100} format={formatRate} segments={[{ name: 'Receive', value: 0, color: '#aaa' }]} />);
    expect(screen.queryByText('Unavailable')).toBeNull(); expect(screen.getByText('Receive: 0 B/s')).toBeVisible();
  });
  it('keeps a hidden modeless panel out of layout while preserving its contents', () => {
    const close = vi.fn(); const view = render(<FloatingPanel id="stats" title="Resources" visible onClose={close}><input aria-label="Retained input" defaultValue="keep" /></FloatingPanel>);
    expect(screen.getByRole('dialog')).toHaveAttribute('aria-modal', 'false');
    fireEvent.keyDown(screen.getByLabelText('Retained input'), { key: 'Escape' }); expect(close).toHaveBeenCalledOnce();
    view.rerender(<FloatingPanel id="stats" title="Resources" visible={false} onClose={close}><input aria-label="Retained input" defaultValue="keep" /></FloatingPanel>);
    expect(screen.queryByRole('dialog')).toBeNull(); expect(document.getElementById('stats')).toHaveAttribute('hidden'); expect(screen.getByLabelText('Retained input')).toHaveValue('keep');
  });
});
