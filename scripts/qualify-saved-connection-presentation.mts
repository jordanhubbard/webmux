// Owned native fixture only. Credentials enter over stdin, never argv/output.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { randomBytes } from 'node:crypto';
const require = createRequire(new URL('../webmux/package.json', import.meta.url));
const { chromium, request, expect } = require('@playwright/test') as typeof import('../webmux/node_modules/@playwright/test/index.js');
let input = '';
for await (const part of process.stdin) { input += part; assert.ok(Buffer.byteLength(input) <= 16_384); }
const config = JSON.parse(input) as { base: string; ownerToken: string; connectionToken: string; session: string; browser: string };
const base = new URL(config.base);
assert.equal(base.protocol, 'http:'); assert.equal(base.hostname, '127.0.0.1');
assert.ok(base.port && !base.username && !base.password && !base.search && !base.hash);
assert.match(config.session, /^[A-Za-z0-9_-]{1,128}$/);
assert.ok(config.browser.startsWith('/'));
let stage = 'launch';
let browser: Awaited<ReturnType<typeof chromium.launch>> | undefined;
let owner: Awaited<ReturnType<typeof request.newContext>> | undefined;
let caller: typeof owner;
let connection: typeof owner;
try {
  browser = await chromium.launch({ executablePath: config.browser, headless: true, chromiumSandbox: true, args: ['--enable-automation'] });
  const cdp = await browser.newBrowserCDPSession();
  try {
    const { arguments: args } = await cdp.send('Browser.getBrowserCommandLine');
    assert.ok(Array.isArray(args) && !args.some(arg => arg === '--no-sandbox' || arg.startsWith('--no-sandbox=')));
  } finally { await cdp.detach(); }
  owner = await request.newContext({ baseURL: base.href, extraHTTPHeaders: { Authorization: 'Bearer ' + config.ownerToken } });
  connection = await request.newContext({ baseURL: base.href, extraHTTPHeaders: { Authorization: 'Bearer ' + config.connectionToken } });
  stage = 'original-connection';
  const originalConnectionURL = '/session-access/v1/runtimes/webmux/operations/owned%3Aproduction%3Assh?kind=connection.open';
  const originalResponse = await connection.get(originalConnectionURL);
  assert.equal(originalResponse.status(), 200);
  const originalConnection = (await originalResponse.json()).receipt;
  assert.equal(originalConnection.disposition, 'admitted'); assert.equal(originalConnection.id, config.session);
  assert.equal((await connection.get('/session-access/v1/runtimes/webmux/windows')).status(), 403);
  const context = await browser.newContext();
  await context.addInitScript(token => localStorage.setItem('webmux_token', token), config.ownerToken);
  const chosen = await context.newPage(), other = await context.newPage();
  stage = 'window-enrollment';
  await other.goto(base.href); await chosen.goto(base.href); await chosen.bringToFront();
  const registration = chosen.waitForResponse(response => new URL(response.url()).pathname === '/api/presentation/windows' && response.request().method() === 'POST');
  await chosen.getByLabel('Receiving window label').fill('Saved SSH result window');
  await chosen.getByRole('button', { name: 'Enable view requests in this window' }).click();
  const registered = await registration;
  assert.equal(registered.status(), 201);
  const receiver = await registered.json();
  const credential = randomBytes(32).toString('hex');
  const expires = new Date(Date.now() + 300_000).toISOString();
  stage = 'separate-view-grant';
  const grant = await owner.put('/api/server-grants/saved-result-view-only', { data: {
    owner: 'owner', kind: 'session-client', credential,
    scopes: ['view.list', 'view.open', 'operation.read'], runtimes: ['webmux'], expires_at: expires,
    presentation: { mode: 'reviewed', windows: [receiver.window_id], sessions: [config.session], expires_at: expires, max_views: 4, per_minute: 4 },
  } });
  assert.equal(grant.status(), 204);
  caller = await request.newContext({ baseURL: base.href, extraHTTPHeaders: { Authorization: 'Bearer ' + credential } });
  assert.equal((await caller.post('/session-access/v1/runtimes/webmux/connections/owned-ssh/open', { data: {} })).status(), 403);
  assert.equal((await caller.get('/api/sessions')).status(), 401);
  const catalogResponse = await caller.get('/session-access/v1/runtimes/webmux/windows');
  assert.equal(catalogResponse.status(), 200);
  const catalog = await catalogResponse.json();
  assert.equal(catalog.windows.length, 1); assert.equal(catalog.sessions.length, 1);
  const selected = catalog.sessions[0];
  assert.equal(selected.id, originalConnection.id);
  assert.equal(selected.selection.session_id, originalConnection.id);
  assert.equal(catalog.windows[0].selection.resource_id, receiver.window_id);
  const operation = { contract: 'cooperating-presentation/v1', request_id: 'saved-result-visible', operation: 'view.open', intent: 'additional-tab', target: selected.selection, window: catalog.windows[0].selection };
  const endpoint = '/session-access/v1/runtimes/webmux/windows/' + receiver.window_id + '/views';
  stage = 'wrong-result-refusal';
  const wrong = structuredClone(operation); wrong.request_id = 'wrong-saved-result'; wrong.target.session_id = 'not-the-original';
  assert.ok([403, 409].includes((await caller.post(endpoint, { data: wrong })).status()));
  stage = 'exact-result-review';
  const admitted = await caller.post(endpoint, { data: operation });
  assert.equal(admitted.status(), 202);
  const originalView = (await admitted.json()).receipt;
  assert.equal(originalView.phase, 'review');
  await expect(chosen.getByRole('button', { name: 'Approve view' })).toBeVisible();
  await expect(other.getByRole('button', { name: 'Approve view' })).toHaveCount(0);
  await chosen.getByRole('button', { name: 'Approve view' }).click();
  stage = 'real-ssh-visible-render';
  const dialog = chosen.getByRole('dialog', { name: 'Session views' });
  await expect(dialog.getByRole('tab')).toHaveCount(1);
  await expect(dialog.locator('.xterm-rows')).toContainText('OWNED_SAVED_SSH_READY');
  const receiptURL = '/session-access/v1/runtimes/webmux/operations/saved-result-visible?kind=view.open';
  await expect.poll(async () => {
    const response = await caller!.get(receiptURL); assert.equal(response.status(), 200);
    return (await response.json()).receipt.phase;
  }, { timeout: 20_000 }).toBe('rendered');
  stage = 'stable-originals';
  const repeated = await caller.post(endpoint, { data: operation });
  assert.equal(repeated.status(), 200);
  const repeatedReceipt = (await repeated.json()).receipt;
  assert.equal(repeatedReceipt.view_id, originalView.view_id); assert.equal(repeatedReceipt.phase, 'rendered');
  const originalReadback = await caller.get(receiptURL);
  assert.equal((await originalReadback.json()).receipt.view_id, originalView.view_id);
  const connectionReadback = await connection.get(originalConnectionURL);
  assert.equal(connectionReadback.status(), 200); assert.equal((await connectionReadback.json()).receipt.id, originalConnection.id);
  await expect(dialog.getByRole('tab')).toHaveCount(1);
  await expect(other.getByRole('dialog', { name: 'Session views' })).toHaveCount(0);
  await context.close();
  process.stdout.write(JSON.stringify({ passed: true, chosenTabs: 1, otherTabs: 0, originalConnectionPreserved: true, sameOriginalView: true, viewPhase: 'rendered', sandboxArgumentsChecked: true, connectionOnlyDenied: true, viewCannotOpenConnection: true, browserVersion: browser.version(), nodeVersion: process.version }));
} catch {
  process.stderr.write(JSON.stringify({ error: 'saved_presentation_browser_failed', stage }));
  process.exitCode = 1;
} finally {
  await caller?.dispose(); await owner?.dispose(); await connection?.dispose(); await browser?.close();
}
