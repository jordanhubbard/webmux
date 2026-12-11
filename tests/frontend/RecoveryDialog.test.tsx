import { createRef } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { RecoveryDialog } from '@frontend/components/RecoveryDialog';
import { TerminalActions } from '@frontend/components/TerminalActions';
import type { TerminalHandle } from '@frontend/components/Terminal';
import { api } from '@frontend/utils/api';
import type { SessionRecovery } from '@frontend/types';

function evidence(sessionId = 'one'): SessionRecovery {
  return {
    session_id: sessionId, hostname: 'worker.example', transport: 'ssh', lifecycle_owner: 'webmux',
    message: 'Review the recorded activity and available history before continuing.',
    history: '<img src=x onerror="execute()">', history_available: true, shell_ready: false,
    can_resume_cli: false, can_replay: false,
    state: { revision: 4, pending: true, auto_resume: false,
      activity: { command: 'printf previous', cwd: '/project', source: 'shell-integration',
        observed_at: '2026-11-09T12:00:00Z', running: true, replayable: true } },
  };
}

afterEach(() => vi.restoreAllMocks());

it('shows provider task completion without starting recovery and preserves the manual action', async () => {
  const value = waitingEvidence();
  value.state!.task = { provider: 'codex', native_session_id: 'native-id', task_id: 'turn-one', status: 'complete' };
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
  const recover = vi.spyOn(api, 'recoverSession');
  render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
  expect(await screen.findByRole('region', { name: 'Provider task checkpoint' })).toHaveTextContent('Completed provider task');
  expect(screen.getByRole('button', { name: 'Resume codex conversation' })).toBeEnabled();
  expect(recover).not.toHaveBeenCalled();
});

it.each([
  { provider: 'opencode', reason: 'native-opencode-tool-outcome-uncertain', message: /OpenCode has no confirmed outcome for a tool/ },
  { provider: 'codex', reason: 'native-codex-tool-outcome-uncertain', message: /Codex has no recorded result for a tool/ },
  { provider: 'codex', reason: 'native-codex-shell-exit-unverified', message: /Codex reported that a shell process was still running/ },
  { provider: 'codex', reason: 'native-codex-code-mode-effects-unverified', message: /Codex Code Mode has no recorded confirmation that its nested tools finished/ },
])('explains an uncertain $provider tool result and keeps recovery explicit', async ({ provider, reason, message }) => {
  const value = waitingEvidence();
  value.state!.activity!.cli = provider;
  value.state!.task = { provider, native_session_id: 'native-id', task_id: 'turn-one', status: 'blocked', reason };
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
  const recover = vi.spyOn(api, 'recoverSession');
  render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
  expect(await screen.findByText(message)).toBeVisible();
  expect(screen.getByRole('button', { name: `Resume ${provider} conversation` })).toBeEnabled();
  expect(recover).not.toHaveBeenCalled();
});

it.each([
  { reason: 'native-claude-tool-outcome-uncertain', message: 'Claude Code recorded a tool call with no matching result. Check its effects before continuing.' },
  { reason: 'native-claude-user-interrupt-recorded', message: 'Claude Code recorded a user interruption for this turn. Review its progress before continuing.' },
])('explains Claude recovery evidence ($reason) and keeps recovery explicit', async ({ reason, message }) => {
  const value = waitingEvidence();
  value.state!.activity!.cli = 'claude';
  value.state!.task = { provider: 'claude', status: 'unknown', reason };
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
  const recover = vi.spyOn(api, 'recoverSession');
  render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
  expect(await screen.findByText(message)).toBeVisible();
  expect(screen.getByRole('button', { name: 'Resume claude conversation' })).toBeEnabled();
  expect(recover).not.toHaveBeenCalled();
});

it.each([
  { reason: undefined, message: 'No saved provider checkpoint is available for automatic continuation.' },
  { reason: 'native-identity-unavailable', message: 'WebMux could not verify the original provider conversation for automatic continuation.' },
  { reason: 'native-opencode-identity-unavailable', message: 'WebMux could not verify the original provider conversation for automatic continuation.' },
])('explains absent recovery evidence ($reason) without selecting a conversation', async ({ reason, message }) => {
  const value = waitingEvidence();
  value.can_resume_cli = false;
  value.can_replay = false;
  const activity = value.state!.activity!;
  activity.native_session_id = undefined;
  if (reason) {
    const provider = reason === 'native-opencode-identity-unavailable' ? 'opencode' : 'codex';
    activity.cli = provider;
    value.state!.task = { provider, status: 'unknown', reason };
  }
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
  const recover = vi.spyOn(api, 'recoverSession');
  render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
  expect(await screen.findByText(message)).toBeVisible();
  expect(screen.queryByRole('button', { name: /^Resume .* conversation$/ })).toBeNull();
  expect(screen.getByRole('button', { name: 'Start a shell' })).toBeEnabled();
  expect(recover).not.toHaveBeenCalled();
});

it.each(['saved-attachment', 'external-tmux'])('keeps %s history read-only even if stale flags offer native actions', async lifecycleOwner => {
  const value = { ...waitingEvidence(), lifecycle_owner: lifecycleOwner, can_restart: true };
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
  const recover = vi.spyOn(api, 'recoverSession');
  render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
  expect(await screen.findByLabelText('Previous terminal output')).toHaveTextContent(value.history);
  expect(screen.queryByRole('button', { name: /Resume .* conversation|Run recorded command|Start a shell|Restart terminal/ })).toBeNull();
  expect(recover).not.toHaveBeenCalled();
});

it('shows an unknown execution host without guessing from a retained viewer', async () => {
  const value = { ...evidence(), hostname: '', lifecycle_owner: 'saved-attachment' };
  value.state!.activity = undefined;
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
  render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
  expect(await screen.findByText('Unknown execution host · SSH')).toBeVisible();
  expect(screen.getByText('Saved attachment', { exact: true })).toBeVisible();
  expect(screen.getByText(/has not verified this saved attachment/)).toBeVisible();
  expect(screen.queryByText(/left running|External tmux/)).toBeNull();
});

describe('recorded work preview', () => {

  it('loads only after an explicit click, including while disconnected, and renders history as text', async () => {
    const load = vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(evidence());
    const terminalRef = createRef<TerminalHandle>();
    render(<TerminalActions sessionId="one" terminalRef={terminalRef} connected={false} transcriptEnabled={false} />);
    expect(load).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
    expect(await screen.findByText('printf previous')).toBeDefined();
    expect(screen.getByText('/project')).toBeDefined();
    expect(screen.getByText('worker.example · SSH')).toBeDefined();
    expect(screen.getByLabelText('Previous terminal output').textContent).toBe(evidence().history);
    expect(document.querySelector('img')).toBeNull();
    expect(load).toHaveBeenCalledOnce();
  });

  it('ignores an old response after switching sessions', async () => {
    let finishOld!: (value: SessionRecovery) => void;
    const load = vi.spyOn(api, 'getSessionRecovery')
      .mockImplementationOnce(() => new Promise(resolve => { finishOld = resolve; }))
      .mockResolvedValueOnce({ ...evidence('two'), hostname: 'new-worker.example' });
    const view = render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
    const signal = load.mock.calls[0][1];
    view.rerender(<RecoveryDialog sessionId="two" onClose={vi.fn()} />);
    expect(await screen.findByText('new-worker.example · SSH')).toBeDefined();
    await act(async () => finishOld({ ...evidence(), hostname: 'old-worker.example' }));
    expect(signal?.aborted).toBe(true);
    expect(screen.queryByText('old-worker.example · SSH')).toBeNull();
  });

  it('offers refresh after a failed read and preserves an explicit missing-command fallback', async () => {
    const value = { ...evidence(), state: undefined };
    const load = vi.spyOn(api, 'getSessionRecovery').mockRejectedValueOnce(new Error('Cannot reach server')).mockResolvedValueOnce(value);
    render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('Cannot reach server');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
    expect(await screen.findByText(/No reliable command was recorded/)).toBeDefined();
    expect(screen.getByLabelText('Previous terminal output').textContent).toBe(value.history);
  });
});

function waitingEvidence(): SessionRecovery {
  const value = evidence();
  return { ...value, waiting: true, host_revision: 17, instance: 'waiting-worker', can_resume_cli: true, can_replay: true,
    state: { ...value.state!, activity: { ...value.state!.activity!, cli: 'codex', native_session_id: 'native-id' } } };
}

describe('native conversation evidence', () => {
  it.each([undefined, 0, 1])('keeps unbound configuration %s manual and explains the runtime uncertainty', async version => {
    const value = waitingEvidence();
    value.state!.activity!.configuration = version === undefined ? undefined : { version, roots: { HOME: '/original-home' } };
    vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
    const recover = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
    const close = vi.fn();
    render(<RecoveryDialog sessionId="one" onClose={close} />);
    expect(await screen.findByText(/older session does not identify its original coding runtime/)).toBeVisible();
    expect(recover).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Resume codex conversation' }));
    await waitFor(() => expect(close).toHaveBeenCalledOnce());
    expect(recover).toHaveBeenCalledWith('one', expect.objectContaining({ kind: 'native', revision: 4, host_revision: 17, instance: 'waiting-worker', confirm: false }));
    expect(recover.mock.calls[0][1]).not.toHaveProperty('context');
  });

  it('keeps a bound runtime eligible without the legacy warning or a preview-side recovery request', async () => {
    const value = waitingEvidence();
    value.state!.activity!.configuration = { version: 2, roots: { HOME: '/original-home' }, executable: { path: '/original/codex', sha256: 'a'.repeat(64) } };
    vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
    const recover = vi.spyOn(api, 'recoverSession');
    render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
    expect(await screen.findByRole('button', { name: 'Resume codex conversation' })).toBeEnabled();
    expect(screen.queryByText(/older session does not identify its original coding runtime/)).toBeNull();
    expect(recover).not.toHaveBeenCalled();
  });

  it.each([
    ['launch-selector', /Selected at launch.*automatic resume is unavailable/],
    ['process-state', /Observed in the running CLI process/],
    ['native-hook', /Reported by the coding CLI.*automatic resume is unavailable/],
    [undefined, /current conversation could not be verified/],
  ] as const)('explains %s evidence without treating a recorded selector as current state', async (source, explanation) => {
    const value = waitingEvidence();
    value.state!.activity!.native_evidence = source;
    vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
    render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
    expect(await screen.findByText(explanation)).toBeDefined();
    expect(screen.getByText('native-id')).toBeDefined();
    expect(screen.getByRole('button', { name: 'Resume codex conversation' })).toBeEnabled();
  });
});

describe('continuation approval', () => {

  it('resumes the selected native conversation without transmitting history by default', async () => {
    vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waitingEvidence());
    const recover = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
    const close = vi.fn();
    render(<RecoveryDialog sessionId="one" onClose={close} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Resume codex conversation' }));
    await waitFor(() => expect(close).toHaveBeenCalledOnce());
    expect(recover).toHaveBeenCalledWith('one', expect.objectContaining({ kind: 'native', revision: 4, host_revision: 17, instance: 'waiting-worker', confirm: false }));
    expect(recover.mock.calls[0][1]).not.toHaveProperty('context');
  });

  it('requires approval before replay and keeps transcript consent separate', async () => {
    vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waitingEvidence());
    const recover = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
    render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
    const run = await screen.findByRole('button', { name: 'Run recorded command' });
    expect(run).toBeDisabled();
    expect(recover).not.toHaveBeenCalled();
    fireEvent.click(screen.getByLabelText(/I approve running the displayed command/));
    expect(run).toBeEnabled();
    expect(screen.getByLabelText(/I approve sharing the selected terminal output/)).not.toBeChecked();
    fireEvent.click(run);
    await waitFor(() => expect(recover).toHaveBeenCalledWith('one', expect.objectContaining({ kind: 'replay', confirm: true })));
    expect(recover.mock.calls[0][1]).not.toHaveProperty('context');
  });

  it('transmits only selected text after handoff approval and a resume click', async () => {
    vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waitingEvidence());
    const recover = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
    render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
    fireEvent.click(await screen.findByLabelText(/I approve sharing the selected terminal output/));
    fireEvent.change(screen.getByLabelText('Selected terminal output to share'), { target: { value: 'selected context only' } });
    expect(recover).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Resume codex conversation' }));
    await waitFor(() => expect(recover).toHaveBeenCalledWith('one', expect.objectContaining({ kind: 'native', confirm: true, context: 'selected context only' })));
  });

  it('saves automatic resume only after opting in', async () => {
    vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waitingEvidence());
    const save = vi.spyOn(api, 'setAutoRecovery').mockResolvedValue({ auto_resume: true });
    render(<RecoveryDialog sessionId="one" onClose={vi.fn()} />);
    const automatic = await screen.findByLabelText(/Automatically resume interrupted native coding conversations/);
    expect(automatic).not.toBeChecked();
    expect(save).not.toHaveBeenCalled();
    fireEvent.click(automatic);
    await waitFor(() => expect(save).toHaveBeenCalledWith('one', true));
  });
});

it('requires explicit confirmation to replace a live terminal and refreshes before offering resume', async () => {
  const live = { ...evidence(), transport: 'local', live: true, can_restart: true,
    restart_selection: 'a'.repeat(64), host_revision: 7, project_label: 'old-project', waiting: false };
  const load = vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(live);
  const restart = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
  const close = vi.fn();
  render(<RecoveryDialog sessionId="one" onClose={close} />);
  const button = await screen.findByRole('button', { name: 'Restart terminal' });
  expect(button).toBeDisabled();
  expect(screen.getByText(/No reliable conversation ID is recorded/)).toBeDefined();
  expect(screen.getByText(/old-project \(label only/)).toBeDefined();
  expect(screen.queryByRole('button', { name: /Resume .* conversation/ })).toBeNull();
  fireEvent.click(screen.getByLabelText(/I approve ending this terminal/));
  expect(button).toBeEnabled();
  fireEvent.click(button);
  await waitFor(() => expect(restart).toHaveBeenCalledOnce());
  expect(restart.mock.calls[0][1]).toMatchObject({ kind: 'restart', confirm: true, instance: live.restart_selection });
  await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
  expect(close).not.toHaveBeenCalled();
  expect(await screen.findByRole('button', { name: 'Restart terminal' })).toBeDisabled();
});

it('offers the native picker when a saved Codex conversation has no recorded ID', async () => {
  const value = waitingEvidence();
  value.can_resume_cli = false;
  value.can_choose_native = true;
  value.state!.activity!.native_session_id = undefined;
  value.message = 'Choose the saved conversation in Codex’s native picker.';
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(value);
  const recover = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
  const close = vi.fn();
  render(<RecoveryDialog sessionId="one" onClose={close} />);
  expect(await screen.findByRole('button', { name: 'Choose saved Codex conversation' })).toBeEnabled();
  expect(screen.queryByRole('button', { name: 'Resume codex conversation' })).toBeNull();
  expect(recover).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Choose saved Codex conversation' }));
  await waitFor(() => expect(recover).toHaveBeenCalledOnce());
  expect(recover.mock.calls[0][1]).toMatchObject({ kind: 'native-picker', confirm: true, revision: 4, host_revision: 17 });
  expect(recover.mock.calls[0][1].context).toBeUndefined();
  expect(recover.mock.calls[0][1].native_session_id).toBeUndefined();
  await waitFor(() => expect(close).toHaveBeenCalledOnce());
});

it('recovers a managed view through checked attachment instead of replay', async () => {
 vi.spyOn(api,'getSessionRecovery').mockResolvedValue({...evidence(),lifecycle_owner:'managed-native',can_resume_cli:false,can_replay:false,waiting:false});
 const attach=vi.spyOn(api,'reconnectSession').mockResolvedValue({id:'one'} as Awaited<ReturnType<typeof api.reconnectSession>>);
 const replay=vi.spyOn(api,'recoverSession');const close=vi.fn();
 render(<RecoveryDialog sessionId="one" onClose={close} />);
 fireEvent.click(await screen.findByRole('button',{name:'Reconnect to managed job'}));
 await waitFor(() => expect(close).toHaveBeenCalledOnce());
 expect(attach).toHaveBeenCalledExactlyOnceWith('one');
 expect(replay).not.toHaveBeenCalled();
 expect(screen.queryByRole('button',{name:'Start a shell'})).toBeNull();
});
