import { useEffect, useRef, useState } from 'react';
import { api, type EvaluatorView } from '../utils/api';
import './EvaluatorPane.css';

function dispatchKey(entry: EvaluatorView['entries'][number]): string | undefined {
  if (!entry.receipt || !entry.target?.startsWith('opencode:')) return;
  try {
    const receipt = JSON.parse(entry.receipt);
    if (typeof receipt?.task_id === 'string' && typeof receipt.dispatch_id === 'string') {
      return JSON.stringify([entry.target, receipt.task_id, receipt.dispatch_id]);
    }
  } catch {
    // Older audit entries can contain free-form evidence.
  }
}

export function EvaluatorPane({ onConfigure }: { onConfigure?: () => void }) {
  const [view, setView] = useState<EvaluatorView | null>(null);
  const [error, setError] = useState('');
  const [question, setQuestion] = useState('');
  const [busy, setBusy] = useState(false);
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
      const next = repair ? await api.repairEvaluator('', '', '') : await api.askEvaluator(question);
      if (mounted.current) { setView(next); if (!repair) setQuestion(''); }
    } catch (e) { if (mounted.current) setError(e instanceof Error ? e.message : 'Evaluator unavailable'); }
    finally { if (mounted.current) { setBusy(false); } }
  }
  const observedSteps = new Set(view?.entries
    .filter(entry => entry.kind === 'opencode_model_step')
    .map(dispatchKey)
    .filter(key => key !== undefined));
  return <section className="evaluator-pane" aria-label="Independent evaluator" onKeyDown={e => e.stopPropagation()}>
    <header className="evaluator-header">
      <strong>Independent evaluator</strong>
      <span role="status">{view?.status ?? 'Connecting'}</span>
      {view?.provider && <span className="evaluator-model">{view.provider} · {view.model}</span>}
      <button type="button" onClick={() => { void api.downloadEvaluatorAudit().catch(e => setError(e instanceof Error ? e.message : "Audit unavailable")); }}>Download audit</button>
      <span className="evaluator-budget">{view?.calls_this_hour ?? 0}/{view?.model_calls_per_hour ?? 6} model attempts this hour</span>
      <label><input type="checkbox" checked={follow} onChange={e => setFollow(e.target.checked)} /> Follow</label>
    </header>
    <p className="evaluator-mission" title={view?.mission}>Always on mission: improve useful progress, explain steering, preserve task scope and required validation. Questions cannot change this mission.</p>
    {view?.last_observed && <p className="evaluator-observation">Last session observation: <time dateTime={view.last_observed}>{new Date(view.last_observed).toLocaleString()}</time></p>}
    {view?.model_wait_reason && view.next_evaluation && <p className="evaluator-model-wait">{view.model_wait_reason === 'call_limit' ? 'Hourly model-call limit reached.' : 'Between scheduled model reviews.'} Session observation continues. Model review is eligible after <time dateTime={view.next_evaluation}>{new Date(view.next_evaluation).toLocaleString()}</time>; steering requires a new review.</p>}
    {error && <p role="alert">{error}</p>}
    <div className="evaluator-body">
      <div ref={transcript} className="evaluator-transcript" role="log" aria-label="Evaluator audit and conversation" aria-live="polite">
        {view?.omitted ? <p>Showing recent entries; {view.omitted} earlier entries remain in the server audit journal.</p> : null}
        {view?.entries.map(entry => {
          const openCodeDelivery = entry.kind === 'native_receipt' && entry.target?.startsWith('opencode:');
          const openCodeStep = entry.kind === 'opencode_model_step';
          const stepKey = openCodeDelivery ? dispatchKey(entry) : undefined;
          const label = openCodeDelivery ? 'steering delivered' : openCodeStep ? 'model-step result' : entry.kind.replace(/_/g, ' ');
          const evidenceLabel = openCodeStep ? 'Model-step evidence' : openCodeDelivery ? 'Delivery evidence' : 'Delivery evidence (not proof of execution)';
          return <article key={entry.sequence} className={`evaluator-entry evaluator-entry-${entry.kind}`}>
            <div className="evaluator-entry-meta"><time dateTime={entry.at}>{new Date(entry.at).toLocaleTimeString()}</time> · {label}{entry.target ? ` · ${entry.target}` : ''}</div>
            <p>{entry.text}</p>
            {openCodeDelivery && (!stepKey || !observedSteps.has(stepKey)) && <p>Model-step result unconfirmed.</p>}
            {entry.input && <><strong>Exact steering input</strong><pre>{entry.input}</pre></>}
            {entry.receipt && <details><summary>{evidenceLabel}</summary><pre>{entry.receipt}</pre></details>}
          </article>;
        })}
        {view && view.entries.length === 0 && <p>Watching this account’s sessions. No review or steering has been applied.</p>}
      </div>
      <div className="evaluator-controls">
        {view?.status === 'blocked' && <div className="evaluator-intervention">
          <strong>{view.blocker_code === 'not_configured' ? 'Configure the reviewer' : 'Intervention needed'}</strong>
          {onConfigure ? <button type="button" onClick={onConfigure}>Open evaluator settings</button> : <p>Ask a server administrator to open Settings → Evaluator model connection.</p>}
          <p>{view.blocker}</p>
          {view.blocker_code !== 'not_configured' && <button disabled={busy} type="button" onClick={() => { void submit(true); }}>Retry after repair</button>}
        </div>}
        <form onSubmit={e => { e.preventDefault(); void submit(false); }}>
          <label htmlFor="evaluator-question">Ask about the review</label>
          <textarea id="evaluator-question" value={question} maxLength={4000} rows={2} onChange={e => setQuestion(e.target.value)} placeholder="Why did you apply that steering?" />
          <button type="submit" disabled={busy || !question.trim()}>{busy ? 'Working…' : 'Ask evaluator'}</button>
        </form>
      </div>
    </div>
  </section>;
}
