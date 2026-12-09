import { afterEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { CoordinationDialog, type CoordinationStatus } from '@frontend/components/CoordinationDialog';
import { api } from '@frontend/utils/api';

afterEach(() => vi.restoreAllMocks());

it('reopens an owned built-in window without offering provider selection', async () => {
  vi.spyOn(api, 'getCoordination').mockResolvedValue({ enabledProviders: [], defaultLaunchProvider: 'webmux', defaultView: 'all', projects: [{
    provider: 'webmux', name: 'Current project', seats: [{ id: 'owned', title: 'My terminal', status: 'connected', minimized: true }],
  }] });
  const reopen = vi.spyOn(api, 'attachCoordinatedSession').mockResolvedValue({ id: 'owned', kind: 'terminal', owner: 'owner',
    transport: 'local', host_id: '', hostname: 'localhost', username: 'owner', key_id: '', cols: 80, rows: 24, row: 0, col: 0,
    state: 'connected', created_at: '', updated_at: '', title: 'My terminal', persistent: true, minimized: false });
  render(<CoordinationDialog inline onClose={vi.fn()} />);
  expect(await screen.findByText('Current project')).toBeVisible();
  expect(screen.queryByRole('combobox')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Reopen' }));
  await waitFor(() => expect(reopen).toHaveBeenCalledWith('owned'));
});

it('refuses unsupported inventories without rendering provider advertisements or empty success', async () => {
  const unsupported = { defaultLaunchProvider: 'webmux', enabledProviders: ['unavailable-provider'], defaultView: 'all',
    message: 'Untrusted coordinator advertisement', projects: [{ provider: 'unavailable-provider', name: 'Foreign topology', seats: [] }] };
  vi.spyOn(api, 'getCoordination').mockResolvedValue(unsupported as unknown as CoordinationStatus);
  render(<CoordinationDialog inline onClose={vi.fn()} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('does not support the built-in WebMux coordination inventory');
  expect(screen.queryByText('Foreign topology')).toBeNull();
  expect(screen.queryByText('Untrusted coordinator advertisement')).toBeNull();
  expect(screen.queryByText('No WebMux terminals are open.')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Reopen' })).toBeNull();
});
