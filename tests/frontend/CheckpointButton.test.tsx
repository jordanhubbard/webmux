import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { CheckpointButton } from '@frontend/components/CheckpointButton';
import type { SessionRecovery } from '@frontend/types';
import { api } from '@frontend/utils/api';

const waiting: SessionRecovery = {
  session_id: 'session', hostname: 'localhost', transport: 'local', lifecycle_owner: 'webmux',
  history: '', history_available: false, shell_ready: false, message: '',
  can_resume_cli: true, can_replay: false, waiting: true, instance: 'waiting', host_revision: 12,
  state: { revision: 5, pending: true, auto_resume: false },
};

it('creates, renames, restores and removes session checkpoints', async () => {
  const saved = { id: 'saved', name: 'Before update', automatic: false, can_restore: true };
  const renamed = { ...saved, name: 'Ready to deploy' };
  const automatic = { id: 'automatic', name: 'Automatic checkpoint', automatic: true, can_restore: true };
  const list = (items: typeof saved[]) => ({ items, can_create: true });
  vi.spyOn(api, 'getSessionCheckpoints').mockResolvedValue(list([automatic]));
  const edit = vi.spyOn(api, 'editSessionCheckpoint')
    .mockResolvedValueOnce(list([automatic, saved]))
    .mockResolvedValueOnce(list([automatic, renamed]))
    .mockResolvedValueOnce(list([renamed]));
  vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waiting);
  const restore = vi.spyOn(api, 'restoreSessionCheckpoint').mockResolvedValue({ outcome: 'consumed' });

  render(<CheckpointButton sessionId="session" />);
  fireEvent.click(screen.getByRole('button', { name: 'Checkpoints' }));
  await screen.findByText('Automatic checkpoint');
  const dialog = screen.getByRole('dialog', { name: 'Checkpoints' });
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Checkpoint name' }), { target: { value: saved.name } });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Create checkpoint' }));
  const created = await screen.findByText(saved.name);
  fireEvent.click(within(created.closest('li')!).getByRole('button', { name: 'Rename' }));
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Checkpoint name' }), { target: { value: renamed.name } });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Save name' }));
  await waitFor(() => expect(edit).toHaveBeenNthCalledWith(2, 'session', saved.id, renamed.name));
  await screen.findByRole('button', { name: 'Create checkpoint' });
  const automaticRow = screen.getByText(automatic.name).closest('li')!;
  fireEvent.click(within(automaticRow).getByRole('button', { name: 'Delete' }));
  await waitFor(() => expect(screen.queryByText(automatic.name)).toBeNull());
  expect(edit).toHaveBeenNthCalledWith(1, 'session', null, saved.name);
  expect(edit).toHaveBeenNthCalledWith(3, 'session', automatic.id, null);

  const row = screen.getByText(renamed.name).closest('li')!;
  fireEvent.click(within(row).getByRole('button', { name: 'Restore' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(restore).toHaveBeenCalledOnce();
  expect(restore).toHaveBeenCalledWith('session', renamed.id, expect.objectContaining({
    kind: 'native', instance: 'waiting', revision: 5, host_revision: 12, confirm: true,
  }));
});

it.each(['matching', 'unrelated', 'missing'])('reads the %s receipt after a lost Restore reply', async (receipt) => {
  vi.spyOn(api, 'getSessionCheckpoints').mockResolvedValue({ can_create: true, items: [
    { id: 'saved', name: 'Before update', automatic: false, can_restore: true },
  ] });
  const status = vi.spyOn(api, 'getSessionRecovery').mockResolvedValue(waiting);
  const restore = vi.spyOn(api, 'restoreSessionCheckpoint').mockImplementation(async (_session, _checkpoint, input) => {
    if (receipt !== 'missing') {
      status.mockResolvedValue({
        ...waiting,
        state: {
          ...waiting.state!,
          intent: { id: receipt === 'matching' ? input.id : 'another-action', outcome: 'consumed' },
        },
      });
    }
    throw new TypeError('Failed to fetch');
  });

  render(<CheckpointButton sessionId="session" />);
  fireEvent.click(screen.getByRole('button', { name: 'Checkpoints' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Restore' }));

  if (receipt === 'matching') {
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  } else {
    expect(await screen.findByRole('alert')).toHaveTextContent('Recovery may have started. Check the terminal before continuing.');
    expect(screen.getByRole('dialog', { name: 'Checkpoints' })).toBeVisible();
  }
  expect(status).toHaveBeenCalledTimes(2);
  expect(restore).toHaveBeenCalledOnce();
});
