import { useEffect, useState } from 'react';
import { useOperatingMode } from '../contexts/OperatingModeContext';
import { api, type EvaluatorGuidance } from '../utils/api';
import './EvaluatorSettings.css';
import './SteeringGuidanceSettings.css';

export function SteeringGuidanceSettings() {
 const mode = useOperatingMode();
 const [saved, setSaved] = useState<EvaluatorGuidance | null>(null);
 const [content, setContent] = useState('');
 const [busy, setBusy] = useState(false);
 const [error, setError] = useState('');
 const [notice, setNotice] = useState('');
 const bytes = new TextEncoder().encode(content).length;
 const dirty = saved !== null && saved.content !== content;
 useEffect(() => {
  let active = true;
  void api.getEvaluatorGuidance().then(value => { if (active) { setSaved(value); setContent(value.content); } }).catch((e: unknown) => { if (active) setError(e instanceof Error ? e.message : 'Steering skills unavailable'); });
  return () => { active = false; };
 }, []);
 async function reload() {
  setBusy(true); setError(''); setNotice('');
  try { const value = await api.getEvaluatorGuidance(); setSaved(value); setContent(value.content); }
  catch (e) { setError(e instanceof Error ? e.message : 'Steering skills unavailable'); }
  finally { setBusy(false); }
 }
 async function save() {
  if (!saved || bytes > 32768) return;
  setBusy(true); setError(''); setNotice('');
  try {
   const value = await api.updateEvaluatorGuidance({ content, revision: saved.revision });
   setSaved(value); setContent(value.content); setNotice('Steering skills saved on this server. Reviewers reload them at startup and after edits.');
  } catch (e) { setError(e instanceof Error ? e.message : 'Could not save steering skills'); }
  finally { setBusy(false); }
 }
 return <section className="evaluator-settings" aria-labelledby="steering-skills-heading">
  <h3 id="steering-skills-heading">Steering skills (AGENTS.md)</h3>
  <p className="evaluator-settings-hint">Server-wide Markdown guidance for the independent steering agent. Customize its workflows and defaults; its fixed mission, existing tasks and permissions remain authoritative.</p>
  {!mode.coordinator && <p className="evaluator-settings-hint">Saved skills are inactive in Terminal mode.</p>}
  {error && <p role="alert">{error}</p>}
  {notice && <p role="status">{notice}</p>}
  {saved ? <>
   <label htmlFor="steering-skills">Steering instructions</label>
   <textarea id="steering-skills" className="steering-guidance-editor" spellCheck={false} value={content} disabled={busy} aria-describedby="steering-skills-help" onChange={e => { setContent(e.target.value); setNotice(''); }} />
   <p id="steering-skills-help" className="evaluator-settings-hint">Stored as {saved.path} on this server. {bytes.toLocaleString()} / 32,768 UTF-8 bytes. File edits and API updates are also loaded by the reviewer.</p>
   {bytes > 32768 && <p role="alert">Steering instructions must fit within 32,768 UTF-8 bytes.</p>}
   <div className="evaluator-settings-actions">
    <button type="button" disabled={busy || !dirty || bytes > 32768} onClick={() => { void save(); }}>Save steering skills</button>
    <button type="button" disabled={busy} onClick={() => { setContent(saved.default_content); setNotice(''); }}>Use starter skills</button>
    <button type="button" disabled={busy} onClick={() => { void reload(); }}>Reload saved skills</button>
   </div>
   {dirty && <p className="evaluator-settings-hint">Skills have unsaved changes. Use “Save steering skills” to apply them.</p>}
  </> : <button type="button" disabled={busy} onClick={() => { void reload(); }}>Reload saved skills</button>}
 </section>;
}
