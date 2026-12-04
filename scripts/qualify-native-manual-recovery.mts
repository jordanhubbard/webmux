// Real UI only: no route mocks or direct recovery API calls.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { existsSync, writeFileSync } from 'node:fs';
import { join, isAbsolute } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const require = createRequire(new URL('../webmux/package.json', import.meta.url));
const { chromium, expect } = require('@playwright/test') as typeof import('../webmux/node_modules/@playwright/test/index.js');
const [base, session, executablePath, controlRoot] = process.argv.slice(2);
const url = new URL(base);
assert.equal(url.protocol, 'http:');
assert.equal(url.hostname, '127.0.0.1');
assert.ok(url.port && !url.username && !url.password && !url.search && !url.hash);
assert.equal(url.pathname, '/');
assert.match(session, /^[A-Za-z0-9_-]{1,128}$/);
assert.ok(executablePath?.startsWith('/'));
assert.ok(controlRoot && isAbsolute(controlRoot));

const browser = await chromium.launch({ executablePath, headless: true, chromiumSandbox: true, args: ['--enable-automation'] });
let stopping = false;
const stop = () => { stopping = true; void browser.close(); };
process.once('SIGTERM', stop);
const deadline = setTimeout(stop, 80_000);
try {
  const cdp = await browser.newBrowserCDPSession();
  try {
    const { arguments: args } = await cdp.send('Browser.getBrowserCommandLine');
    assert.ok(Array.isArray(args) && !args.some(arg => arg === '--no-sandbox' || arg.startsWith('--no-sandbox=')),
      'Actual manual-recovery browser disabled its sandbox');
  } finally { await cdp.detach(); }
  const context = await browser.newContext();
  const page = await context.newPage();
  page.setDefaultTimeout(30_000);
  const endpoint = `/api/session-recovery/${encodeURIComponent(session)}`;
  const posts: Record<string, unknown>[] = [];
  page.on('request', request => {
    if (new URL(request.url()).pathname === endpoint && request.method() === 'POST') {
      const body: unknown = request.postDataJSON();
      assert.ok(body && typeof body === 'object' && !Array.isArray(body));
      posts.push(body as Record<string, unknown>);
    }
  });
  await page.goto(url.href, { waitUntil: 'domcontentloaded' });
  const tile = page.getByTestId(`tile-cell-${session}`);
  await expect(tile.locator('.xterm-screen')).toBeVisible();
  const previewResponse = page.waitForResponse(response =>
    new URL(response.url()).pathname === endpoint && response.request().method() === 'GET');
  await tile.getByRole('button', { name: 'Recover work', exact: true }).click();
  const response = await previewResponse;
  assert.ok(response.ok());
  const preview = await response.json();
  assert.equal(preview.state.task.status, 'complete');
  assert.equal(preview.state.activity.cli, 'codex');
  assert.equal(preview.waiting, true);
  assert.equal(preview.can_resume_cli, true);
  const dialog = page.getByRole('dialog', { name: 'Recover work', exact: true });
  await expect(dialog.getByText('Completed provider task', { exact: true })).toBeVisible();
  await expect(dialog.getByText('Manual recovery remains available.', { exact: true })).toBeVisible();
  assert.equal(posts.length, 0, 'opening the preview submitted recovery');
  writeFileSync(join(controlRoot, 'manual-preview-ready.json'), JSON.stringify({
    completedTaskPreview: true, manualRecoveryAvailable: true, previewRecoveryPosts: 0,
  }), { flag: 'wx', mode: 0o600 });
  const gateDeadline = Date.now() + 20_000;
  while (!existsSync(join(controlRoot, 'allow-manual-click'))) {
    assert.ok(!stopping && Date.now() < gateDeadline, 'manual preview gate expired');
    await delay(100);
  }
  const actionResponse = page.waitForResponse(value =>
    new URL(value.url()).pathname === endpoint && value.request().method() === 'POST');
  await dialog.getByRole('button', { name: 'Resume codex conversation', exact: true }).click();
  const action = await actionResponse;
  assert.ok(action.ok());
  assert.equal((await action.json()).outcome, 'consumed');
  assert.equal(posts.length, 1);
  assert.equal(posts[0].kind, 'native');
  assert.equal(posts[0].confirm, false);
  assert.equal(posts[0].context, undefined);
  assert.equal(posts[0].revision, preview.state.revision);
  assert.equal(posts[0].host_revision, preview.host_revision);
  assert.equal(posts[0].instance, preview.instance);
  await expect(dialog).toHaveCount(0);
  console.log(JSON.stringify({
    completedTaskPreview: true, manualRecoveryAvailable: true,
    previewRecoveryPosts: 0, explicitNativeRecoveryPosts: 1,
    nativeIntentConsumed: true, revisionAndInstanceBound: true,
    sharedTerminalContext: false, browserVersion: browser.version(), chromiumSandbox: true, sandboxArgumentsChecked: true,
  }));
} finally {
  clearTimeout(deadline);
  process.removeListener('SIGTERM', stop);
  await browser.close();
}
