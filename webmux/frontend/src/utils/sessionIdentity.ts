import type { Session } from '../types';

export const executionHostLabel = (host: string | undefined) => host || 'Unknown execution host';

// Saved labels are presentation metadata, never verified project authority.
export function sessionIdentity(session: Session) {
  const project = session.project_label || '';
  const host = session.hostname || 'localhost';
  const name = session.title;
  const label = project ? `${project} / ${name}` : name;
  const source = session.external_attachment ? 'Saved attachment' : project ? 'Saved project label' : 'Project not set';
  return { project, host, name, label, source, workspace: '' };
}
