import { ManagedJobSettings } from './ManagedJobSettings';
import { useEffect, useState } from 'react';
import { useOperatingMode } from '../contexts/OperatingModeContext';
import { api, type HandoffValidationPolicy, type MigrationPolicy, type MigrationWorker } from '../utils/api';

export function MigrationPolicySettings({ onSessionOpened }: { onSessionOpened?: () => void } = {}) {
 const mode = useOperatingMode();
 const [saved, setSaved] = useState<MigrationPolicy | null>(null);
 const [source, setSource] = useState(false);
 const [receive, setReceive] = useState(false);
 const [automatic, setAutomatic] = useState(false);
 const [peers, setPeers] = useState('');
 const [validation, setValidation] = useState('[]');
 const [worker, setWorker] = useState('null');
 const [busy, setBusy] = useState(false);
 const [error, setError] = useState('');
 const [notice, setNotice] = useState('');
 const [prerequisites, setPrerequisites] = useState<Array<{ id: string; message: string }>>([]);
 async function readPrerequisites() {
  const value = await api.getMigrations();
  const failures = value.migrations.filter(m => m.prerequisite && m.message).map(m => ({ id: m.plan.proposal.id, message: m.message! }));
  setPrerequisites(failures);
  setNotice(failures.length ? 'Last recorded migration prerequisites; viewing status does not retry work.' : 'No migration prerequisite failures have been recorded by this running server.');
 }
 function apply(value: MigrationPolicy) {
  setSaved(value); setSource(value.allow_source); setReceive(value.allow_receive);
  setAutomatic(value.automatic); setPeers(value.peers.join(', '));
  setValidation(JSON.stringify(value.validation_policies, null, 2));
  setWorker(JSON.stringify(value.worker ?? null, null, 2));
 }
 useEffect(() => {
  let active = true;
  void api.getMigrationPolicy().then(value => { if (active) apply(value); })
   .catch((e: unknown) => { if (active) setError(e instanceof Error ? e.message : 'Migration policy unavailable'); });
  return () => { active = false; };
 }, []);
 async function reload() {
  setBusy(true); setError(''); setNotice('');
  try { apply(await api.getMigrationPolicy()); }
  catch (e) { setError(e instanceof Error ? e.message : 'Migration policy unavailable'); }
  finally { setBusy(false); }
 }
 async function save() {
  if (!saved) return;
  setBusy(true); setError(''); setNotice('');
  try {
   const parsed: unknown = JSON.parse(validation);
   if (!Array.isArray(parsed)) throw new Error('Validation policies must be a JSON array.');
   const parsedWorker: unknown = JSON.parse(worker);
   if (parsedWorker !== null && (typeof parsedWorker !== 'object' || Array.isArray(parsedWorker))) throw new Error('Local worker configuration must be a JSON object or null.');
   const value = await api.updateMigrationPolicy({
    allow_source: source, allow_receive: receive, automatic, worker: parsedWorker as MigrationWorker | null,
    peers: peers.split(',').map(peer => peer.trim()).filter(Boolean),
    validation_policies: parsed as HandoffValidationPolicy[], revision: saved.revision,
   });
   apply(value); setNotice('Migration policy saved for your account on this server.');
  } catch (e) { setError(e instanceof Error ? e.message : 'Could not save migration policy'); }
  finally { setBusy(false); }
 }
 return <section className="evaluator-settings" aria-labelledby="migration-policy-heading">
  <h3 id="migration-policy-heading">Move existing work between hosts</h3>
  <p>Migration preserves the original task, checkpoints its progress and verifies that source execution has stopped before another host continues. Only managed Codex jobs with a matching validation policy are eligible. Other sessions continue on their current host.</p>
  {!mode.coordinator && <p>Migration is inactive in Terminal mode.</p>}
  {saved && !saved.managed_linux_supported && <p>This host does not support managed job migration. Its saved policy remains inactive here.</p>}
  {error && <p role="alert">{error}</p>}
  {notice && <p role="status">{notice}</p>}
  {prerequisites.map(p => <p role="status" key={p.id}>Last migration attempt {p.id.slice(0, 12)}: {p.message}</p>)}
  {saved && <>
   <label><input type="checkbox" checked={source} disabled={busy} onChange={e => { setSource(e.target.checked); if (!e.target.checked) setAutomatic(false); setNotice(''); }} /> Allow moving this account’s managed jobs to approved peers</label>
   <label><input type="checkbox" checked={receive} disabled={busy} onChange={e => { setReceive(e.target.checked); setNotice(''); }} /> Allow receiving managed jobs from approved peers</label>
   <label><input type="checkbox" checked={automatic} disabled={busy || !source} onChange={e => { setAutomatic(e.target.checked); setNotice(''); }} /> Let the steering agent initiate eligible migrations</label>
   <label htmlFor="migration-peers">Approved peer IDs, separated by commas</label>
   <input id="migration-peers" value={peers} disabled={busy} onChange={e => { setPeers(e.target.value); setNotice(''); }} />
   <p>Peers also require their own authenticated migration permission in Manage servers. Automatic migration lets the reviewer enqueue eligible moves. The migration driver checks receiver setup before pausing the source and preserves the original task and required validation. Provider credentials remain local to each host.</p>
   <details>
    <summary>Required result validation</summary>
    <label htmlFor="migration-validation">Validation policies (JSON)</label>
    <textarea id="migration-validation" className="steering-guidance-editor" rows={10} value={validation} spellCheck={false} disabled={busy} onChange={e => { setValidation(e.target.value); setNotice(''); }} />
    <p>Each policy fixes an original scope digest, timeout, required command arguments and executable SHA-256 digests. Commands run as this server’s service account. At least one policy is required to move work from this host.</p>
    <p>Editing or removing a current policy preserves the exact policy already bound to an in-flight migration. The working agent cannot choose its own acceptance commands.</p>
   </details>
   <details>
    <summary>Local managed worker setup</summary>
    <label htmlFor="migration-worker">Local worker configuration (JSON)</label>
    <textarea id="migration-worker" className="steering-guidance-editor" rows={8} value={worker} spellCheck={false} disabled={busy} onChange={e => { setWorker(e.target.value); setNotice(''); }} />
    <p>New managed source jobs and receiving require an official Codex binary and its SHA-256 digest, an account home, a private local native configuration template, a work root and a runtime root. Provider credentials come from this host’s template. A fresh private home receives configuration and authentication files; conversation history comes from the verified task checkpoint.</p>
   </details>
   <ManagedJobSettings enabled={mode.coordinator && saved.managed_linux_supported && !!saved.worker} onSessionOpened={onSessionOpened} />
   <div className="evaluator-settings-actions">
    <button type="button" disabled={busy} onClick={() => { void save(); }}>Save migration policy</button>
    <button type="button" disabled={busy} onClick={() => { void reload(); }}>Reload migration policy</button>
    <button type="button" disabled={busy} onClick={() => { setBusy(true); setError(''); void readPrerequisites().catch((e: unknown) => setError(e instanceof Error ? e.message : 'Migration status unavailable')).finally(() => setBusy(false)); }}>Show migration status</button>
   </div>
  </>}
 </section>;
}
