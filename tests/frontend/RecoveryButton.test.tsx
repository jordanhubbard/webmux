import { afterEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { RecoveryButton } from '@frontend/components/RecoveryButton';
import { ApiError, api } from '@frontend/utils/api';
import type { Session, SessionRecovery } from '@frontend/types';

function waiting(overrides: Partial<SessionRecovery> = {}): SessionRecovery {
  return {
    session_id: 'one', hostname: 'worker.example', transport: 'local', lifecycle_owner: 'webmux',
    live: true, waiting: true, host_revision: 8, instance: 'instance', message: '',
    history: 'private terminal output', history_available: true, shell_ready: false,
    can_resume_cli: true, can_replay: true, state: { revision: 4, pending: true, auto_resume: false },
    ...overrides,
  };
}

afterEach(() => vi.restoreAllMocks());

it('shows a rejected provider upgrade in a portaled dialog without retrying', async () => {
  const message = 'the original coding CLI executable is missing or changed; recover manually after verifying the provider upgrade';
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waiting());
  const recover = vi.spyOn(api, 'recoverSession').mockRejectedValue(new ApiError(message, 400, { error: message }));
  const { container } = render(<div style={{ overflow: 'hidden', height: 24 }}><RecoveryButton sessionId="one" /></div>);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));

  const dialog = await screen.findByRole('dialog', { name: 'Could not recover work' });
  expect(dialog).toHaveAttribute('open');
  expect(container).not.toContainElement(dialog);
  expect(screen.getByRole('alert')).toHaveTextContent(message);
  expect(recover).toHaveBeenCalledTimes(1);

  fireEvent.click(screen.getByRole('button', { name: 'Close could not recover work' }));
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Recover work' })).toBeEnabled();
  expect(recover).toHaveBeenCalledTimes(1);
});

it.each([
  { options: {}, kind: 'native', message: 'Opening the saved conversation in the terminal.' },
  { options: { can_resume_cli: false, can_choose_native: true }, kind: 'native-picker', message: 'Select your saved conversation in the terminal.' },
  { options: { can_resume_cli: false }, kind: 'shell', message: 'Opening a shell in the terminal.' },
])('recovers through $kind on one click without forwarding history', async ({ options, kind, message }) => {
  const preview = vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waiting(options));
  const recover = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
  render(<RecoveryButton sessionId="one" />);
  expect(preview).not.toHaveBeenCalled();
  const button = screen.getByRole('button', { name: 'Recover work' });
  fireEvent.click(button);
  fireEvent.click(button);
  expect(await screen.findByRole('status')).toHaveTextContent(message);
  expect(recover).toHaveBeenCalledExactlyOnceWith('one', {
    id: expect.stringMatching(/^[a-f0-9-]{36}$/), kind, confirm: true, revision: 4, host_revision: 8, instance: 'instance',
  });
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
});

it('opens a disconnected terminal and recovers after its helper becomes ready', async () => {
  const notYetPending = { ...waiting().state!, pending: false };
  vi.spyOn(api, 'getSessionRecovery')
    .mockResolvedValueOnce(waiting({ live: false, waiting: false, state: notYetPending }))
    .mockResolvedValueOnce(waiting({ waiting: false, state: notYetPending }))
    .mockResolvedValueOnce(waiting());
  const reconnect = vi.spyOn(api, 'reconnectInactiveSession').mockResolvedValue({ id: 'one' } as Session);
  const recover = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  expect(await screen.findByRole('status')).toHaveTextContent('Opening the saved conversation in the terminal.');
  expect(reconnect).toHaveBeenCalledExactlyOnceWith('one');
  expect(recover).toHaveBeenCalledTimes(1);
});

it('keeps a recorded coding conversation waiting when Recover cannot reopen it', async () => {
  const state = {
    ...waiting().state!,
    activity: { cli: 'claude', source: 'host', observed_at: '', running: true, replayable: false },
  };
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waiting({ can_resume_cli: false, state }));
  const recover = vi.spyOn(api, 'recoverSession').mockResolvedValue({ outcome: 'consumed' });
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('The terminal is still waiting.');
  expect(recover).not.toHaveBeenCalled();
});

it('offers a separate shell choice after a rejected native recovery and binds it to a fresh preview', async () => {
  const message = 'the native Claude conversation is missing or belongs to a different project';
  const rejected = waiting({ state: { ...waiting().state!, revision: 6, intent: { id: 'native-request', outcome: 'rejected' } } });
  const fresh = waiting({ ...rejected, host_revision: 11, state: { ...rejected.state!, revision: 8 } });
  const preview = vi.spyOn(api, 'getSessionRecovery')
    .mockResolvedValueOnce(waiting()).mockResolvedValueOnce(rejected).mockResolvedValueOnce(fresh);
  const recover = vi.spyOn(api, 'recoverSession')
    .mockRejectedValueOnce(new ApiError(message, 400, { error: message }))
    .mockResolvedValueOnce({ outcome: 'consumed' });
  render(<RecoveryButton sessionId="one" />);
  expect(screen.queryByRole('button', { name: 'Open a shell instead' })).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  const fallback = await screen.findByRole('button', { name: 'Open a shell instead' });
  expect(screen.getByRole('alert')).toHaveTextContent(message);
  expect(recover).toHaveBeenCalledTimes(1);
  fireEvent.click(fallback);
  expect(await screen.findByRole('status')).toHaveTextContent('Opening a shell in the terminal.');
  expect(preview).toHaveBeenCalledTimes(3);
  expect(recover).toHaveBeenNthCalledWith(2, 'one', {
    id: expect.any(String), kind: 'shell', confirm: true, revision: 8, host_revision: 11, instance: 'instance',
  });
  expect(recover.mock.calls[1][1].id).not.toBe(recover.mock.calls[0][1].id);
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
});

it.each(['requested', 'uncertain', 'consumed'])('does not offer a shell after a native error with a %s receipt', async (outcome) => {
  const message = 'Native recovery could not finish.';
  const preview = vi.spyOn(api, 'getSessionRecovery').mockResolvedValueOnce(waiting())
    .mockResolvedValueOnce(waiting({ state: { ...waiting().state!, intent: { outcome } } }));
  const recover = vi.spyOn(api, 'recoverSession').mockRejectedValueOnce(new ApiError(message, 400, { error: message }));
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  expect(await screen.findByRole('alert')).toHaveTextContent(message);
  await vi.waitFor(() => expect(preview).toHaveBeenCalledTimes(2));
  expect(screen.queryByRole('button', { name: 'Open a shell instead' })).not.toBeInTheDocument();
  expect(recover).toHaveBeenCalledTimes(1);
});

it('rechecks shell availability when a waiting terminal changed after the refusal', async () => {
  const rejected = waiting({ state: { ...waiting().state!, intent: { outcome: 'rejected' } } });
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValueOnce(waiting()).mockResolvedValueOnce(rejected)
    .mockResolvedValueOnce(waiting({ state: { ...waiting().state!, intent: { outcome: 'uncertain' } } }));
  const recover = vi.spyOn(api, 'recoverSession').mockRejectedValueOnce(new ApiError('Missing native conversation', 400, { error: 'Missing native conversation' }));
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Open a shell instead' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('The waiting terminal changed.');
  expect(recover).toHaveBeenCalledTimes(1);
});

it('retries a refused broker revision once on the same waiting worker', async () => {
  const view = waiting();
  vi.spyOn(api, 'getSessionRecovery')
    .mockResolvedValueOnce(view)
    .mockResolvedValueOnce(waiting({ state: { ...view.state!, revision: 5 } }));
  const recover = vi.spyOn(api, 'recoverSession')
    .mockRejectedValueOnce(new ApiError('Recovery state changed.', 409, { code: 'recovery-preview-stale' }))
    .mockResolvedValueOnce({ outcome: 'consumed' });
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  expect(await screen.findByRole('status')).toHaveTextContent('Opening the saved conversation in the terminal.');
  expect(recover).toHaveBeenCalledTimes(2);
  expect(recover).toHaveBeenNthCalledWith(2, 'one', { ...recover.mock.calls[0][1], revision: 5 });
});

const otherConversation = {
  source: 'host', observed_at: '', running: false, replayable: false, native_session_id: 'other',
};
it.each<{ title: string; change: Partial<NonNullable<SessionRecovery['state']>> }>([
  { title: 'a changed conversation', change: { activity: otherConversation } },
  { title: 'another recovery request', change: { intent: { outcome: 'requested' } } },
])('does not retry with $title', async ({ change }) => {
  const view = waiting();
  const fresh = waiting({ state: { ...view.state!, revision: 5, ...change } });
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValueOnce(view).mockResolvedValueOnce(fresh);
  const recover = vi.spyOn(api, 'recoverSession')
    .mockRejectedValueOnce(new ApiError('Recovery state changed.', 409, { code: 'recovery-preview-stale' }));
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Recovery state changed.');
  expect(recover).toHaveBeenCalledTimes(1);
});

it('reattaches a supervised job through its own lifecycle manager', async () => {
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waiting({ lifecycle_owner: 'managed-native', waiting: false }));
  const reconnect = vi.spyOn(api, 'reconnectInactiveSession').mockResolvedValue({ id: 'replacement' } as Session);
  const recover = vi.spyOn(api, 'recoverSession');
  const reveal = vi.fn();
  window.addEventListener('webmux-sessions-changed', reveal);
  try {
    render(<RecoveryButton sessionId="one" />);
    fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
    expect(await screen.findByRole('status')).toHaveTextContent('Terminal reconnected.');
    expect(reconnect).toHaveBeenCalledExactlyOnceWith('one');
    expect(reveal).toHaveBeenCalledWith(expect.objectContaining({ detail: { sessionId: 'replacement' } }));
    expect(recover).not.toHaveBeenCalled();
  } finally {
    window.removeEventListener('webmux-sessions-changed', reveal);
  }
});

it('leaves a connected terminal alone and does not make another uncertain request', async () => {
  const preview = vi.spyOn(api, 'getSessionRecovery').mockResolvedValueOnce(waiting({ waiting: false, state: undefined }));
  const recover = vi.spyOn(api, 'recoverSession');
  const reconnect = vi.spyOn(api, 'reconnectInactiveSession');
  render(<RecoveryButton sessionId="one" />);
  const button = screen.getByRole('button', { name: 'Recover work' });
  fireEvent.click(button);
  expect(await screen.findByRole('status')).toHaveTextContent('Terminal is already connected.');
  const state = { ...waiting().state!, intent: { outcome: 'uncertain' } };
  preview.mockResolvedValueOnce(waiting({ state }));
  fireEvent.click(button);
  expect(await screen.findByRole('alert')).toHaveTextContent('Recovery may have started.');
  expect(recover).not.toHaveBeenCalled();
  expect(reconnect).not.toHaveBeenCalled();
});

it.each([false, true])('reads the exact consumed receipt after a lost reply with stale retry %s', async (stale) => {
  const view = waiting();
  let acceptedID = '';
  const preview = vi.spyOn(api, 'getSessionRecovery').mockImplementation(async () =>
    waiting({ waiting: false, state: { ...view.state!, intent: { id: acceptedID, outcome: 'consumed' } } }));
  preview.mockResolvedValueOnce(view);
  const recover = vi.spyOn(api, 'recoverSession');
  if (stale) {
    preview.mockResolvedValueOnce(waiting({ state: { ...view.state!, revision: 5 } }));
    recover.mockRejectedValueOnce(new ApiError('Recovery state changed.', 409, { code: 'recovery-preview-stale' }));
  }
  recover.mockImplementationOnce(async (_, input) => {
    acceptedID = input.id;
    throw new Error('Cannot reach server');
  });
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));

  expect(await screen.findByRole('status')).toHaveTextContent('Opening the saved conversation in the terminal.');
  expect(preview).toHaveBeenCalledTimes(stale ? 3 : 2);
  expect(recover).toHaveBeenCalledTimes(stale ? 2 : 1);
  expect(new Set(recover.mock.calls.map(([, request]) => request.id))).toEqual(new Set([acceptedID]));
});

it.each([
  { title: 'a foreign consumed action', intent: { id: 'another-action', outcome: 'consumed' } },
  { title: 'an old receipt without an action ID', intent: { outcome: 'consumed' } },
  { title: 'an unavailable receipt', intent: null },
])('reports an uncertain outcome for $title without resending', async ({ intent }) => {
  const view = waiting();
  const preview = vi.spyOn(api, 'getSessionRecovery').mockResolvedValueOnce(view);
  if (intent) {
    preview.mockResolvedValueOnce(waiting({ state: { ...view.state!, intent } }));
  } else {
    preview.mockRejectedValueOnce(new Error('Cannot reach server'));
  }
  const recover = vi.spyOn(api, 'recoverSession').mockRejectedValueOnce(new Error('Cannot reach server'));
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));

  expect(await screen.findByRole('alert')).toHaveTextContent('Recovery may have started.');
  expect(preview).toHaveBeenCalledTimes(2);
  expect(recover).toHaveBeenCalledTimes(1);
});

it('reports that its own request is pending after a lost reply without resending', async () => {
  const view = waiting();
  let requestedID = '';
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValueOnce(view).mockImplementationOnce(async () =>
    waiting({ state: { ...view.state!, intent: { id: requestedID, outcome: 'requested' } } }));
  const recover = vi.spyOn(api, 'recoverSession').mockImplementationOnce(async (_, input) => {
    requestedID = input.id;
    throw new Error('Cannot reach server');
  });
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  expect(await screen.findByRole('status')).toHaveTextContent('Recovery is already in progress.');
  expect(recover).toHaveBeenCalledTimes(1);
});

it('reports the native launch failure without sending another recovery request', async () => {
  const message = 'The recovered application exited with an error. Check the terminal for details.';
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waiting({
    waiting: false, shell_ready: true, message,
    state: { ...waiting().state!, pending: false, disposition: 'native-recovery-failed' },
  }));
  const recover = vi.spyOn(api, 'recoverSession');
  render(<RecoveryButton sessionId="one" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));
  expect(await screen.findByRole('alert')).toHaveTextContent(message);
  expect(recover).not.toHaveBeenCalled();
});

it('reviews a completed managed handoff without reconnecting or replaying the source', async () => {
  const view = waiting({
    managed_review: true,
    lifecycle_owner: 'managed-native',
    waiting: false,
    message: 'The destination finished this task.',
  });
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(view);
  const history = vi.spyOn(api, 'getSessionRecoveryHistory').mockResolvedValue({
    ...view,
    history: 'Codex\nReview finished.',
    history_available: true,
  });
  const reconnect = vi.spyOn(api, 'reconnectInactiveSession');
  const recover = vi.spyOn(api, 'recoverSession');

  render(<RecoveryButton sessionId="managed-source" />);
  fireEvent.click(screen.getByRole('button', { name: 'Recover work' }));

  const dialog = await screen.findByRole('dialog', { name: 'Saved Codex conversation excerpt' });
  expect(dialog.textContent).toContain('Review finished.');
  expect(history).toHaveBeenCalledWith('managed-source', expect.any(AbortSignal));
  expect(reconnect).not.toHaveBeenCalled();
  expect(recover).not.toHaveBeenCalled();
});
