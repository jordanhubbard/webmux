import type { ProgramState, ProgramStatus } from '../types';
import { programStatusLabel } from '../utils/programStatus';

const COLORS: Record<ProgramState, string> = {
  idle: '#8a8fb0', working: '#5fb4ff', done: '#6fd08c', blocked: '#f0b34a', error: '#ff6b6b',
};

/** Program-reported status chip. Distinct from connection state; all text is rendered as plain React text. */
export function ProgramStatusBadge({ status }: { status?: ProgramStatus }) {
  if (!status || !COLORS[status.state]) return null;
  const label = programStatusLabel(status);
  const details = [status.app, status.title, status.message].filter(Boolean).join(' - ');
  const color = COLORS[status.state];
  return (
    <span
      role="status"
      data-testid="program-status"
      aria-label={`Program status: ${label}`}
      title={`Program reported: ${label}${details ? `\n${details}` : ''}`}
      style={{ display: 'inline-flex', alignItems: 'center', gap: 4, flexShrink: 0, fontSize: 10, padding: '1px 5px', borderRadius: 8, border: `1px solid ${color}`, color, opacity: status.stale ? 0.5 : 1 }}
    >
      <span aria-hidden="true" style={{ width: 6, height: 6, borderRadius: 3, background: color }} />
      {label}
    </span>
  );
}
