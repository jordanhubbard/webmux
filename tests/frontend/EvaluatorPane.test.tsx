import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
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
 it('distinguishes continuous observation from the model call limit', async () => {
  mock.getEvaluator.mockResolvedValue({ ...view, calls_this_hour: 6, model_calls_per_hour: 6, model_wait_reason: 'call_limit', last_observed: '2026-12-06T12:05:00Z', next_evaluation: '2026-12-06T12:35:00Z' });
  render(<EvaluatorPane />);
  await screen.findByText(/Hourly model-call limit reached/);
  expect(screen.getByText(/Session observation continues/)).toHaveTextContent(/steering requires a new review/);
  expect(screen.getByText(/Last session observation/)).toBeInTheDocument();
  expect(screen.queryByText('Intervention needed')).not.toBeInTheDocument();
  expect(mock.askEvaluator).not.toHaveBeenCalled();
  expect(mock.repairEvaluator).not.toHaveBeenCalled();
 });
 it('shows the existing OpenCode receipt as delivery with an unconfirmed model result', async () => {
  const at = '2026-12-06T12:00:00Z';
  mock.getEvaluator.mockResolvedValue({ ...view, entries: [
   { sequence: 1, at, kind: 'steering_queued', target: 'opencode:owned', text: 'Steering queued.' },
   { sequence: 2, at, kind: 'native_receipt', target: 'opencode:owned', text: 'Native transcript confirmed the earlier input was accepted.', receipt: 'OpenCode delivery receipt' },
   { sequence: 3, at, kind: 'native_receipt', target: 'codex:owned', text: 'Codex acknowledgement.', receipt: 'Codex evidence' },
  ] });
  render(<EvaluatorPane />);
  expect(await screen.findByText(/steering delivered · opencode:owned/)).toBeVisible();
  expect(screen.getByText('Model-step result unconfirmed.')).toBeVisible();
  expect(screen.getByText(/steering queued · opencode:owned/)).toBeVisible();
  expect(screen.getByText(/native receipt · codex:owned/)).toBeVisible();
 });
 it('opens server Settings for an unconfigured worker without asking for keys in the pane', async () => {
  mock.getEvaluator.mockResolvedValue({ ...view, status: 'blocked', blocker_code: 'not_configured', blocker: 'Evaluator model connection is not configured.' });
  const configure = vi.fn();
  render(<EvaluatorPane onConfigure={configure} />);
  await screen.findByText('Evaluator model connection is not configured.');
  fireEvent.click(screen.getByRole('button', { name: 'Open evaluator settings' }));
  expect(configure).toHaveBeenCalledTimes(1);
  expect(screen.queryByLabelText('API key')).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Retry after repair' })).not.toBeInTheDocument();
  expect(mock.repairEvaluator).not.toHaveBeenCalled();
 });
});
