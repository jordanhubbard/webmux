import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MigrationPolicySettings } from '@frontend/components/MigrationPolicySettings';
import { CoordinatorModeFixture } from './operatingModeFixture';
const mock = vi.hoisted(() => ({ getMigrations: vi.fn(), getMigrationPolicy: vi.fn(), updateMigrationPolicy: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: mock }));
const original = { allow_source: false, allow_receive: false, automatic: false, peers: [], validation_policies: [], revision: 'p1', managed_linux_supported: true, path: 'config/handoff.yaml' };
beforeEach(() => { vi.resetAllMocks(); mock.getMigrationPolicy.mockResolvedValue(original); });
it('requires explicit save and preserves revision while selecting receive peers', async () => {
 mock.updateMigrationPolicy.mockResolvedValue({ ...original, allow_receive: true, peers: ['worker-one', 'worker-two'], revision: 'p2' });
 render(<MigrationPolicySettings />, { wrapper: CoordinatorModeFixture });
 const receive = await screen.findByLabelText('Allow receiving managed jobs from approved peers');
 fireEvent.click(receive);
 fireEvent.change(screen.getByLabelText('Approved peer IDs, separated by commas'), { target: { value: 'worker-one, worker-two' } });
 expect(mock.updateMigrationPolicy).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole('button', { name: 'Save migration policy' }));
 await waitFor(() => expect(mock.updateMigrationPolicy).toHaveBeenCalledWith({ allow_source: false, allow_receive: true, automatic: false, worker: null, peers: ['worker-one', 'worker-two'], validation_policies: [], revision: 'p1' }));
 await screen.findByRole('status'); expect(receive).toBeChecked();
 expect(screen.getByLabelText('Let the steering agent initiate eligible migrations')).toBeDisabled();
});
it('keeps unsaved policy after a concurrent edit until explicit reload', async () => {
 mock.updateMigrationPolicy.mockRejectedValue(new Error('Migration policy changed; reload before saving'));
 render(<MigrationPolicySettings />, { wrapper: CoordinatorModeFixture });
 const peers = await screen.findByLabelText('Approved peer IDs, separated by commas');
 fireEvent.change(peers, { target: { value: 'my-worker' } });
 fireEvent.click(screen.getByRole('button', { name: 'Save migration policy' }));
 await screen.findByRole('alert'); expect(peers).toHaveValue('my-worker');
 mock.getMigrationPolicy.mockResolvedValue({ ...original, peers: ['other-worker'], revision: 'p2' });
 fireEvent.click(screen.getByRole('button', { name: 'Reload migration policy' }));
 await waitFor(() => expect(peers).toHaveValue('other-worker'));
});
it('clears automatic initiation when source permission is revoked', async () => {
 mock.getMigrationPolicy.mockResolvedValue({ ...original, allow_source: true, automatic: true });
 render(<MigrationPolicySettings />, { wrapper: CoordinatorModeFixture });
 const source = await screen.findByLabelText('Allow moving this account’s managed jobs to approved peers');
 const automatic = screen.getByLabelText('Let the steering agent initiate eligible migrations');
 expect(automatic).toBeChecked(); fireEvent.click(source);
 expect(automatic).not.toBeChecked(); expect(automatic).toBeDisabled();
 expect(mock.updateMigrationPolicy).not.toHaveBeenCalled();
});

it('shows owner prerequisite hints without advancing or changing a migration', async () => {
 mock.getMigrations.mockResolvedValue({ migrations: [{ plan: { proposal: { id: 'a'.repeat(64) } }, state: 'proposed', prerequisite: 'private_worker_paths_required', message: 'Check private worker paths and parent permissions' }] });
 render(<MigrationPolicySettings />, { wrapper: CoordinatorModeFixture });
 fireEvent.click(await screen.findByRole('button', { name: 'Show migration status' }));
 expect(await screen.findByText(/Check private worker paths and parent permissions/)).toBeVisible();
 expect(mock.updateMigrationPolicy).not.toHaveBeenCalled();
});
