import { useState } from 'react';
import { api, type ManagedJobStatus } from '../utils/api';

const requestKey = 'webmux.managed-job-request';
function retainedRequest(): string {
 try { return sessionStorage.getItem(requestKey) ?? ''; } catch { return ''; }
}
function newRequest(): string {
 return Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2, '0')).join('');
}
function remember(id: string) {
 // Retain only the recovery identifier, never the objective or repository path.
 try { sessionStorage.setItem(requestKey,id); } catch { /* The visible ID remains available to save. */ }
}
const states: Record<string,string> = {
 'registered': 'Worker registered',
 'coordinator-disabled': 'Inactive in Terminal mode',
 'enrollment-inactive': 'Native enrollment inactive',
 'attachment-unavailable': 'Interactive attachment unavailable',
 'running': 'Worker available',
 'launch-uncertain': 'Creation outcome needs inspection',
 'creation-refused': 'Creation refused',
 'registration-unavailable': 'Worker registration unavailable',
 'worker-unavailable': 'Worker unavailable',
 'migration-fenced': 'Input fenced for migration',
 'unsupported-platform': 'Unavailable on this platform',
};
export function ManagedJobSettings({ enabled, onSessionOpened }: { enabled: boolean; onSessionOpened?: () => void }) {
 const [requestId,setRequestId] = useState(() => retainedRequest() || newRequest());
 const [attempted,setAttempted] = useState(() => !!retainedRequest());
 const [directory,setDirectory] = useState('');
 const [goal,setGoal] = useState('');
 const [budget,setBudget] = useState('');
 const [busy,setBusy] = useState(false);
 const [status,setStatus] = useState<ManagedJobStatus | null>(null);
 const [error,setError] = useState('');
 async function start() {
  if (!enabled || attempted || busy) return;
  if (new TextEncoder().encode(goal).length > 4000) { setError('Goal must fit within 4,000 UTF-8 bytes.'); return; }
  const tokens = budget.trim() === '' ? undefined : Number(budget);
  if (tokens !== undefined && (!Number.isSafeInteger(tokens) || tokens <= 0)) { setError('Token budget must be a positive whole number.'); return; }
  remember(requestId); setAttempted(true); setBusy(true); setError('');
  try { setStatus(await api.createManagedJob({ request_id:requestId,source_directory:directory,goal,...(tokens === undefined ? {} : {token_budget:tokens}) })); }
  catch (e) { setError(`${e instanceof Error ? e.message : 'Creation response unavailable'}. Check the saved request before starting another job.`); }
  finally { setBusy(false); }
 }
 async function attach() {
  if (!enabled || !status?.session_id || !status.binary || !status.arguments?.length) return;
  setBusy(true); setError('');
  try {
   const pane = await api.attachManagedThread(status.session_id.replace(/^codex:/, ''));
   try { sessionStorage.setItem('webmux-focused-session', pane.id); } catch { /* The live event still reveals an already-mounted grid. */ }
   window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: pane.id } }));
   onSessionOpened?.();
  } catch (e) { setError(e instanceof Error ? e.message : 'Cannot attach this managed job'); }
  finally { setBusy(false); }
 }
 async function inspect() {
  remember(requestId); setAttempted(true); setBusy(true); setError('');
  try { setStatus(await api.getManagedJob(requestId)); }
  catch (e) { setError(e instanceof Error ? e.message : 'Saved request unavailable'); }
  finally { setBusy(false); }
 }
 return <details>
  <summary>Start or inspect a managed job</summary>
  <p>Start new work from the selected repository’s committed version in a private checkout. Existing dirty files and running sessions stay separate. This starts a new job; it does not move an existing job.</p>
  {!enabled && <p>Starting requires Agent coordinator mode and saved local worker setup on a supported Linux host. Saved request status remains readable.</p>}
  <label htmlFor="managed-job-request">Saved request ID</label>
  <input id="managed-job-request" value={requestId} disabled={busy || attempted} onChange={e => setRequestId(e.target.value)} />
  <p>Keep this ID to inspect the same job after a lost response or server restart. This tab remembers the ID only.</p>
  {!attempted && <>
   <label htmlFor="managed-job-directory">Source repository directory</label>
   <input id="managed-job-directory" value={directory} disabled={busy || !enabled} onChange={e => setDirectory(e.target.value)} />
   <label htmlFor="managed-job-goal">Goal for the new job</label>
   <textarea id="managed-job-goal" rows={4} maxLength={4000} value={goal} disabled={busy || !enabled} onChange={e => setGoal(e.target.value)} />
   <label htmlFor="managed-job-budget">Token budget (optional)</label>
   <input id="managed-job-budget" inputMode="numeric" value={budget} disabled={busy || !enabled} onChange={e => setBudget(e.target.value)} />
   <button type="button" disabled={busy || !enabled || !goal.trim() || !directory.startsWith('/') || requestId.length < 8 || requestId.length > 128} onClick={() => { void start(); }}>Start new managed job</button>
  </>}
  <button type="button" disabled={busy || requestId.length < 8} onClick={() => { void inspect(); }}>Check saved request</button>
  {attempted && <button type="button" disabled={busy} onClick={() => { remember(''); setRequestId(newRequest()); setAttempted(false); setStatus(null); setDirectory(''); setGoal(''); setBudget(''); setError(''); }}>Use a different request</button>}
  {status && <div role="status">
   <p>{states[status.state] ?? status.state} · {status.disposition}</p>
   {enabled && status.binary && !!status.arguments?.length && <button type="button" disabled={busy} onClick={() => { void attach(); }}>Open session in grid</button>}
   {status.session_id && <p>Native session: <code>{status.session_id}</code></p>}
   {status.working_directory && <p>Private checkout: <code>{status.working_directory}</code></p>}
  </div>}
  {error && <p role="alert">{error}</p>}
  {attempted && <p>Checking status does not start or resume work. Using a different request clears this form and leaves existing jobs running; keep their saved IDs. Opening its grid pane reconnects the official client to the existing worker; it does not restart the job.</p>}
 </details>;
}
