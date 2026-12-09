import { useEffect, useState } from 'react';
import { useOperatingMode } from '../contexts/OperatingModeContext';
import { api, type ClaudeCoordinatorConfiguration } from '../utils/api';
import './EvaluatorSettings.css';

export function ClaudeCoordinatorSettings() {
  const operating = useOperatingMode();
  const [value, setValue] = useState<ClaudeCoordinatorConfiguration | null>(null);
  const [ids, setIDs] = useState('');
  const [dirty, setDirty] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  useEffect(() => {
    let active = true;
    void api.getClaudeCoordinatorConfig().then(saved => {
      if (active) { setValue(saved); setIDs((saved.profile.session_ids ?? []).join('\n')); }
    }).catch(e => { if (active) setError(e instanceof Error ? e.message : 'Native Claude settings unavailable'); });
    return () => { active = false; };
  }, []);
  async function act(check: boolean) {
    if (!value) return;
    setBusy(true); setError(''); setNotice('');
    try {
      if (check) {
        const result = await api.getClaudeCoordinatorSessions();
        setNotice(`${result.sessions.length} enrolled conversations are accessible.${result.partial ? ' Some enrolled conversations are unavailable; check their native version, session IDs and file permissions.' : ''}`);
      } else {
        const session_ids = ids.split(/[\s,]+/).filter(Boolean);
        const saved = await api.updateClaudeCoordinatorConfig({ ...value.profile, session_ids });
        setValue({ ...value, profile: saved }); setIDs(saved.session_ids.join('\n')); setDirty(false);
        setNotice(operating.coordinator ? 'Native Claude access saved and applied to running reviewers.' : 'Native Claude access saved; it stays inactive in Terminal mode.');
      }
    } catch (e) { setError(e instanceof Error ? e.message : 'Native Claude settings unavailable'); }
    finally { setBusy(false); }
  }
  return <details className="evaluator-settings" onKeyDown={e => {
    e.stopPropagation();
    if (e.key === 'Enter' && e.target instanceof HTMLInputElement) e.preventDefault();
  }}>
    <summary>Advanced: native Claude access</summary>
    <p>The reviewer uses its server model connection above. This source uses the service account’s existing local Claude sessions; it needs no additional model API key.</p>
    {!operating.coordinator && <p>Saved native access is inactive in Terminal mode.</p>}
    <p>Scope: conversation workflow advice, subject to Claude’s own permission controls. Task migration is outside this source’s capabilities.</p>
    {error && <p role="alert">{error}</p>}
    {notice && <p role="status">{notice}</p>}
    {value && <>
      <p>Qualified native version: {value.native_version}. {value.supported ? 'Available on this Linux server.' : 'This platform is not yet qualified for native Claude advice.'}</p>
      <div className="evaluator-connection-fields">
        <label>WebMux account<input value={value.profile.owner} disabled={busy || !value.supported} onChange={e => { setValue({ ...value, profile: { ...value.profile, owner: e.target.value } }); setDirty(true); }} /></label>
        <label>Claude configuration directory<input value={value.profile.config_directory} disabled={busy || !value.supported} onChange={e => { setValue({ ...value, profile: { ...value.profile, config_directory: e.target.value } }); setDirty(true); }} /></label>
        <label>Enrolled Claude conversation IDs<textarea value={ids} rows={3} disabled={busy || !value.supported} onChange={e => { setIDs(e.target.value); setDirty(true); }} /></label>
      </div>
      <p className="evaluator-settings-hint">Use exact IDs from “claude agents --json”, one per line. Access uses OS user {value.profile.native_uid}; authority files and directories must have safe ownership and permissions.</p>
      <label className="evaluator-key-clear"><input type="checkbox" checked={value.profile.enabled} disabled={busy || !value.supported} onChange={e => { setValue({ ...value, profile: { ...value.profile, enabled: e.target.checked } }); setDirty(true); }} /> Observe the enrolled Claude conversations</label>
      <label className="evaluator-key-clear"><input type="checkbox" checked={value.profile.allow_advice} disabled={busy || !value.supported} onChange={e => { setValue({ ...value, profile: { ...value.profile, allow_advice: e.target.checked } }); setDirty(true); }} /> Allow workflow advice in enrolled conversations</label>
      <div className="evaluator-settings-actions">
        <button type="button" disabled={busy || !dirty || !value.supported} onClick={() => { void act(false); }}>Save native Claude access</button>
        <button type="button" disabled={busy || dirty || !value.profile.enabled || !operating.coordinator} onClick={() => { void act(true); }}>Check saved session access</button>
      </div>
    </>}
  </details>;
}
