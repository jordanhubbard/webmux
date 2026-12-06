import { useEffect, useState } from 'react';
import { api, type CoordinatorHardware, type HardwareMetric } from '../utils/api';

function quantity(metric: HardwareMetric, unit: 'percent' | 'bytes' | 'rate' | 'number') {
  if (metric.value === null || !Number.isFinite(metric.value)) return 'unknown';
  if (unit === 'percent') return `${metric.value.toFixed(1)}%`;
  if (unit === 'number') return metric.value.toFixed(2);
  if (unit === 'rate') return `${(metric.value / 1048576).toFixed(2)} MiB/s`;
  return `${(metric.value / 1073741824).toFixed(1)} GiB`;
}

export function CoordinatorHardwareView() {
  const [view, setView] = useState<CoordinatorHardware | null>(null);
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    let closed = false;
    let timer: ReturnType<typeof setTimeout>;
    let active: AbortController | null = null;
    const clock = setInterval(() => { if (!closed) setNow(Date.now()); }, 1000);
    async function refresh() {
      active = new AbortController();
      const deadline = setTimeout(() => active?.abort(), 6000);
      try {
        const current = await api.getCoordinatorHardware(active.signal);
        if (!closed) { setView(current); setNow(Date.now()); }
      } catch {
        if (!closed) { setView(null); setNow(Date.now()); }
      } finally { clearTimeout(deadline); }
      if (!closed) timer = setTimeout(() => { void refresh(); }, 15000);
    }
    void refresh();
    return () => { closed = true; active?.abort(); clearTimeout(timer); clearInterval(clock); };
  }, []);
  const sample = view?.hardware;
  const expires = Date.parse(sample?.expires_at ?? '');
  const fresh = view?.fresh && Number.isFinite(expires) && now < expires;
  return <details className="evaluator-hardware" aria-label="Coordinator host resources">
    <summary>Host resources · {fresh ? 'current observation' : 'unknown or stale'}</summary>
    {sample && fresh ? <>
      <p>{sample.os}/{sample.arch} · {sample.cpu.logical_cpus} logical CPUs · observed {new Date(sample.observed_at).toLocaleTimeString()}</p>
      <dl>
        <dt>CPU utilization / one-minute load</dt><dd>{quantity(sample.cpu.utilization_percent, 'percent')} / {quantity(sample.cpu.load_1m, 'number')}</dd>
        <dt>Available / total memory</dt><dd>{quantity(sample.memory.available_bytes, 'bytes')} / {quantity(sample.memory.total_bytes, 'bytes')}</dd>
        <dt>Memory pressure (stall time)</dt><dd>{quantity(sample.memory.pressure_stall_percent_10s, 'percent')}</dd>
        <dt>Swap used · in / out</dt><dd>{quantity(sample.swap.used_bytes, 'bytes')} · {quantity(sample.swap.in_bytes_per_second, 'rate')} / {quantity(sample.swap.out_bytes_per_second, 'rate')}</dd>
        <dt>Available / total disk for WebMux storage</dt><dd>{quantity(sample.disk.available_bytes, 'bytes')} / {quantity(sample.disk.total_bytes, 'bytes')}</dd>
        <dt>GPUs</dt><dd>{sample.gpu_status === 'unknown' ? 'unknown (driver or metric unavailable)' : sample.gpus.length === 0 ? 'none reported by the NVIDIA driver' : sample.gpus.map(gpu => <div key={gpu.id}>{gpu.model} · {quantity(gpu.utilization_percent, 'percent')} · VRAM {quantity(gpu.vram_used_bytes, 'bytes')} / {quantity(gpu.vram_total_bytes, 'bytes')}</div>)}</dd>
      </dl>
      <p>Capacity observations do not reserve resources or authorize moving a running task. Missing measurements are unknown.</p>
    </> : <p>Current hardware measurements are unavailable. No spare capacity is assumed.</p>}
  </details>;
}
