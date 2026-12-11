import { useEffect, useState } from 'react';
import { api } from '../utils/api';
import { executionHostLabel } from '../utils/sessionIdentity';
import type { RecoveryRequest, SessionRecovery } from '../types';
import { Dialog } from './Dialog';
import './RecoveryDialog.css';

function unknownCheckpointMessage(reason?: string): string {
  switch (reason) {
    case 'native-claude-user-interrupt-recorded':
      return 'Claude Code recorded a user interruption for this turn. Review its progress before continuing.';
    case 'native-claude-tool-outcome-uncertain':
      return 'Claude Code recorded a tool call with no matching result. Check its effects before continuing.';
    case 'recording-paused':
      return 'Task capture is paused.';
    case 'native-identity-unavailable':
    case 'native-opencode-identity-unavailable':
      return 'WebMux could not verify the original provider conversation for automatic continuation.';
    default:
      return 'Task evidence is unavailable or has not been verified.';
  }
}

/** Recorded history stays plain text and is loaded only on an explicit click. */
export function RecoveryDialog({ sessionId, onClose }: { sessionId: string; onClose: () => void }) {
  const [value, setValue] = useState<SessionRecovery | null>(null);
  const [error, setError] = useState('');
  const [refresh, setRefresh] = useState(0);
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState('');
  const [approveRestart, setApproveRestart] = useState(false);
  const [approveReplay, setApproveReplay] = useState(false);
  const [shareContext, setShareContext] = useState(false);
  const [context, setContext] = useState('');
  useEffect(() => {
    const controller = new AbortController();
    setValue(null); setError('');
    setApproveRestart(false); setApproveReplay(false); setShareContext(false); setContext('');
    api.getSessionRecovery(sessionId, controller.signal).then(result => {
      if (!controller.signal.aborted) setValue(result);
    }).catch((cause: unknown) => {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : 'Cannot load recorded work');
    });
    return () => controller.abort();
  }, [sessionId, refresh]);
  const activity = value?.state?.activity;
  const task = value?.state?.task;
  const taskLabels = {
    'in-progress': 'Unfinished provider task', complete: 'Completed provider task',
    paused: 'Provider task paused', blocked: 'Provider task needs attention', unknown: 'Provider task status is unknown',
  };
  const recordedRoots = Object.entries(activity?.configuration?.roots ?? {}).filter(([name]) => name !== 'HOME');
  const refreshPreview = () => { setApproveRestart(false); setApproveReplay(false); setShareContext(false); setContext(''); setRefresh(count => count + 1); };
  const perform = async (kind: RecoveryRequest['kind']) => {
    if (!value?.state || value.host_revision == null || busy) return;
    if (kind === 'restart' ? !value.can_restart || !value.restart_selection || !approveRestart : !value.instance) return;
    if (kind !== 'restart' && !value.waiting) return;
    setBusy(true); setActionError('');
    try {
      const selected = kind === 'native' && shareContext ? context : '';
      if (new TextEncoder().encode(selected).length > 16 * 1024) throw new Error('Select at most 16 KiB of output to share.');
      const token = crypto.getRandomValues(new Uint8Array(16));
      token[6] = (token[6] & 15) | 64; token[8] = (token[8] & 63) | 128;
      const hex = Array.from(token, byte => byte.toString(16).padStart(2, '0')).join('');
      const id = `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
      const request: RecoveryRequest = { id, kind, revision: value.state.revision,
        host_revision: value.host_revision, instance: kind === 'restart' ? value.restart_selection! : value.instance!,
        confirm: kind === 'restart' ? approveRestart : kind === 'native-picker' ? true : kind === 'replay' ? approveReplay : shareContext, ...(selected ? { context: selected } : {}) };
      const result = await api.recoverSession(sessionId, request);
      if (result.outcome === 'uncertain' || kind === 'restart') { refreshPreview(); return; }
      onClose();
    } catch (cause) { setActionError(cause instanceof Error ? cause.message : 'Cannot continue this work'); refreshPreview(); }
    finally { setBusy(false); }
  };
  const reconnectManaged = async () => {
    setBusy(true); setActionError('');
    try {
      const pane = await api.reconnectSession(sessionId);
      try { sessionStorage.setItem('webmux-focused-session', pane.id); } catch { /* Live navigation remains available. */ }
      window.dispatchEvent(new CustomEvent('webmux-sessions-changed', { detail: { sessionId: pane.id } }));
      onClose();
    } catch (cause) { setActionError(cause instanceof Error ? cause.message : 'This managed job is not available on this host'); }
    finally { setBusy(false); }
  };
  const setAutomatic = async (enabled: boolean) => {
    setBusy(true); setActionError('');
    try { await api.setAutoRecovery(sessionId, enabled); refreshPreview(); }
    catch (cause) { setActionError(cause instanceof Error ? cause.message : 'Cannot save recovery preference'); }
    finally { setBusy(false); }
  };
  return <Dialog title="Recover work" onClose={onClose} dismissible={!busy} width={680}>
    <div className="recovery-content">
      {error && <p role="alert">{error}</p>}
      {actionError && <p role="alert">{actionError}</p>}
      {!value && !error && <p role="status">Loading recorded work…</p>}
      {value && <>
        <p>{value.message}</p>
        {value.lifecycle_owner === 'managed-native' && <button type="button" disabled={busy} onClick={() => { void reconnectManaged(); }}>Reconnect to managed job</button>}

        {value.warning && <p role="status">{value.warning}</p>}
        {task && <section aria-label="Provider task checkpoint">
          <p role="status">{taskLabels[task.status] ?? taskLabels.unknown}</p>
          {task.status === 'complete' && <p>{task.reason === 'native-journal-behind-checkpoint'
            ? 'The saved completion checkpoint is newer than the provider history. Manual recovery remains available.'
            : 'Manual recovery remains available.'}</p>}
          {task.status === 'blocked' && task.reason === 'native-codex-tool-outcome-uncertain' &&
            <p>Codex has no recorded result for a tool. Check its effects before continuing.</p>}
          {task.status === 'blocked' && task.reason === 'native-codex-shell-exit-unverified' &&
            <p>Codex reported that a shell process was still running. Check its effects before continuing.</p>}
          {task.status === 'blocked' && task.reason === 'native-codex-code-mode-effects-unverified' &&
            <p>Codex Code Mode has no recorded confirmation that its nested tools finished. Check their effects before continuing.</p>}
          {task.status === 'blocked' && task.reason === 'native-opencode-tool-outcome-uncertain' &&
            <p>OpenCode has no confirmed outcome for a tool. Check its effects before continuing.</p>}
          {task.status === 'unknown' && <p>{unknownCheckpointMessage(task.reason)}</p>}
        </section>}
        {!task && value.waiting && value.lifecycle_owner === 'webmux' &&
          <p>No saved provider checkpoint is available for automatic continuation.</p>}
        <dl className="recovery-details">
          <dt>Execution host</dt><dd>{executionHostLabel(value.hostname)}{` · ${value.transport.toUpperCase()}`}</dd>
          {value.project_label && <><dt>Window label</dt><dd>{value.project_label} (label only; see the observed working directory below)</dd></>}
          <dt>Session manager</dt><dd>{value.lifecycle_owner === 'webmux' ? 'WebMux' : ['saved-attachment', 'external-tmux'].includes(value.lifecycle_owner) ? 'Saved attachment' : value.lifecycle_owner === 'agent' ? 'Agent workspace' : value.lifecycle_owner === 'managed-native' ? 'Supervised coding job' : value.lifecycle_owner}</dd>
          {activity?.cwd && <><dt>Last observed working directory</dt><dd>{activity.cwd}</dd></>}
          {activity?.observed_at && <><dt>Last observation</dt><dd>{new Date(activity.observed_at).toLocaleString()}</dd></>}
          {activity && <><dt>Evidence</dt><dd>{activity.source === 'cli-native-state' ? 'Native coding CLI metadata' : 'Shell observation'}</dd></>}
        </dl>
        {activity?.command && <>
          <h3>Last observed command</h3>
          <pre className="recovery-command">{activity.command}</pre>
        </>}
        {activity?.cli && <dl className="recovery-details">
          <dt>Coding CLI</dt><dd>{activity.cli} {activity.cli_version}</dd>
          <dt>Recorded native session</dt><dd>{activity.native_session_id || 'No reliable native session ID was recorded.'}</dd>
          <dt>Conversation evidence</dt><dd>{activity.native_evidence === 'process-state'
            ? 'Observed in the running CLI process’s native state.'
            : activity.native_evidence === 'native-selection'
              ? 'Reported by the running Codex viewer and matched to its saved conversation.'
            : activity.native_evidence === 'native-hook'
              ? 'Reported by the coding CLI when the conversation started. Hooks can stop reporting later changes; automatic resume is unavailable.'
            : activity.native_evidence === 'launch-selector'
              ? 'Selected at launch. Later conversation changes have not been verified; automatic resume is unavailable.'
              : 'The current conversation could not be verified; automatic resume is unavailable.'}</dd>
          {activity.native_state_file && <><dt>Native state file</dt><dd>{activity.native_state_file}</dd></>}
          {recordedRoots.length > 0 && <><dt>Original CLI paths</dt><dd>{recordedRoots.map(([name, path]) => <div key={name}>{name}: {path || '(empty)'}</div>)}</dd></>}
        </dl>}
        {value.can_restart && value.lifecycle_owner === 'webmux' && <section aria-label="Restart unresponsive terminal">
          <h3>{value.waiting ? 'Refresh recovery helper' : 'Application not responding?'}</h3>
          {value.waiting && <p>If recovery reports an unsupported action after a WebMux update, restart this waiting terminal to load the current recovery helper, then refresh and select your saved conversation.</p>}
          <p>Restart ends all work in this terminal and opens a fresh terminal. Pending keystrokes and unsaved application state are discarded. Retained logs and saved native conversations remain available. This does not automatically resume the old conversation.</p>
          {!activity?.native_session_id && <p>No reliable conversation ID is recorded. After restarting, choose your saved conversation in the coding tool’s native picker.</p>}
          <label className="recovery-consent"><input type="checkbox" checked={approveRestart} disabled={busy}
            onChange={event => setApproveRestart(event.target.checked)} />
            I approve ending this terminal’s work and discarding pending input on {value.hostname}
          </label>
          <div className="recovery-actions"><button type="button" disabled={busy || !approveRestart}
            onClick={() => void perform('restart')}>Restart terminal</button></div>
        </section>}
        {value.history_available ? <>
          <h3>Previous terminal output</h3>
          <pre className="recovery-history" tabIndex={0} aria-label="Previous terminal output">{value.history}</pre>
        </> : <p>No retained terminal output is available. Existing native conversation information is shown above when recorded.</p>}
        {!activity && ['saved-attachment', 'external-tmux'].includes(value.lifecycle_owner) && <p>WebMux has not verified this saved attachment’s current process or protocol. Review its destination before attaching manually.</p>}
        {!activity && value.lifecycle_owner === 'webmux' && <p>No reliable command was recorded. Use any retained output to recover this session manually.</p>}
        {value.lifecycle_owner === 'webmux' && <label className="recovery-consent">
          <input type="checkbox" checked={value.state?.auto_resume ?? false} disabled={busy}
            onChange={event => void setAutomatic(event.target.checked)} />
          Automatically resume interrupted native coding conversations while session logging is enabled
        </label>}
        {value.lifecycle_owner === 'webmux' && <p>After a WebMux restart, verified unfinished tasks resume automatically while logging is enabled. Other tasks remain available for manual recovery.</p>}
        {value.lifecycle_owner === 'webmux' && activity?.cli && !activity.configuration?.executable &&
          <p role="status">This older session does not identify its original coding runtime. Automatic recovery is unavailable. Review the installed runtime before resuming manually.</p>}
        {value.waiting && value.lifecycle_owner === 'webmux' && <>
          {value.can_resume_cli && value.history_available && <>
            <label className="recovery-consent"><input type="checkbox" checked={shareContext} disabled={busy}
              onChange={event => {
                setShareContext(event.target.checked);
                if (event.target.checked && !context) setContext(new TextDecoder().decode(new TextEncoder().encode(value.history).slice(-(16 * 1024 - 4))));
              }} />
              I approve sharing the selected terminal output with {activity?.cli} when resuming
            </label>
            {shareContext && <textarea aria-label="Selected terminal output to share" value={context} disabled={busy}
              onChange={event => setContext(event.target.value)} rows={6} />}
          </>}
          {value.can_replay && <label className="recovery-consent"><input type="checkbox" checked={approveReplay} disabled={busy}
            onChange={event => setApproveReplay(event.target.checked)} />
            I approve running the displayed command again on {value.hostname} in {activity?.cwd}
          </label>}
          <div className="recovery-actions">
            {value.can_resume_cli && <button type="button" disabled={busy} onClick={() => void perform('native')}>Resume {activity?.cli} conversation</button>}
            {value.can_choose_native && <button type="button" disabled={busy} onClick={() => void perform('native-picker')}>Choose saved Codex conversation</button>}
            {value.can_replay && <button type="button" disabled={busy || !approveReplay} onClick={() => void perform('replay')}>Run recorded command</button>}
            <button type="button" disabled={busy} onClick={() => void perform('shell')}>Start a shell</button>
          </div>
        </>}
      </>}
      <div className="recovery-actions">
        <button type="button" disabled={busy} onClick={() => { setActionError(''); refreshPreview(); }}>Refresh</button>
        <button type="button" disabled={busy} onClick={onClose}>Close</button>
      </div>
      {busy && <p role="status">Contacting the execution host…</p>}
    </div>
  </Dialog>;
}
