import { useEffect, useState } from 'react';
import { api, type ResourceSample, type StatisticsNode } from '../utils/api';

type Line = { name: string; color: string; values: (number | null)[] };
export function formatRate(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return 'Unavailable';
  const units = ['B/s', 'KiB/s', 'MiB/s', 'GiB/s'];
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit++; }
  return `${value.toFixed(unit ? 1 : 0)} ${units[unit]}`;
}
export function chartPath(times: number[], values: (number | null)[], end: number, max: number): string {
  let pen = false;
  return values.map((value, i) => {
    if (value === null || !Number.isFinite(value) || !Number.isFinite(times[i]) || times[i] > end || times[i] < end - 1800000) { pen = false; return ''; }
    const connected = pen && i > 0 && times[i] - times[i - 1] <= 40000;
    pen = true;
    return `${connected ? 'L' : 'M'}${(10 + (times[i] - end + 1800000) / 1800000 * 380).toFixed(1)},${(108 - Math.min(value / max, 1) * 98).toFixed(1)}`;
  }).join(' ');
}
function Chart({ title, samples, lines, end, percent = false }: {
  title: string; samples: ResourceSample[]; lines: Line[]; end: number; percent?: boolean;
}) {
  const times = samples.map(sample => Date.parse(sample.at));
  const max = percent ? 100 : Math.max(1, ...lines.flatMap(line => line.values.filter((v): v is number => v !== null && Number.isFinite(v))));
  const format = (v: number | null) => percent ? v === null ? 'Unavailable' : `${v.toFixed(1)}%` : formatRate(v);
  return <figure className="statistics-chart"><figcaption>{title}</figcaption>
    <svg viewBox="0 0 400 120" role="img" aria-label={`${title} over the last 30 minutes`}>
      <path d="M10,10 V108 H390" fill="none" stroke="#555570" />
      {lines.map(line => {
        const latest = line.values[line.values.length - 1];
        const at = times[times.length - 1];
        return <g key={line.name}><path d={chartPath(times, line.values, end, max)} fill="none" stroke={line.color} strokeWidth="2" />
          {latest !== null && latest !== undefined && at <= end && at >= end - 1800000 && <circle cx={10 + (at - end + 1800000) / 1800000 * 380} cy={108 - Math.min(latest / max, 1) * 98} r="2" fill={line.color} />}
        </g>;
      })}
      <text x="14" y="20" fill="#b9b9cf" fontSize="10">{format(max)}</text>
    </svg>
    <div className="statistics-legend">{lines.map(line => <span key={line.name} style={{ color: line.color }}>{line.name}: {format(line.values[line.values.length - 1] ?? null)}</span>)}</div>
    <small>{new Date(end - 1800000).toLocaleTimeString()} — {new Date(end).toLocaleTimeString()}. Gaps mean unavailable data.</small>
  </figure>;
}
function NodeCharts({ node, end }: { node: StatisticsNode; end: number }) {
  const [networkSelection, setNetworkSelection] = useState('');
  const [diskSelection, setDiskSelection] = useState('');
  const samples = node.history?.samples ?? [];
  const last = samples[samples.length - 1];
  const network = last?.network.map(device => device.name) ?? [];
  const disks = last?.io.map(device => device.name) ?? [];
  const busiest = (kind: 'network' | 'io') => !last?.[kind].length ? undefined : last[kind].reduce((best, device) =>
    (device.read_bytes_per_second ?? 0) + (device.write_bytes_per_second ?? 0) >
    (best.read_bytes_per_second ?? 0) + (best.write_bytes_per_second ?? 0) ? device : best, last[kind][0])?.name;
  const nic = network.includes(networkSelection) ? networkSelection : busiest('network');
  const disk = disks.includes(diskSelection) ? diskSelection : busiest('io');
  const stale = !last || end - Date.parse(last.at) > 45000;
  const cpu = samples.map(s => s.cpu_percent);
  const memory = samples.map(s => s.memory_used_bytes !== null && s.memory_total_bytes !== null && s.memory_total_bytes > 0 ? 100 * s.memory_used_bytes / s.memory_total_bytes : null);
  const rates = (kind: 'network' | 'io', name: string | undefined, read: boolean) => samples.map(sample => {
    const device = sample[kind].find(device => device.name === name);
    return (read ? device?.read_bytes_per_second : device?.write_bytes_per_second) ?? null;
  });
  return <article className={`statistics-node${stale ? ' statistics-stale' : ''}`}>
    <h3>{node.name}</h3>
    {node.error && <p role="status">{node.error}</p>}
    {last ? <p>Last sample: {new Date(last.at).toLocaleString()}{stale ? ' · Stale; this is not current capacity.' : ''} · Memory used: {last.memory_used_bytes === null ? 'Unavailable' : `${(last.memory_used_bytes / 1073741824).toFixed(1)} GiB`} / {last.memory_total_bytes === null ? 'Unavailable' : `${(last.memory_total_bytes / 1073741824).toFixed(1)} GiB`}</p> : !node.error && <p>Waiting for the first server sample. Rates need two samples.</p>}
    {node.history && <>
      <label>Network interface <select aria-label={`Network interface on ${node.name}`} value={nic ?? ''} onChange={e => setNetworkSelection(e.target.value)}>{network.length ? network.map(name => <option key={name}>{name}</option>) : <option value="">Unavailable</option>}</select></label>
      <label>Disk device <select aria-label={`Disk device on ${node.name}`} value={disk ?? ''} onChange={e => setDiskSelection(e.target.value)}>{disks.length ? disks.map(name => <option key={name}>{name}</option>) : <option value="">Unavailable</option>}</select></label>
      <div className="statistics-charts">
        <Chart title="CPU utilization" samples={samples} end={end} percent lines={[{ name: 'CPU', color: '#b6a5ff', values: cpu }]} />
        <Chart title="Memory utilization" samples={samples} end={end} percent lines={[{ name: 'Memory', color: '#6fcec0', values: memory }]} />
        <Chart title={`Network · ${nic ?? 'unavailable'}`} samples={samples} end={end} lines={[{ name: 'Receive', color: '#6fcec0', values: rates('network', nic, true) }, { name: 'Transmit', color: '#e6ae70', values: rates('network', nic, false) }]} />
        <Chart title={`Disk I/O · ${disk ?? 'unavailable'}`} samples={samples} end={end} lines={[{ name: 'Read', color: '#6fcec0', values: rates('io', disk, true) }, { name: 'Write', color: '#e6ae70', values: rates('io', disk, false) }]} />
      </div>
    </>}
  </article>;
}
export function StatisticsPanel() {
  const [nodes, setNodes] = useState<StatisticsNode[]>([]);
  const [error, setError] = useState('');
  const [end, setEnd] = useState(Date.now());
  useEffect(() => {
    let stopped = false;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      try {
        const result = await api.getStatistics(controller.signal);
        if (!stopped) { setNodes(result.nodes); setEnd(Date.now()); setError(''); }
      } catch (e) { if (!stopped) { setError(e instanceof Error ? e.message : 'Statistics unavailable'); setEnd(Date.now()); } }
      if (!stopped) timer = setTimeout(() => { void refresh(); }, 15000);
    };
    void refresh();
    return () => { stopped = true; controller.abort(); clearTimeout(timer); };
  }, []);
  return <div className="statistics-nodes">
    <p className="statistics-note">Host-wide measurements every 15 seconds. The server retains the last 30 minutes in memory, including while this view is hidden; restarting clears history. Network and I/O show one selected interface/device to avoid double counting virtual devices. Up to 16 of each are shown. No model connection is required.</p>
    {error && <p role="alert">{error}</p>}
    {!nodes.length && !error && <p role="status">Loading server statistics…</p>}
    {nodes.map(node => <NodeCharts key={node.id} node={node} end={end} />)}
  </div>;
}
