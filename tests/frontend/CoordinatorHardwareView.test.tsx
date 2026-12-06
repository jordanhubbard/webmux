import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import { CoordinatorHardwareView } from '@frontend/components/CoordinatorHardwareView';
import type { CoordinatorHardware, HardwareMetric } from '@frontend/utils/api';
const mocks = vi.hoisted(() => ({ getCoordinatorHardware: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: mocks }));
const unknown: HardwareMetric = { value: null, source: 'unavailable', reason: 'unsupported' };
function fixture(): CoordinatorHardware {
  return { node_id: 'fixture-node', fresh: true, hardware: {
    os: 'linux', arch: 'amd64', observed_at: new Date().toISOString(), expires_at: new Date(Date.now() + 1500).toISOString(),
    cpu: { logical_cpus: 8, load_1m: unknown, utilization_percent: { value: 0, source: 'kernel' } },
    memory: { total_bytes: unknown, available_bytes: unknown, pressure_stall_percent_10s: unknown },
    swap: { total_bytes: unknown, used_bytes: unknown, in_bytes_per_second: unknown, out_bytes_per_second: unknown },
    disk: { scope: 'webmux-home', total_bytes: unknown, available_bytes: unknown }, gpus: [], gpu_status: 'unknown',
  } };
}
afterEach(() => { vi.useRealTimers(); vi.resetAllMocks(); });
describe('coordinator hardware observations', () => {
  it('distinguishes measured zero from unknown and expires without another response', async () => {
    vi.useFakeTimers();
    mocks.getCoordinatorHardware.mockResolvedValue(fixture());
    const component = render(<CoordinatorHardwareView />);
    await act(async () => {});
    expect(screen.getByText('0.0% / unknown')).toBeInTheDocument();
    expect(screen.getByText('unknown (driver or metric unavailable)')).toBeInTheDocument();
    await act(async () => { await vi.advanceTimersByTimeAsync(2000); });
    expect(screen.getByText('Host resources · unknown or stale')).toBeInTheDocument();
    expect(screen.queryByText('0.0% / unknown')).not.toBeInTheDocument();
    expect(mocks.getCoordinatorHardware).toHaveBeenCalledTimes(1);
    component.unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
  it('shows no assumed capacity when the authenticated request fails', async () => {
    mocks.getCoordinatorHardware.mockRejectedValue(new Error('unavailable'));
    render(<CoordinatorHardwareView />);
    await screen.findByText('Current hardware measurements are unavailable. No spare capacity is assumed.');
    expect(screen.queryByText('0.0% / unknown')).not.toBeInTheDocument();
  });
});
