import { test, expect } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';
import net from 'node:net';
import { randomBytes } from 'node:crypto';
import { spawn } from 'node:child_process';
import { prebuiltBrowserFixture } from '../../webmux/scripts/prebuilt-browser-fixture.mts';
import { browserTestHome } from '../../webmux/scripts/browser-test-home.mts';

test('a scoped request opens one real terminal view in only its enrolled browser window', async ({ browser, playwright }, info) => {
  test.setTimeout(90_000);
  const cdp = await browser.newBrowserCDPSession();
  try {
    const { arguments: args } = await cdp.send('Browser.getBrowserCommandLine');
    if (!Array.isArray(args) || args.some(arg => arg === '--no-sandbox' || arg.startsWith('--no-sandbox='))) {
      throw new Error('Actual presentation browser disabled its sandbox');
    }
  } finally { await cdp.detach(); }
  const home = info.outputPath('private-presentation-home');
  fs.mkdirSync(home, { recursive: true, mode: 0o700 });
  fs.cpSync(path.resolve(__dirname, '../../webmux/config.defaults'), path.join(home, 'config'), { recursive: true });
  const appPath = path.join(home, 'config/app.yaml');
  fs.writeFileSync(appPath, fs.readFileSync(appPath, 'utf8').replace('listen_host: 0.0.0.0', 'listen_host: 127.0.0.1'));
  fs.writeFileSync(path.join(home, 'config/macos-setup.yaml'), 'skipped: true\n');
  const listener = net.createServer();
  await new Promise<void>(resolve => listener.listen(0, '127.0.0.1', resolve));
  const port = (listener.address() as net.AddressInfo).port;
  await new Promise<void>((resolve, reject) => listener.close(error => error ? reject(error) : resolve()));
  const baseURL = 'http://127.0.0.1:' + port;
  const binary = prebuiltBrowserFixture(process.env, process.platform) ??
    path.join(browserTestHome(__dirname), process.platform === 'win32' ? 'webmux.exe' : 'webmux');
  const child = spawn(binary, [], {
    env: { ...process.env, WEBMUX_HOME: home, WEBMUX_ROOT: '', HTTP_PORT: String(port),
      WEBMUX_COORDINATION_DISABLED: '1', NODE_ENV: 'test' },
    stdio: 'ignore',
  });
  await new Promise<void>((resolve, reject) => { child.once('spawn', resolve); child.once('error', reject); });
  const anon = await playwright.request.newContext({ baseURL });
  const password = randomBytes(24).toString('hex');
  const grantToken = randomBytes(32).toString('hex');
  let owner: Awaited<ReturnType<typeof playwright.request.newContext>> | undefined;
  let caller: typeof owner;
  const context = await browser.newContext();
  let sessionID = '';
  try {
    await expect.poll(async () => { try { return (await anon.get('/api/health')).status(); } catch { return 0; } }).toBe(200);
    const bootstrap = await anon.post('/api/auth/bootstrap', { data: { username: 'view-owner', password } });
    expect(bootstrap.status()).toBe(200);
    const jwt = (await bootstrap.json()).token as string;
    owner = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: 'Bearer ' + jwt } });
    caller = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: 'Bearer ' + grantToken } });
    await context.addInitScript(token => localStorage.setItem('webmux_token', token), jwt);
    const starts = path.join(home, 'original-provider-starts.jsonl');
    const created = await owner.post('/api/sessions', { data: { hostname: 'localhost', username: 'fixture', transport: 'exec',
      exec_command: '"' + process.execPath + '" "' + path.resolve(__dirname, 'federation-fixture.mts') + '" "' + starts + '" local' } });
    expect(created.status()).toBe(201);
    sessionID = (await created.json()).id;
    const chosen = await context.newPage();
    const other = await context.newPage();
    await other.goto(baseURL);
    await chosen.goto(baseURL);
    await chosen.bringToFront();
    const registration = chosen.waitForResponse(response => response.url() === baseURL + '/api/presentation/windows' && response.request().method() === 'POST');
    await chosen.getByLabel('Receiving window label').fill('Chosen browser');
    await chosen.getByRole('button', { name: 'Enable view requests in this window' }).click();
    const receiver = await (await registration).json();
    expect(receiver.window_id).toBeTruthy();
    const expires = new Date(Date.now() + 300_000).toISOString();
    const grant = await owner.put('/api/server-grants/presentation-test', { data: {
      owner: 'view-owner', kind: 'session-client', credential: grantToken,
      scopes: ['view.list', 'view.open', 'operation.read'], runtimes: ['webmux'], expires_at: expires,
      presentation: { mode: 'reviewed', windows: [receiver.window_id], sessions: [sessionID],
        expires_at: expires, max_views: 4, per_minute: 4 },
    } });
    expect(grant.status()).toBe(204);
    const catalogResponse = await caller.get('/session-access/v1/runtimes/webmux/windows');
    expect(catalogResponse.status()).toBe(200);
    const catalog = await catalogResponse.json();
    expect(catalog.windows).toHaveLength(1); expect(catalog.sessions).toHaveLength(1);
    const operation = { contract: 'cooperating-presentation/v1', request_id: 'real-browser-original',
      operation: 'view.open', intent: 'additional-tab', target: catalog.sessions[0].selection, window: catalog.windows[0].selection };
    const url = '/session-access/v1/runtimes/webmux/windows/' + receiver.window_id + '/views';
    const admitted = await caller.post(url, { data: operation });
    expect(admitted.status()).toBe(202);
    const original = (await admitted.json()).receipt;
    expect(original.phase).toBe('review');
    await expect(chosen.getByRole('button', { name: 'Approve view' })).toBeVisible();
    await expect(other.getByRole('button', { name: 'Approve view' })).toHaveCount(0);
    await expect(chosen.getByRole('dialog', { name: 'Session views' })).toHaveCount(0);
    expect((await caller.post('/api/presentation/windows/' + receiver.window_id + '/actions', {
      data: { operation_id: 'unauthorized', action: 'approve' },
    })).status()).toBe(401);
    await chosen.getByRole('button', { name: 'Approve view' }).click();
    const dialog = chosen.getByRole('dialog', { name: 'Session views' });
    await expect(dialog.getByRole('tab')).toHaveCount(1);
    await expect(dialog.locator('.xterm-rows')).toContainText('FEDERATION_READY:');
    await expect.poll(async () => {
      const response = await caller!.get('/session-access/v1/runtimes/webmux/operations/real-browser-original?kind=view.open');
      return (await response.json()).receipt.phase;
    }).toBe('rendered');
    const repeated = await caller.post(url, { data: operation });
    expect(repeated.status()).toBe(200);
    expect((await repeated.json()).receipt.view_id).toBe(original.view_id);
    await expect(dialog.getByRole('tab')).toHaveCount(1);
    await expect(other.getByRole('dialog', { name: 'Session views' })).toHaveCount(0);
    expect(fs.readFileSync(starts, 'utf8').trim().split('\n')).toHaveLength(1);
    expect((await owner.get('/api/sessions').then(response => response.json())).length).toBe(1);
    const evidencePath = info.outputPath('visible-window-evidence.json');
    fs.writeFileSync(evidencePath, JSON.stringify({
      target_session: sessionID, target_window: receiver.window_id, original_view: original.view_id,
      receipt: 'rendered', chosen_window_tabs: 1, other_window_tabs: 0, provider_starts: 1,
      chromium_sandbox: true, sandbox_arguments_checked: true,
    }, null, 2));
    await info.attach('visible-window-evidence', { path: evidencePath, contentType: 'application/json' });
  } finally {
    await context.close();
    if (owner && sessionID) await owner.delete('/api/sessions/' + sessionID).catch(() => {});
    await owner?.dispose(); await caller?.dispose(); await anon.dispose();
    const exited = new Promise<void>(resolve => child.once('exit', () => resolve()));
    if (child.exitCode === null && child.signalCode === null) {
      child.kill();
      const timer = setTimeout(() => child.kill('SIGKILL'), 5000);
      try { await exited; } finally { clearTimeout(timer); }
    }
  }
});
