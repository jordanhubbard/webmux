import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { EvaluatorPane } from '@frontend/components/EvaluatorPane';
import type { EvaluatorView } from '@frontend/utils/api';
const mock = vi.hoisted(() => ({ getEvaluator: vi.fn(), askEvaluator: vi.fn(), repairEvaluator: vi.fn(), downloadEvaluatorAudit: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: mock }));
const view: EvaluatorView = { mission: 'Fixed mission', status: 'watching', provider: '', model: '', omitted: 0, calls_this_hour: 1, entries: [{ sequence: 1, at: '2026-12-06T12:00:00Z', kind: 'steering_intent', text: 'Repeated unchanged checks', target: 'codex:owned', input: 'Use a completion watcher', receipt: 'request-id' }] };
beforeEach(() => { vi.resetAllMocks(); mock.getEvaluator.mockResolvedValue(view); });
describe('independent evaluator pane', () => {
 it('shows the exact steering and allows questions through the explanation channel only', async () => {
  mock.askEvaluator.mockResolvedValue({ ...view, entries: [...view.entries, { sequence: 2, at: '2026-12-06T12:01:00Z', kind: 'answer', text: 'This avoids repeated checks.' }] });
  render(<EvaluatorPane />);
  await screen.findByText('Repeated unchanged checks');
  expect(screen.getByText('Use a completion watcher')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Retry after repair' })).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /close/i })).not.toBeInTheDocument();
  fireEvent.change(screen.getByLabelText('Ask about the review'), { target: { value: 'Why this steering?' } });
  fireEvent.click(screen.getByRole('button', { name: 'Ask evaluator' }));
  await screen.findByText('This avoids repeated checks.');
  expect(mock.askEvaluator).toHaveBeenCalledWith('Why this steering?'); expect(mock.repairEvaluator).not.toHaveBeenCalled();
 });
 it('offers provider repair only while blocked and clears the credential afterward', async () => {
  mock.getEvaluator.mockResolvedValue({ ...view, status: 'blocked', blocker: 'Refresh expired credentials' });
  mock.repairEvaluator.mockResolvedValue(view);
  render(<EvaluatorPane />); await screen.findByText('Refresh expired credentials');
  fireEvent.change(screen.getByLabelText('Provider'), { target: { value: 'openai' } });
  fireEvent.change(screen.getByLabelText('API key'), { target: { value: 'test-private-key' } });
  fireEvent.click(screen.getByRole('button', { name: 'Retry after repair' }));
  await waitFor(() => expect(mock.repairEvaluator).toHaveBeenCalledWith('openai', '', 'test-private-key'));
  await waitFor(() => expect(screen.queryByLabelText('API key')).not.toBeInTheDocument());
 });
});
