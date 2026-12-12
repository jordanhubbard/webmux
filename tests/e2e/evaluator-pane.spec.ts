import { test, expect } from '@playwright/test';

test('independent evaluator explains steering and isolates intervention', async ({ page }, info) => {
  const dispatch = { task_id: 'openCodeFixture', dispatch_id: 'first-advice', fence: 1 };
  const view = { mission: 'Independent fixed performance mission', status: 'watching', provider: 'openai', model: 'fixture', calls_this_hour: 1, omitted: 0, entries: [
    { sequence: 1, at: '2026-12-06T12:00:00Z', kind: 'steering_intent', text: 'Repeated unchanged job checks consumed time.', target: 'codex:fixture', input: 'Use one completion watcher.', receipt: 'fixture admission; execution unconfirmed' },
    { sequence: 2, at: '2026-12-06T12:01:00Z', kind: 'native_receipt', text: 'OpenCode recorded the advice in the conversation.', target: 'opencode:fixture', receipt: JSON.stringify(dispatch) },
  ] };
  const questions: unknown[] = [];
  await page.route('**/api/operation-mode', route => route.fulfill({ json: { mode: 'coordinator', revision: 'fixture', terminal_services: true, model_required: true, model_connection: 'configured' } }));
  await page.route('**/api/evaluator', route => route.fulfill({ json: view }));
  await page.route('**/api/evaluator/questions', async route => {
    questions.push(route.request().postDataJSON());
    await route.fulfill({ json: { ...view, entries: [...view.entries, { sequence: 3, at: '2026-12-06T12:02:00Z', kind: 'opencode_model_step', target: 'opencode:fixture', text: 'The OpenCode model step that received this advice completed.', receipt: JSON.stringify({ ...dispatch, opencode_step: 'completed' }) }, { sequence: 4, at: '2026-12-06T12:02:01Z', kind: 'answer', text: 'A completion watcher avoids repeated unchanged reads.' }] } });
  });
  await page.goto('/');
  const toggle = page.getByRole('button', { name: 'Steering', exact: true });
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  const pane = page.getByRole('region', { name: 'Independent evaluator' });
  await expect(pane).toBeVisible();
  await expect(pane.getByText('Use one completion watcher.')).toBeVisible();
  await expect(pane.getByText(/steering delivered · opencode:fixture/)).toBeVisible();
  await expect(pane.getByText('Model-step result unconfirmed.')).toBeVisible();
  await expect(pane.getByRole('button', { name: /close|pause/i })).toHaveCount(0);
  await expect(pane.getByRole('button', { name: 'Retry after repair' })).toHaveCount(0);
  await pane.getByLabel('Ask about the review').fill('Why did you steer this session?');
  await pane.getByRole('button', { name: 'Ask evaluator' }).click();
  await expect(pane.getByText('A completion watcher avoids repeated unchanged reads.')).toBeVisible();
  await expect(pane.getByText(/model-step result · opencode:fixture/)).toBeVisible();
  await expect(pane.getByText('The OpenCode model step that received this advice completed.')).toBeVisible();
  await expect(pane.getByText('Model-step result unconfirmed.')).toHaveCount(0);
  expect(questions).toEqual([{ question: 'Why did you steer this session?' }]);
  await page.screenshot({ path: info.outputPath('independent-evaluator-desktop.png'), fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(pane).toBeVisible();
  const box = await pane.boundingBox(); expect(box).not.toBeNull(); expect(box!.width).toBeLessThanOrEqual(390);
  await page.screenshot({ path: info.outputPath('independent-evaluator-mobile.png'), fullPage: true });
});
