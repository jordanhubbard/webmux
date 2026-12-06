import { test, expect } from '@playwright/test';
import http from 'node:http';

test('gear settings persist and test the independent server model connection', async ({ page, request }, info) => {
 test.skip(process.env.WEBMUX_E2E_AUTH !== 'local', 'Run with WEBMUX_E2E_AUTH=local; model configuration requires an authenticated administrator.');
 const calls: { body: string; authorization?: string }[] = [];
 const provider = http.createServer((req, res) => {
  let body = ''; req.on('data', chunk => { body += chunk; }); req.on('end', () => {
   calls.push({ body, authorization: req.headers.authorization });
   res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify({ choices: [{ message: { content: 'OK' } }] }));
  });
 });
 await new Promise<void>(resolve => provider.listen(0, '127.0.0.1', resolve));
 try {
  const bootstrap = await request.post('/api/auth/bootstrap', { data: { username: 'model-admin', password: 'model-settings-fixture-password' } });
  expect(bootstrap.ok()).toBe(true); const { token } = await bootstrap.json();
  await page.addInitScript(value => localStorage.setItem('webmux_token', value), token);
  await page.goto('/');
  await expect(page.getByRole('region', { name: 'Independent evaluator' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const settings = page.getByRole('dialog', { name: 'Settings', exact: true });
  await settings.getByLabel('Operating mode', { exact: true }).selectOption('coordinator');
  const section = settings.getByRole('region', { name: 'Evaluator model connection' });
  await expect(settings.getByLabel('Operating mode', { exact: true })).toHaveValue('coordinator');
  await expect(section).toBeVisible();
  await section.getByLabel('Model provider / protocol').selectOption('openai-compatible');
  const base = `http://127.0.0.1:${(provider.address() as { port: number }).port}/v1`;
  await section.getByLabel('API base URL').fill(base);
  await section.getByLabel('Model identifier').fill('fixture-independent-model');
  await section.getByLabel('API key', { exact: true }).fill('fixture-private-key');
  await section.getByRole('button', { name: 'Save model connection' }).click();
  await expect(section.getByText(/Model connection saved on this server/)).toBeVisible();
  await expect(section.getByLabel('API key', { exact: true })).toHaveValue('');
  await section.getByRole('button', { name: 'Test saved connection' }).click();
  await expect(section.getByText(/Model connection verified/)).toBeVisible();
  expect(calls.length).toBe(1); expect(calls[0].authorization).toBe('Bearer fixture-private-key');
  expect(JSON.parse(calls[0].body).model).toBe('fixture-independent-model');
  expect(calls[0].body).not.toContain('fixture-private-key');
  const stored = await request.get('/api/evaluator/config', { headers: { Authorization: `Bearer ${token}` } });
  expect(stored.ok()).toBe(true); const text = await stored.text(); expect(text).not.toContain('fixture-private-key'); expect(JSON.parse(text).key_configured).toBe(true);
  await page.reload(); await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const reloaded = page.getByRole('region', { name: 'Evaluator model connection' });
  await expect(reloaded.getByLabel('Model identifier')).toHaveValue('fixture-independent-model');
  await expect(reloaded.getByLabel('API key', { exact: true })).toHaveValue('');
  await page.screenshot({ path: info.outputPath('evaluator-model-settings-desktop.png'), fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await reloaded.getByRole('button', { name: 'Test saved connection' }).scrollIntoViewIfNeeded();
  await expect(reloaded.getByRole('button', { name: 'Test saved connection' })).toBeInViewport();
  await page.screenshot({ path: info.outputPath('evaluator-model-settings-mobile.png'), fullPage: true });
  await settings.getByLabel('Operating mode', { exact: true }).selectOption('terminal');
  await expect(settings.getByLabel('Operating mode', { exact: true })).toHaveValue('terminal');
  await expect(page.getByRole('region', { name: 'Independent evaluator' })).toHaveCount(0);
  await expect(reloaded.getByRole('button', { name: 'Test saved connection' })).toBeDisabled();
  await page.reload();
  await expect(page.getByText('Terminal mode', { exact: true })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Independent evaluator' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Coordination', exact: true })).toHaveCount(0);
 } finally { await new Promise<void>((resolve, reject) => provider.close(error => error ? reject(error) : resolve())); }
});
