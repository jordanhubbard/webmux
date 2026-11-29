import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ExternalAttachmentDialog } from '@frontend/components/ExternalAttachmentDialog';
import type { Session } from '@frontend/types';
const mock = vi.hoisted(() => ({ reconnectSession: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: mock }));
const session = { id: 'saved-window', title: 'Saved external window' } as Session;
const preview = { selection: 'reviewed-selection', server: '/private/first.sock', target: 'kept', session: '$0', status: 'changed' as const };
beforeEach(() => { vi.resetAllMocks(); });
describe('external attachment review', () => {
  it('shows the destination and leaves the current viewer alone until deliberate approval', () => {
    const close = vi.fn(), changed = vi.fn();
    render(<ExternalAttachmentDialog session={session} preview={preview} onClose={close} onReconnected={changed} />);
    expect(screen.getByText('/private/first.sock')).toBeInTheDocument();
    expect(screen.getByText('kept ($0)')).toBeInTheDocument();
    expect(mock.reconnectSession).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(close).toHaveBeenCalled(); expect(changed).not.toHaveBeenCalled();
  });
  it('submits only the reviewed selection for the original window', async () => {
    mock.reconnectSession.mockResolvedValue(session);
    const changed = vi.fn();
    render(<ExternalAttachmentDialog session={session} preview={preview} onClose={vi.fn()} onReconnected={changed} />);
    fireEvent.click(screen.getByRole('button', { name: 'Attach reviewed session' }));
    await waitFor(() => expect(changed).toHaveBeenCalledWith(session));
    expect(mock.reconnectSession).toHaveBeenCalledWith('saved-window', undefined, 'reviewed-selection');
  });
  it('keeps an uncertain or stale selection for inspection without retrying', async () => {
    mock.reconnectSession.mockRejectedValue(new Error('destination changed'));
    const changed = vi.fn();
    render(<ExternalAttachmentDialog session={session} preview={preview} onClose={vi.fn()} onReconnected={changed} />);
    fireEvent.click(screen.getByRole('button', { name: 'Attach reviewed session' }));
    await screen.findByRole('alert');
    expect(changed).not.toHaveBeenCalled();
    expect(mock.reconnectSession).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: 'Attach reviewed session' })).toBeDisabled();
  });
  it('refuses a successful response identifying another window', async () => {
    mock.reconnectSession.mockResolvedValue({ ...session, id: 'other-window' });
    const changed = vi.fn();
    render(<ExternalAttachmentDialog session={session} preview={preview} onClose={vi.fn()} onReconnected={changed} />);
    fireEvent.click(screen.getByRole('button', { name: 'Attach reviewed session' }));
    await screen.findByRole('alert'); expect(changed).not.toHaveBeenCalled();
  });
});
