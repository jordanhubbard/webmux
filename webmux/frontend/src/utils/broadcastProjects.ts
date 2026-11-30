import type { Session } from '../types';

// Recipients are explicit session IDs. Labels never establish project membership.
export function broadcastRecipientLabels(sessions: Session[]) {
  const counts = new Map<string, number>();
  for (const session of sessions) counts.set(session.title, (counts.get(session.title) || 0) + 1);
  return new Map(sessions.map(session => {
    const base = session.title;
    return [session.id, counts.get(base)! > 1 ? `${base} · viewer ${session.id}` : base];
  }));
}
