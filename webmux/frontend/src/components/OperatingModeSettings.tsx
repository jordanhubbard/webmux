import { useState } from 'react';
import { useOperatingMode } from '../contexts/OperatingModeContext';

export function OperatingModeSettings() {
  const mode = useOperatingMode();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function change(value: string) {
    if (value !== 'terminal' && value !== 'coordinator') return;
    setBusy(true);
    setError('');
    try {
      await mode.setMode(value);
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Mode change could not be confirmed');
    } finally {
      setBusy(false);
    }
  }

  return <section className="evaluator-settings" aria-label="WebMux operating mode">
    <h3>WebMux operating mode</h3>
    <label htmlFor="webmux-operating-mode">Operating mode</label>
    <select id="webmux-operating-mode" value={mode.value?.mode ?? 'terminal'} disabled={busy || !mode.value}
      onChange={e => { void change(e.target.value); }}>
      <option value="terminal">Terminal — local and remote multiplexer</option>
      <option value="coordinator">Agent coordinator — assisted coordination</option>
    </select>
    <p>Terminal mode provides the local/remote grid, federation, logging and display without a model connection. Agent discovery, agent coordination and model steering are off.</p>
    <p>Agent coordinator mode adds the independent reviewer, agent messaging, project claims and resource reservations. It requires a model connection for intelligent steering. Provider outages leave terminals and existing coding jobs running.</p>
    <p>Mode changes apply immediately and are saved separately from model credentials. Saving a provider connection never enables coordinator mode.</p>
    {(error || mode.error) && <p role="alert">{error || mode.error}</p>}
    {busy && <p role="status">Applying operating mode…</p>}
  </section>;
}
