import { useEffect, useRef, useState } from 'react';
import { api, type EvaluatorView } from '../utils/api';
import './EvaluatorPane.css';

export function EvaluatorPane() {
  const [view, setView] = useState<EvaluatorView | null>(null);
  const [error, setError] = useState('');
  const [question, setQuestion] = useState('');
  const [busy, setBusy] = useState(false);
  const [provider, setProvider] = useState('');
  const [model, setModel] = useState('');
  const [key, setKey] = useState('');
  const [follow, setFollow] = useState(true);
  const transcript = useRef<HTMLDivElement>(null);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      try { const next = await api.getEvaluator(); if (!stopped) { setView(next); setError(''); } }
      catch (e) { if (!stopped) setError(e instanceof Error ? e.message : 'Evaluator unavailable'); }
      if (!stopped) timer = setTimeout(() => { void refresh(); }, 15000);
    };
    void refresh();
    return () => { stopped = true; mounted.current = false; clearTimeout(timer); };
  }, []);
  useEffect(() => { if (follow && transcript.current) transcript.current.scrollTop = transcript.current.scrollHeight; }, [view?.entries.length, view?.entries[view.entries.length - 1]?.sequence, follow]);
  async function submit(repair: boolean) {
    setBusy(true); setError('');
    try {
      const next = repair ? await api.repairEvaluator(provider, model, key) : await api.askEvaluator(question);
      if (mounted.current) { setView(next); if (repair) setKey(''); else setQuestion(''); }
    } catch (e) { if (mounted.current) setError(e instanceof Error ? e.message : 'Evaluator unavailable'); }
    finally { if (mounted.current) { setBusy(false); setKey(''); } }
  }
  return <section className="evaluator-pane" aria-label="Independent evaluator" onKeyDown={e => e.stopPropagation()}>
    <header className="evaluator-header">
      <strong>Independent evaluator</strong>
      <span role="status">{view?.status ?? 'Connecting'}</span>
      <button type="button" onClick={() => { void api.downloadEvaluatorAudit().catch(e => setError(e instanceof Error ? e.message : "Audit unavailable")); }}>Download audit</button>
      <span className="evaluator-budget">{view?.calls_this_hour ?? 0}/6 model calls this hour</span>
      <label><input type="checkbox" checked={follow} onChange={e => setFollow(e.target.checked)} /> Follow</label>
    </header>
    <p className="evaluator-mission" title={view?.mission}>Always on mission: improve useful progress, explain steering, preserve task scope and required validation. Questions cannot change this mission.</p>
    {error && <p role="alert">{error}</p>}
    <div className="evaluator-body">
      <div ref={transcript} className="evaluator-transcript" role="log" aria-label="Evaluator audit and conversation" aria-live="polite">
        {view?.omitted ? <p>Showing recent entries; {view.omitted} earlier entries remain in the server audit journal.</p> : null}
        {view?.entries.map(entry => <article key={entry.sequence} className={`evaluator-entry evaluator-entry-${entry.kind}`}>
          <div className="evaluator-entry-meta"><time dateTime={entry.at}>{new Date(entry.at).toLocaleTimeString()}</time> · {entry.kind.replace(/_/g, ' ')}{entry.target ? ` · ${entry.target}` : ''}</div>
          <p>{entry.text}</p>
          {entry.input && <><strong>Exact steering input</strong><pre>{entry.input}</pre></>}
          {entry.receipt && <details><summary>Delivery evidence (not proof of execution)</summary><pre>{entry.receipt}</pre></details>}
        </article>)}
        {view && view.entries.length === 0 && <p>Watching this account’s sessions. No review or steering has been applied.</p>}
      </div>
      <div className="evaluator-controls">
        {view?.status === 'blocked' && <form onSubmit={e => { e.preventDefault(); void submit(true); }} className="evaluator-intervention">
          <strong>Intervention needed</strong><p>{view.blocker}</p>
          <label>Provider<select value={provider} onChange={e => setProvider(e.target.value)}>
            <option value="">Keep configured provider</option><option value="openai">OpenAI</option><option value="nvidia">NVIDIA</option><option value="rcc">RCC</option>
          </select></label>
          {provider && provider !== 'rcc' && <>
            <label>Model<input value={model} maxLength={128} onChange={e => setModel(e.target.value)} placeholder="Provider default" /></label>
            <label>API key<input type="password" value={key} autoComplete="off" maxLength={4096} onChange={e => setKey(e.target.value)} placeholder="Keep configured credential" /></label>
          </>}
          <button disabled={busy} type="submit">Retry after repair</button>
        </form>}
        <form onSubmit={e => { e.preventDefault(); void submit(false); }}>
          <label htmlFor="evaluator-question">Ask about the review</label>
          <textarea id="evaluator-question" value={question} maxLength={4000} rows={2} onChange={e => setQuestion(e.target.value)} placeholder="Why did you apply that steering?" />
          <button type="submit" disabled={busy || !question.trim()}>{busy ? 'Working…' : 'Ask evaluator'}</button>
        </form>
      </div>
    </div>
  </section>;
}
