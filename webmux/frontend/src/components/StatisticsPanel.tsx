import { useEffect, useState } from 'react';
import { api, type ResourceDevice, type ResourceHistory, type ResourceRange, type ResourceSample, type StatisticsNode } from '../utils/api';

type Line = { name: string; color: string; values: (number | null)[] };
type Segment = { name: string; value: number | null; color: string };
const colors = { first: '#9d8aff', second: '#65cdb8', receive: '#65cdb8', transmit: '#e6ae70', idle: '#424461' };
export function formatRate(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return 'Unavailable';
  const units = ['B/s', 'KiB/s', 'MiB/s', 'GiB/s'];
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit++; }
  return `${value.toFixed(unit ? 1 : 0)} ${units[unit]}`;
}
function formatMemory(value: number | null) { return value === null ? 'Unavailable' : `${(value / 1073741824).toFixed(1)} GiB`; }
function timestamp(value: number) { return new Date(value).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }); }
export function chartPath(times: number[], values: (number | null)[], start: number, end: number, max: number, step: number): string {
  let pen = false;
  return values.map((value, i) => {
    if (value === null || !Number.isFinite(value) || !Number.isFinite(times[i]) || times[i] > end || times[i] < start) { pen = false; return ''; }
    const connected = pen && i > 0 && times[i] - times[i - 1] <= step * 2000;
    pen = true;
    return `${connected ? 'L' : 'M'}${(10 + (times[i] - start) / (end - start) * 380).toFixed(1)},${(88 - Math.min(value / max, 1) * 78).toFixed(1)}`;
  }).join(' ');
}
function Chart({ title, history, lines, percent = false }: { title: string; history: ResourceHistory; lines: Line[]; percent?: boolean }) {
  const start = Date.parse(history.start), end = Date.parse(history.end);
  const times = history.samples.map(sample => Date.parse(sample.at));
  const max = percent ? 100 : Math.max(1, ...lines.flatMap(line => line.values.filter((v): v is number => v !== null && Number.isFinite(v))));
  return <figure className="statistics-chart"><figcaption>{title}</figcaption>
    <svg viewBox="0 0 400 100" preserveAspectRatio="none" role="img" aria-label={`${title} line chart over the selected ${history.range}`}>
      <path d="M10,10 V88 H390" fill="none" stroke="#555570" />
      {lines.map(line => {
        const latest = line.values[line.values.length - 1], at = times[times.length - 1];
        return <g key={line.name}><path d={chartPath(times, line.values, start, end, max, history.interval_seconds)} fill="none" stroke={line.color} strokeWidth="2" />
          {latest !== null && latest !== undefined && at <= end && at >= start && <circle cx={10 + (at - start) / (end - start) * 380} cy={88 - Math.min(latest / max, 1) * 78} r="2" fill={line.color} />}
        </g>;
      })}
      <text x="14" y="20" fill="#b9b9cf" fontSize="10">{percent ? '100%' : formatRate(max)}</text>
    </svg>
    <div className="statistics-legend">{lines.map(line => <span key={line.name} style={{ color: line.color }}>{line.name}</span>)}</div>
  </figure>;
}
export function StackedBar({ title, segments, maximum, format, scale }: {
  title: string; segments: Segment[]; maximum: number; format: (value: number | null) => string; scale?: string;
}) {
  const available = maximum > 0 && segments.every(segment => segment.value !== null);
  return <figure className="statistics-bar"><figcaption>{title}</figcaption>
    <div role="img" aria-label={`${title} stacked bar: ${segments.map(s => `${s.name} ${format(s.value)}`).join(', ')}`} className="statistics-bar-track">
      {available ? segments.map(segment => <span key={segment.name} style={{ width: `${Math.max(0, Math.min(100, 100 * (segment.value ?? 0) / maximum))}%`, background: segment.color }} />) : <span className="statistics-bar-unknown">Unavailable</span>}
    </div>
    <div className="statistics-legend">{segments.map(segment => <span key={segment.name} style={{ color: segment.color === colors.idle ? '#b9b9cf' : segment.color }}>{segment.name}: {format(segment.value)}</span>)}</div>
    {scale && <small>{scale}</small>}
  </figure>;
}
function deviceRates(samples: ResourceSample[], kind: 'network' | 'io', name: string | undefined, read: boolean) {
  return samples.map(sample => {
    const device = sample[kind].find(device => device.name === name);
    return (read ? device?.read_bytes_per_second : device?.write_bytes_per_second) ?? null;
  });
}
function busiest(devices: ResourceDevice[]) {
  return devices.reduce<ResourceDevice | undefined>((best, device) => !best ||
    (device.read_bytes_per_second ?? 0) + (device.write_bytes_per_second ?? 0) >
    (best.read_bytes_per_second ?? 0) + (best.write_bytes_per_second ?? 0) ? device : best, undefined)?.name;
}
function NodeResources({ node }: { node: StatisticsNode }) {
  const [networkSelection, setNetworkSelection] = useState('');
  const [diskSelection, setDiskSelection] = useState('');
  const history = node.history;
  const samples = history?.samples ?? [], live = history?.latest;
  const network = Array.from(new Set([...(live?.network ?? []).map(d => d.name), ...samples.flatMap(s => s.network.map(d => d.name))]));
  const disks = Array.from(new Set([...(live?.io ?? []).map(d => d.name), ...samples.flatMap(s => s.io.map(d => d.name))]));
  const nic = network.includes(networkSelection) ? networkSelection : busiest(live?.network ?? []) ?? network[0];
  const disk = disks.includes(diskSelection) ? diskSelection : busiest(live?.io ?? []) ?? disks[0];
  const stale = !live || Date.now() - Date.parse(live.at) > 45000;
  const cpu = live?.cpu_percent ?? null;
  const used = live?.memory_used_bytes ?? null, total = live?.memory_total_bytes ?? null;
  const received = live?.network.find(d => d.name === nic)?.read_bytes_per_second ?? null;
  const transmitted = live?.network.find(d => d.name === nic)?.write_bytes_per_second ?? null;
  const read = live?.io.find(d => d.name === disk)?.read_bytes_per_second ?? null;
  const written = live?.io.find(d => d.name === disk)?.write_bytes_per_second ?? null;
  const networkRead = deviceRates(samples, 'network', nic, true), networkWrite = deviceRates(samples, 'network', nic, false);
  const diskRead = deviceRates(samples, 'io', disk, true), diskWrite = deviceRates(samples, 'io', disk, false);
  const networkPeak = Math.max(1, (received ?? 0) + (transmitted ?? 0), ...networkRead.map((v, i) => (v ?? 0) + (networkWrite[i] ?? 0)));
  const diskPeak = Math.max(1, (read ?? 0) + (written ?? 0), ...diskRead.map((v, i) => (v ?? 0) + (diskWrite[i] ?? 0)));
  const percent = (value: number | null) => value === null ? 'Unavailable' : `${value.toFixed(1)}%`;
  return <article className="statistics-node">
    <h3>{node.name}</h3>
    {node.error && <p role="status">{node.error}</p>}
    {history?.storage.error && <p role="alert">Resource history {history.storage.error === 'storage_unavailable' ? 'storage is unavailable' : history.storage.error === 'recording_failed' ? 'recording failed' : 'could not be read'}. Check the server’s storage and logs. Live measurements remain separate.</p>}
    {live ? <p>Latest measurement: {timestamp(Date.parse(live.at))}{stale ? ' · Stale; this is not current capacity.' : ''}</p> : !node.error && <p>Waiting for the first live measurement. Rates need two samples.</p>}
    {history && <>
      <div className="statistics-device-controls">
        <label>Network <select aria-label={`Network interface on ${node.name}`} value={nic ?? ''} onChange={e => setNetworkSelection(e.target.value)}>{network.length ? network.map(name => <option key={name}>{name}</option>) : <option value="">Unavailable</option>}</select></label>
        <label>Disk <select aria-label={`Disk device on ${node.name}`} value={disk ?? ''} onChange={e => setDiskSelection(e.target.value)}>{disks.length ? disks.map(name => <option key={name}>{name}</option>) : <option value="">Unavailable</option>}</select></label>
      </div>
      <div className="statistics-comparison">
        <section className="statistics-history" aria-label={`Resource history on ${node.name}`}>
          <h4>History · {history.range}</h4>
          <Chart title="CPU" history={history} percent lines={[{ name: 'Busy', color: colors.first, values: samples.map(s => s.cpu_percent) }]} />
          <Chart title="Memory" history={history} percent lines={[{ name: 'Used', color: colors.second, values: samples.map(s => s.memory_used_bytes !== null && s.memory_total_bytes !== null && s.memory_total_bytes > 0 ? 100 * s.memory_used_bytes / s.memory_total_bytes : null) }]} />
          <Chart title={`Network · ${nic ?? 'unavailable'}`} history={history} lines={[{ name: 'Receive', color: colors.receive, values: networkRead }, { name: 'Transmit', color: colors.transmit, values: networkWrite }]} />
          <Chart title={`Disk I/O · ${disk ?? 'unavailable'}`} history={history} lines={[{ name: 'Read', color: colors.receive, values: diskRead }, { name: 'Write', color: colors.transmit, values: diskWrite }]} />
          <p className="statistics-note">{timestamp(Date.parse(history.start))} — {timestamp(Date.parse(history.end))}. Interval means; gaps indicate missing measurements.</p>
          {!samples.length && <p className="statistics-note">No recorded history in this interval yet.</p>}
        </section>
        <section className={`statistics-live${stale ? ' statistics-stale' : ''}`} aria-label={`Live resources on ${node.name}`}>
          <h4>Live resources</h4>
          <StackedBar title="CPU" maximum={100} format={percent} segments={[{ name: 'Busy', value: cpu, color: colors.first }, { name: 'Idle', value: cpu === null ? null : 100 - cpu, color: colors.idle }]} />
          <StackedBar title="Memory" maximum={total ?? 0} format={formatMemory} segments={[{ name: 'Used', value: used, color: colors.second }, { name: 'Available', value: total !== null && used !== null ? total - used : null, color: colors.idle }]} />
          <StackedBar title="Network throughput" maximum={networkPeak} format={formatRate} scale={`Scale: ${formatRate(networkPeak)} displayed maximum.`} segments={[{ name: 'Receive', value: received, color: colors.receive }, { name: 'Transmit', value: transmitted, color: colors.transmit }]} />
          <StackedBar title="Disk I/O throughput" maximum={diskPeak} format={formatRate} scale={`Scale: ${formatRate(diskPeak)} displayed maximum.`} segments={[{ name: 'Read', value: read, color: colors.receive }, { name: 'Write', value: written, color: colors.transmit }]} />
        </section>
      </div>
    </>}
  </article>;
}
export function StatisticsPanel() {
  const [range, setRange] = useState<ResourceRange>(() => {
    try { const saved = localStorage.getItem('webmux-resource-range'); if (saved === 'day' || saved === 'week' || saved === 'month') return saved; } catch { /* Optional browser preference. */ }
    return 'day';
  });
  const [nodes, setNodes] = useState<StatisticsNode[]>([]);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  useEffect(() => {
    let stopped = false;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      try {
        const result = await api.getStatistics(range, controller.signal);
        if (!stopped) { setNodes(result.nodes); setError(''); setLoading(false); }
      } catch (e) { if (!stopped) { setError(e instanceof Error ? e.message : 'Resources unavailable'); setLoading(false); } }
      if (!stopped) timer = setTimeout(() => { void refresh(); }, 15000);
    };
    setLoading(true);
    void refresh();
    return () => { stopped = true; controller.abort(); clearTimeout(timer); };
  }, [range]);
  return <div className="statistics-nodes">
    <div className="statistics-range"><label>History <select aria-label="Resource history interval" value={range} onChange={e => {
      const next = e.target.value as ResourceRange; setRange(next);
      try { localStorage.setItem('webmux-resource-range', next); } catch { /* Optional browser preference. */ }
    }}><option value="day">Last day</option><option value="week">Last week</option><option value="month">Last month (30 days)</option></select></label>
      <span>CPU · Memory · Network · Disk I/O</span>
    </div>
    <p className="statistics-note">Live samples every 15 seconds. Recorded history survives server restarts, with 45-day time retention. Each server starts recording when this feature is installed.</p>
    {error && <p role="alert">{error}</p>}
    {loading && !error && <p role="status">Loading {range} history…</p>}
    {nodes.map(node => <NodeResources key={node.id} node={node} />)}
  </div>;
}
