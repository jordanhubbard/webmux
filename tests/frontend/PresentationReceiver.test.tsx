import { afterEach, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { PresentationReceiver } from '@frontend/components/PresentationReceiver';
import { presentationApi, type PresentationRequest } from '@frontend/utils/api';

vi.mock('@frontend/components/Terminal', () => ({
  Terminal: ({ sessionId, presentationOperation, onInitialView }: { sessionId: string; presentationOperation: string; onInitialView: () => void }) =>
    <button data-operation={presentationOperation} onClick={onInitialView}>Joined {sessionId}</button>,
}));
vi.mock('@frontend/components/Dialog', () => ({
  Dialog: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));
const receiver = { window_id: 'chosen-window', window_incarnation: 'document-one', token: 'private-proof', label: 'Chosen' };
const operation: PresentationRequest = {
  operation_id: 'operation-one', view_id: 'view-one', session_id: 'existing-session', title: 'Existing work',
  phase: 'review', requester: 'limited-agent', expires_at_ms: Date.now() + 60_000,
};
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

function setup(phase: PresentationRequest['phase'] = 'review') {
  vi.spyOn(presentationApi, 'register').mockResolvedValue(receiver);
  vi.spyOn(presentationApi, 'close').mockResolvedValue();
  vi.spyOn(presentationApi, 'poll').mockResolvedValue({ requests: [{ ...operation, phase }] });
  return vi.spyOn(presentationApi, 'action').mockImplementation(async (_receiver, value, action) =>
    ({ first: true, request: { ...value, phase: action === 'approve' ? 'queued' : action === 'claim' ? 'claimed' : 'rendered' } }));
}
async function enable() {
  fireEvent.click(screen.getByRole('button', { name: 'Enable view requests in this window' }));
  await screen.findByText('chosen-window');
}

it('is opt-in and waits for owner review before claiming the exact original view', async () => {
  const action = setup();
  render(<PresentationReceiver fontSize={14} fontFamily="monospace" />);
  expect(presentationApi.register).not.toHaveBeenCalled();
  expect(presentationApi.poll).not.toHaveBeenCalled();
  await enable();
  await screen.findByRole('button', { name: 'Approve view' });
  expect(action).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Approve view' }));
  expect(await screen.findByRole('button', { name: 'Joined existing-session' })).toHaveAttribute('data-operation', 'operation-one');
  expect(action.mock.calls.map(call => call[2])).toEqual(['approve', 'claim']);
  expect(action.mock.calls.every(call => call[0] === receiver)).toBe(true);
  expect(screen.getAllByRole('tab')).toHaveLength(1);
  expect(action.mock.calls.some(call => call[2] === 'rendered')).toBe(false);
});

it('denial never claims or inserts a tab', async () => {
  const action = setup();
  render(<PresentationReceiver fontSize={14} fontFamily="monospace" />);
  await enable();
  fireEvent.click(await screen.findByRole('button', { name: 'Deny' }));
  await waitFor(() => expect(action).toHaveBeenCalledOnce());
  expect(action.mock.calls[0][2]).toBe('deny');
  expect(screen.queryByRole('tab')).toBeNull();
});

it('does not resurrect consumed or uncertain requests', async () => {
  const action = setup('claimed');
  render(<PresentationReceiver fontSize={14} fontFamily="monospace" />);
  await enable();
  expect(await screen.findByText(/its visible outcome is uncertain/)).toBeVisible();
  expect(action).not.toHaveBeenCalled();
  expect(screen.queryByRole('tab')).toBeNull();
});

it('a lost claim response remains uncertain without inserting a view', async () => {
  const action = setup('queued');
  action.mockRejectedValue(new Error('lost response'));
  render(<PresentationReceiver fontSize={14} fontFamily="monospace" />);
  await enable();
  expect(await screen.findByRole('alert')).toHaveTextContent('View outcome uncertain');
  expect(action).toHaveBeenCalledOnce();
  expect(screen.queryByRole('tab')).toBeNull();
});

it('a duplicate claim receipt grants no second effect', async () => {
  const action = setup('queued');
  action.mockResolvedValue({ first: false, request: { ...operation, phase: 'claimed' } });
  render(<PresentationReceiver fontSize={14} fontFamily="monospace" />);
  await enable();
  expect(await screen.findByRole('alert')).toHaveTextContent('already consumed');
  expect(screen.queryByRole('tab')).toBeNull();
});

it('hidden documents do not consume queued view requests', async () => {
  const action = setup('queued');
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
  render(<PresentationReceiver fontSize={14} fontFamily="monospace" />);
  await enable();
  await waitFor(() => expect(presentationApi.poll).toHaveBeenCalled());
  await act(async () => {});
  expect(action).not.toHaveBeenCalled();
});

it('closing an additional view detaches it without invoking session lifecycle methods', async () => {
  const action = setup('queued');
  render(<PresentationReceiver fontSize={14} fontFamily="monospace" />);
  await enable();
  await screen.findByRole('button', { name: 'Joined existing-session' });
  fireEvent.click(screen.getByRole('button', { name: 'Close view Existing work' }));
  expect(screen.queryByRole('tab')).toBeNull();
  expect(action.mock.calls.map(call => call[2])).toEqual(['claim']);
});

it.each(['hidden', 'disabled', 'expired'] as const)('does not insert a tab after a delayed claim becomes %s', async reason => {
  const action = setup('queued');
  let settle!: (value: { first: boolean; request: PresentationRequest }) => void;
  action.mockImplementation(() => new Promise(resolve => { settle = resolve; }));
  render(<PresentationReceiver fontSize={14} fontFamily="monospace" />);
  await enable();
  await waitFor(() => expect(action).toHaveBeenCalledOnce());
  if (reason === 'hidden') vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
  if (reason === 'disabled') {
    fireEvent.click(screen.getByRole('button', { name: 'Disable view requests' }));
    await screen.findByRole('button', { name: 'Enable view requests in this window' });
  }
  await act(async () => settle({ first: true, request: {
    ...operation, phase: 'claimed', expires_at_ms: reason === 'expired' ? Date.now() - 1 : Date.now() + 60_000,
  } }));
  expect(await screen.findByRole('alert')).toHaveTextContent('outcome remains uncertain');
  expect(screen.queryByRole('tab')).toBeNull();
  expect(action).toHaveBeenCalledOnce();
});
