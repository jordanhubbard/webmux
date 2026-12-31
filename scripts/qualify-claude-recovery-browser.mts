// Opt-in browser driver for qualify-claude-recovery.py's private controller.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';

const require = createRequire(new URL('../webmux/package.json', import.meta.url));
const { chromium, expect } = require('@playwright/test') as typeof import('../webmux/node_modules/@playwright/test/index.js');
const [base, session, executablePath, mode, output] = process.argv.slice(2);
const url = new URL(base);
assert.equal(url.protocol, 'http:');
assert.equal(url.hostname, '127.0.0.1');
assert.ok(url.port && !url.username && !url.password && !url.search && !url.hash);
assert.equal(url.pathname, '/');
assert.match(session, /^[a-f0-9-]{36}$/);
assert.ok(executablePath.startsWith('/') && output.startsWith('/'));
assert.ok(mode === 'native' || mode === 'shell');
const endpoint = `/api/session-recovery/${session}`;
const browser = await chromium.launch({ executablePath, headless: true, chromiumSandbox: true });
try {
  const context = await browser.newContext();
  const page = await context.newPage();
  page.setDefaultTimeout(25_000);
  const posts: Record<string, unknown>[] = [];
  page.on('request', request => {
    if (new URL(request.url()).pathname === endpoint && request.method() === 'POST') {
      posts.push(request.postDataJSON() as Record<string, unknown>);
    }
  });
  await page.goto(url.href, { waitUntil: 'domcontentloaded' });
  const tile = page.getByTestId(`tile-cell-${session}`);
  await expect(tile.locator('.xterm-screen')).toBeVisible();
  const response = page.waitForResponse(value =>
    new URL(value.url()).pathname === endpoint && value.request().method() === 'POST');
  await tile.getByRole('button', { name: 'Recover work', exact: true }).click();
  const first = await response;
  if (mode === 'native') {
    assert.ok(first.ok());
    assert.equal((await first.json()).outcome, 'consumed');
    await expect(tile.getByText('Opening the saved conversation in the terminal.', { exact: true })).toBeVisible();
    assert.equal(posts.length, 1);
    assert.equal(posts[0].kind, 'native');
  } else {
    assert.equal(first.status(), 400);
    const dialog = page.getByRole('dialog', { name: 'Could not recover work', exact: true });
    await expect(dialog.getByRole('alert')).toHaveText('the native Claude conversation is missing or belongs to a different project');
    await page.screenshot({ path: join(output, 'missing-conversation.png') });
    assert.equal(posts.length, 1);
    const fallback = page.waitForResponse(value =>
      new URL(value.url()).pathname === endpoint && value.request().method() === 'POST');
    await dialog.getByRole('button', { name: 'Open a shell instead', exact: true }).click();
    const opened = await fallback;
    assert.ok(opened.ok());
    assert.equal((await opened.json()).outcome, 'consumed');
    await expect(tile.getByText('Opening a shell in the terminal.', { exact: true })).toBeVisible();
    await expect(dialog).toHaveCount(0);
    assert.equal(posts.length, 2);
    assert.equal(posts[0].kind, 'native');
    assert.equal(posts[1].kind, 'shell');
    assert.notEqual(posts[0].id, posts[1].id);
  }
  for (const request of posts) {
    assert.equal(request.confirm, true);
    assert.equal(request.context, undefined);
    assert.equal(typeof request.revision, 'number');
    assert.equal(typeof request.host_revision, 'number');
    assert.equal(typeof request.instance, 'string');
  }
  writeFileSync(join(output, `${mode}-browser.json`), JSON.stringify({
    passed: true, mode, browser: browser.version(), chromiumSandbox: true, posts,
  }, null, 2), { mode: 0o600, flag: 'wx' });
} finally {
  await browser.close();
}
