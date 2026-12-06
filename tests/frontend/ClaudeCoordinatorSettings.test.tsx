import { beforeEach, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ClaudeCoordinatorSettings } from '@frontend/components/ClaudeCoordinatorSettings';
import { api } from '@frontend/utils/api';

vi.mock('@frontend/utils/api', () => ({ api: {
  getClaudeCoordinatorConfig: vi.fn(), updateClaudeCoordinatorConfig: vi.fn(), getClaudeCoordinatorSessions: vi.fn(),
} }));
vi.mock('@frontend/contexts/OperatingModeContext', () => ({ useOperatingMode: () => ({ coordinator: false }) }));
const profile = {version:1,enabled:false,owner:'owner',native_uid:1000,config_directory:'/home/owner/.claude',session_ids:[] as string[],allow_advice:false};
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.getClaudeCoordinatorConfig).mockResolvedValue({profile,supported:true,mode_active:false,scope:'conversation_advice',native_version:'2.1.337'});
  vi.mocked(api.updateClaudeCoordinatorConfig).mockImplementation(async value => value);
});
it('stores explicit native observation separately from advice and leaves it inactive in Terminal mode', async () => {
  render(<ClaudeCoordinatorSettings />);
  fireEvent.click(screen.getByText('Advanced: native Claude access'));
  await screen.findByDisplayValue('/home/owner/.claude');
  expect(screen.getByText(/needs no additional model API key/)).toBeDefined();
  fireEvent.change(screen.getByLabelText('Enrolled Claude conversation IDs'), {target:{value:'first-id\nsecond-id'}});
  fireEvent.click(screen.getByLabelText('Observe the enrolled Claude conversations'));
  fireEvent.click(screen.getByRole('button',{name:'Save native Claude access'}));
  await waitFor(() => expect(api.updateClaudeCoordinatorConfig).toHaveBeenCalledWith({...profile,enabled:true,session_ids:['first-id','second-id'],allow_advice:false}));
  expect(await screen.findByRole('status')).toHaveTextContent('stays inactive in Terminal mode');
  expect(screen.getByRole('button',{name:'Check saved session access'})).toBeDisabled();
  expect(api.getClaudeCoordinatorSessions).not.toHaveBeenCalled();
});
it('reports a rejected enrollment without claiming it was saved', async () => {
  vi.mocked(api.updateClaudeCoordinatorConfig).mockRejectedValue(new Error('Unsafe native directory permissions'));
  render(<ClaudeCoordinatorSettings />);
  fireEvent.click(screen.getByText('Advanced: native Claude access'));
  await screen.findByDisplayValue('/home/owner/.claude');
  fireEvent.click(screen.getByLabelText('Allow workflow advice in enrolled conversations'));
  fireEvent.click(screen.getByRole('button',{name:'Save native Claude access'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('Unsafe native directory permissions');
  expect(screen.queryByRole('status')).toBeNull();
});
