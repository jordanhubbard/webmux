import { useOperatingMode } from '../contexts/OperatingModeContext';
import { useEffect, useState } from 'react';
import { api, type EvaluatorConnection } from '../utils/api';
import './EvaluatorSettings.css';

const defaults: Record<string, { base_url: string; model: string }> = {
  openrouter: { base_url: 'https://openrouter.ai/api/v1', model: 'openai/gpt-6.1-sol' },
  openai: { base_url: 'https://api.openai.com/v1', model: '' },
  anthropic: { base_url: 'https://api.anthropic.com/v1', model: '' },
  nvidia: { base_url: 'https://integrate.api.nvidia.com/v1', model: '' },
  'openai-compatible': { base_url: '', model: '' },
};
export function EvaluatorSettings() {
 const operating = useOperatingMode();
  const [value, setValue] = useState<EvaluatorConnection | null>(null);
  const [key, setKey] = useState('');
  const [clearKey, setClearKey] = useState(false);
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const validLimit = value != null && Number.isInteger(value.model_calls_per_hour) && value.model_calls_per_hour >= 1 && value.model_calls_per_hour <= 120;
  useEffect(() => { let active = true; void (async () => {
    try { const saved = await api.getEvaluatorConfig(); if (active) setValue(saved); }
    catch (e) { if (active) setError(e instanceof Error ? e.message : 'Model settings unavailable'); }
  })(); return () => { active = false; }; }, []);
  async function act(test: boolean) {
    if (!value || !validLimit) return;
    setBusy(true); setError(''); setNotice('');
    try {
      if (test) {
        const result = await api.testEvaluatorConfig();
        if (result.ok) setNotice(result.message); else setError(result.message);
      } else {
        const saved = await api.updateEvaluatorConfig({ provider: value.provider, base_url: value.base_url.trim(), model: value.model.trim(), revision: value.revision, model_calls_per_hour: value.model_calls_per_hour, resume_paused_goals: !!value.resume_paused_goals,
          ...(key ? { api_key: key } : {}), ...(clearKey ? { clear_api_key: true } : {}) });
        setValue(saved); setKey(''); setClearKey(false); setDirty(false);
        setNotice('Model connection saved on this server. It loads at startup and applies to running reviewers. Test the saved connection below.');
      }
    } catch (e) { setError(e instanceof Error ? e.message : 'Model settings unavailable'); }
    finally { setBusy(false); }
  }
  return <section className="evaluator-settings" aria-label="Evaluator model connection" onKeyDown={e => { e.stopPropagation(); if (e.key === 'Enter' && e.target instanceof HTMLInputElement) e.preventDefault(); }}>
    <h3>Evaluator model connection</h3>
    {!operating.coordinator && <p>Stored connection is inactive in Terminal mode. Select Agent coordinator mode above to enable model-assisted steering or test the connection.</p>}
    <p>Server-wide connection for the independent reviewer. It works with every coding CLI and is saved across service restarts. Saving here does not restart coding sessions.</p>
    {error && <p role="alert">{error}</p>}
    {notice && <p role="status">{notice}</p>}
    {value && <>
      <p>{value.configured ? 'A model connection is configured.' : 'No complete model connection is configured.'} {value.key_configured ? 'An API key is stored; its value is never returned.' : 'No API key is stored.'}</p>
      <div className="evaluator-connection-fields">
      <label>Model provider / protocol<select value={value.provider} disabled={busy} onChange={e => { const provider = e.target.value; setValue({ ...value, provider, ...defaults[provider] }); setDirty(true); setNotice(''); }}>
        <option value="">Select a provider</option><option value="openrouter">OpenRouter</option><option value="openai">OpenAI</option><option value="anthropic">Anthropic Messages</option><option value="nvidia">NVIDIA</option><option value="openai-compatible">Other OpenAI-compatible API</option>
      </select></label>
      <label>API base URL<input type="url" value={value.base_url} disabled={busy} onChange={e => { setValue({ ...value, base_url: e.target.value }); setDirty(true); }} placeholder="https://openrouter.ai/api/v1" /></label>
      <label>Model identifier<input value={value.model} maxLength={256} disabled={busy} onChange={e => { setValue({ ...value, model: e.target.value }); setDirty(true); }} placeholder="openai/gpt-6.1-sol" /></label>
      <label>API key<input type="password" value={key} autoComplete="new-password" maxLength={8192} disabled={busy || clearKey} onChange={e => { setKey(e.target.value); setDirty(true); }} placeholder={value.key_configured ? 'Leave blank to keep the stored key' : 'Enter the provider API key'} /></label>
      </div>
      <label>Model calls per hour (per account)<input type="number" min={1} max={120} step={1} value={value.model_calls_per_hour} disabled={busy} onChange={e => { setValue({ ...value, model_calls_per_hour: Number(e.target.value) }); setDirty(true); setNotice(''); }} /></label>
      <p className="evaluator-settings-hint">1–120 calls per rolling hour for each account's reviewer, including questions (at most two questions per hour). Default: 6. Saving or restarting preserves spent calls and steering cooldowns. Lowering the limit can delay the next model call until enough earlier calls expire. Observation and receipt maintenance continue while capped. Saved connection tests make a separate provider request.</p>
      <label className="evaluator-key-clear"><input type="checkbox" checked={!!value.resume_paused_goals} disabled={busy} onChange={e => { setValue({ ...value, resume_paused_goals: e.target.checked }); setDirty(true); setNotice(''); }} /> Automatically resume paused Codex goals</label>
      <p className="evaluator-settings-hint">Authorizes the reviewer to resume an existing paused goal in Agent coordinator mode, preserving its scope and budget. Blocked, limited and completed goals remain ineligible. Other coding CLIs continue to receive advice through their supported controls.</p>
      {!validLimit && <p role="alert">Enter a whole number from 1 to 120 for model calls per hour.</p>}
      {value.key_configured && <label className="evaluator-key-clear"><input type="checkbox" checked={clearKey} disabled={busy} onChange={e => { setClearKey(e.target.checked); setKey(''); setDirty(true); }} /> Remove the stored API key</label>}
      <p className="evaluator-settings-hint">Changing provider or API URL requires a replacement key or explicit removal of the stored key. Loopback OpenAI-compatible services can run without a key.</p>
      <div className="evaluator-settings-actions">
        <button type="button" disabled={busy || !dirty || !validLimit} onClick={() => { void act(false); }}>{busy ? 'Working…' : 'Save model connection'}</button>
        <button type="button" disabled={busy || dirty || !value.configured || !operating.coordinator} onClick={() => { void act(true); }}>Test saved connection</button>
      </div>
      {dirty && <p className="evaluator-settings-hint">Model connection changes are unsaved. Use “Save model connection” before testing.</p>}
    </>}
  </section>;
}
