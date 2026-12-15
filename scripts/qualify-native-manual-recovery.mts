// Read the real recovery status. Only the browser's Recover button can change it.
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
  const recover = tile.getByRole('button', { name: 'Recover work', exact: true });
  await expect(recover).toBeEnabled();
  const response = await page.request.get(new URL(`${endpoint}?view=summary`, url).href);
  assert.ok(response.ok());
  const preview = await response.json();
  assert.equal(preview.state.task.status, 'complete');
  assert.equal(preview.state.activity.cli, 'codex');
  assert.ok(preview.state.activity.native_session_id);
  assert.equal(preview.waiting, true);
  assert.equal(preview.can_resume_cli, true);
  assert.equal(posts.length, 0, 'the browser submitted recovery before the click');
  writeFileSync(join(controlRoot, 'manual-preview-ready.json'), JSON.stringify({
    completedTaskPreview: true, manualRecoveryAvailable: true, previewRecoveryPosts: 0,
  }), { flag: 'wx', mode: 0o600 });
  const gateDeadline = Date.now() + 20_000;
  while (!existsSync(join(controlRoot, 'allow-manual-click'))) {
    assert.ok(!stopping && Date.now() < gateDeadline, 'manual preview gate expired');
    await delay(100);
  }
  assert.equal(posts.length, 0, 'the browser submitted recovery before the click');
  const clickPreviewResponse = page.waitForResponse(value =>
    new URL(value.url()).pathname === endpoint && value.request().method() === 'GET');
  const actionResponse = page.waitForResponse(value =>
    new URL(value.url()).pathname === endpoint && value.request().method() === 'POST');
  await recover.click();
  const [clickPreview, action] = await Promise.all([clickPreviewResponse, actionResponse]);
  assert.ok(clickPreview.ok());
  const clickState = await clickPreview.json();
  assert.equal(clickState.state.task.status, 'complete');
  assert.equal(clickState.state.activity.native_session_id, preview.state.activity.native_session_id);
  assert.equal(clickState.waiting, true);
  assert.equal(clickState.can_resume_cli, true);
  assert.equal(clickState.host_revision, preview.host_revision);
  assert.equal(clickState.instance, preview.instance);
  assert.ok(action.ok());
  assert.equal((await action.json()).outcome, 'consumed');
  assert.equal(posts.length, 1);
  assert.equal(posts[0].kind, 'native');
  assert.equal(posts[0].confirm, true);
  assert.equal(posts[0].context, undefined);
  assert.equal(posts[0].revision, clickState.state.revision);
  assert.equal(posts[0].host_revision, clickState.host_revision);
  assert.equal(posts[0].instance, clickState.instance);
  await expect(tile.getByText('Opening the saved conversation in the terminal.', { exact: true })).toBeVisible();
  await expect(page.getByRole('dialog', { name: 'Recover work', exact: true })).toHaveCount(0);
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
