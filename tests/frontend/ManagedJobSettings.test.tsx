import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { ManagedJobSettings } from '@frontend/components/ManagedJobSettings';
const mock = vi.hoisted(() => ({ createManagedJob: vi.fn(), getManagedJob: vi.fn(), attachManagedThread: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api:mock }));
beforeEach(() => { vi.resetAllMocks(); sessionStorage.clear(); });
it('starts only an explicit goal and checks the same saved request after response loss', async () => {
 mock.createManagedJob.mockRejectedValue(new Error('Connection lost'));
 mock.getManagedJob.mockResolvedValue({request_id:'stable-request',disposition:'admitted',state:'registered',session_id:'original-thread'});
 render(<ManagedJobSettings enabled />);
 expect(mock.createManagedJob).not.toHaveBeenCalled();
 fireEvent.change(screen.getByLabelText('Saved request ID'),{target:{value:'stable-request'}});
 fireEvent.change(screen.getByLabelText('Source repository directory'),{target:{value:'/home/owner/Src/project'}});
 fireEvent.change(screen.getByLabelText('Goal for the new job'),{target:{value:'Implement the actual requested change'}});
 fireEvent.change(screen.getByLabelText('Token budget (optional)'),{target:{value:'12345'}});
 fireEvent.click(screen.getByRole('button',{name:'Start new managed job'}));
 await screen.findByRole('alert');
 expect(mock.createManagedJob).toHaveBeenCalledExactlyOnceWith({request_id:'stable-request',source_directory:'/home/owner/Src/project',goal:'Implement the actual requested change',token_budget:12345});
 expect(screen.queryByRole('button',{name:'Start new managed job'})).not.toBeInTheDocument();
 expect(sessionStorage.getItem('webmux.managed-job-request')).toBe('stable-request');
 expect(sessionStorage.length).toBe(1);
 fireEvent.click(screen.getByRole('button',{name:'Check saved request'}));
 await screen.findByText('original-thread');
 expect(mock.getManagedJob).toHaveBeenCalledExactlyOnceWith('stable-request');
 expect(mock.createManagedJob).toHaveBeenCalledTimes(1);
});
it('recovers an identifier without replay when creation is disabled', async () => {
 sessionStorage.setItem('webmux.managed-job-request','retained-request');
 mock.getManagedJob.mockResolvedValue({request_id:'retained-request',disposition:'admitted',state:'coordinator-disabled'});
 render(<ManagedJobSettings enabled={false} />);
 expect(screen.queryByRole('button',{name:'Start new managed job'})).not.toBeInTheDocument();
 fireEvent.click(screen.getByRole('button',{name:'Check saved request'}));
 await screen.findByText(/Inactive in Terminal mode/);
 expect(mock.createManagedJob).not.toHaveBeenCalled();
 expect(mock.getManagedJob).toHaveBeenCalledWith('retained-request');
 fireEvent.click(screen.getByRole('button',{name:'Use a different request'}));
 expect(screen.getByRole('button',{name:'Start new managed job'})).toBeDisabled();
 expect(mock.createManagedJob).not.toHaveBeenCalled();
});
it('rejects fractional budgets before admitting a request', async () => {
 render(<ManagedJobSettings enabled />);
 fireEvent.change(screen.getByLabelText('Source repository directory'),{target:{value:'/project'}});
 fireEvent.change(screen.getByLabelText('Goal for the new job'),{target:{value:'The explicit goal'}});
 fireEvent.change(screen.getByLabelText('Token budget (optional)'),{target:{value:'0.5'}});
 fireEvent.click(screen.getByRole('button',{name:'Start new managed job'}));
 await screen.findByText('Token budget must be a positive whole number.');
 expect(mock.createManagedJob).not.toHaveBeenCalled();
 expect(sessionStorage.length).toBe(0);
});
it('checks goal byte size before recording a creation attempt', async () => {
 render(<ManagedJobSettings enabled />);
 fireEvent.change(screen.getByLabelText('Source repository directory'),{target:{value:'/project'}});
 fireEvent.change(screen.getByLabelText('Goal for the new job'),{target:{value:'界'.repeat(1400)}});
 fireEvent.click(screen.getByRole('button',{name:'Start new managed job'}));
 await screen.findByText('Goal must fit within 4,000 UTF-8 bytes.');
 expect(mock.createManagedJob).not.toHaveBeenCalled();
 expect(sessionStorage.length).toBe(0);
});

it('opens the owned native job in the grid without creating or resuming work', async () => {
 sessionStorage.setItem('webmux.managed-job-request','saved-request');
 mock.getManagedJob.mockResolvedValue({request_id:'saved-request',disposition:'admitted',state:'registered',session_id:'codex:native-one',binary:'/official/codex',arguments:['resume','--remote','unix:///private/input.sock','native-one']});
 mock.attachManagedThread.mockResolvedValue({id:'grid-pane'});
 const opened = vi.fn();
 const listener = vi.fn();window.addEventListener('webmux-sessions-changed',listener);
 try {
  render(<ManagedJobSettings enabled onSessionOpened={opened} />);
  fireEvent.click(screen.getByRole('button',{name:'Check saved request'}));
  fireEvent.click(await screen.findByRole('button',{name:'Open session in grid'}));
  await screen.findByText('Native session:',{exact:false});
  await vi.waitFor(() => expect(opened).toHaveBeenCalledOnce());
  expect(mock.attachManagedThread).toHaveBeenCalledExactlyOnceWith('native-one');
  expect(mock.createManagedJob).not.toHaveBeenCalled();
  expect(listener.mock.calls[0][0].detail).toEqual({sessionId:'grid-pane'});
 } finally { window.removeEventListener('webmux-sessions-changed',listener); }
});
it('does not offer attachment for a migration-fenced worker', async () => {
 sessionStorage.setItem('webmux.managed-job-request','saved-request');
 mock.getManagedJob.mockResolvedValue({request_id:'saved-request',disposition:'admitted',state:'migration-fenced',session_id:'codex:native-one'});
 render(<ManagedJobSettings enabled />);
 fireEvent.click(screen.getByRole('button',{name:'Check saved request'}));
 await screen.findByText(/Input fenced for migration/);
 expect(screen.queryByRole('button',{name:'Open session in grid'})).toBeNull();
 expect(mock.attachManagedThread).not.toHaveBeenCalled();
});
