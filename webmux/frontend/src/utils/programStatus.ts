import type { ProgramState, ProgramStatus, ProgramStatusKind, WebSocketMessage } from '../types';

const STATES: readonly string[] = ['idle', 'working', 'done', 'blocked', 'error'];
const KINDS: readonly string[] = ['permission', 'question', 'auth'];

/**
 * Apply a program_status WebSocket event to the current status.
 * Returns undefined when cleared; keeps the current value when malformed.
 */
export function applyProgramStatusEvent(msg: WebSocketMessage, current?: ProgramStatus): ProgramStatus | undefined {
  if (msg.cleared) return undefined;
  if (typeof msg.state !== 'string' || !STATES.includes(msg.state)) return current;
  return {
    state: msg.state as ProgramState,
    kind: msg.kind && KINDS.includes(msg.kind) ? (msg.kind as ProgramStatusKind) : undefined,
    progress: typeof msg.progress === 'number' && Number.isFinite(msg.progress) ? Math.min(100, Math.max(0, Math.round(msg.progress))) : undefined,
    app: typeof msg.app === 'string' ? msg.app : undefined,
    title: typeof msg.title === 'string' ? msg.title : undefined,
    message: typeof msg.message === 'string' ? msg.message : undefined,
    source: 'reported',
    updated_at: msg.updated_at ?? '',
    stale: msg.stale === true,
    records: typeof msg.records === 'number' ? msg.records : 0,
  };
}

export function programStatusLabel(s: ProgramStatus): string {
  let label: string = s.state;
  if (s.state === 'blocked' && s.kind) label += `: ${s.kind}`;
  else if (s.state === 'working' && typeof s.progress === 'number') label += ` ${Math.round(s.progress)}%`;
  return s.stale ? `${label} (stale)` : label;
}
