import { disposeFixtureTerminal, observeFixtureBrowser } from './terminal-lifecycle.mts';
import { test, expect, type Page, type Request } from '@playwright/test';
import http from 'node:http';
import { writeFileSync, rmSync } from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { browserTestHome } from '../../webmux/scripts/browser-test-home.mts';

for (const scenario of ['plain', 'plain-interrupted', 'osc8', 'gh-browser', 'browser', 'open', 'xdg-open'] as const) {
const linkKind = scenario === 'plain-interrupted' ? 'plain' : scenario;
const interruptFirstFrames = scenario === 'plain-interrupted';
test(`browser companion routes ${scenario} authentication and completes a loopback callback`, async ({ page, request }, info) => {
  test.setTimeout(90_000);
  const modeTraffic: { viewer: string; direction: string; at: number; controls: string[] }[] = [];
  const traceModes = (viewer: Page, name: string) => viewer.on('websocket', socket => {
    if (!new URL(socket.url()).pathname.startsWith('/api/term/')) return;
    const record = (direction: string, payload: string | Buffer) => {
      if (modeTraffic.length >= 64) return;
      const message = JSON.parse(payload.toString()) as { type?: string; data?: string };
      if (typeof message.data !== 'string') return;
      // Keep only mode query/reply controls, never terminal commands or content.
      const controls = message.data.match(/\x1b\[\??\d+(?:;\d+)?\$[py]/g);
      if (controls) modeTraffic.push({ viewer: name, direction, at: Date.now(), controls });
    };
    socket.on('framesent', frame => record('framesent', frame.payload));
    socket.on('framereceived', frame => record('framereceived', frame.payload));
  });
  if (linkKind === 'gh-browser') traceModes(page, 'active');
  const replies: unknown[] = [];
  page.on('response', async response => {
    if (!response.url().endsWith('/browser')) return;
    try {
      const { url, error } = await response.json();
      const sent = response.request().postDataJSON() as { action?: string; url?: string } | null;
      replies.push({ status: response.status(), action: sent?.action, requestedURL: sent?.url, url, error });
      if (replies.length > 20) replies.shift();
    } catch { /* request may have been canceled during teardown */ }
  });
  const shellLaunch = linkKind !== 'plain' && linkKind !== 'osc8';
  test.skip(shellLaunch && process.platform === 'win32', 'Local tmux shell handoff requires Unix');
  // All cases use the real worker and page. One case replaces only the first
  // two response images with the actual transient rendering-error shape.
  const interruptedActions = new Set<string>();
  let navigationRequests = 0;
  let received = '';
  let pageReady = false;
  const began = performance.now();
  const elapsed = () => Math.round(performance.now() - began);
  let identityReachedAt: number | undefined;
  let documentReadyAt: number | undefined;
  const openAction: { startedAt?: number; completedAt?: number } = {};
  type FramePoll = { startedAt: number; completedAt?: number; status?: number; location?: string };
  const firstFramePolls: FramePoll[] = [];
  const inputReceipts: unknown[] = [];
  let inputGeometry: unknown;
  const geometrySamples: unknown[] = [];
  const callback = http.createServer((req, res) => {
    const url = new URL(req.url!, 'http://localhost');
    if (url.pathname === '/callback') received = url.searchParams.get('code') ?? '';
    if (url.pathname === '/ready') {
      pageReady = true;
      documentReadyAt ??= elapsed();
    }
    res.end('<h1>Authorization complete. Return to your terminal.</h1>');
  });
  await new Promise<void>(resolve => callback.listen(0, '127.0.0.1', resolve));
  const callbackPort = (callback.address() as { port: number }).port;
  const identity = http.createServer((req, res) => {
    if (req.method === 'GET' && req.url === '/authorize') identityReachedAt ??= elapsed();
    if (req.url === '/fixture-input' && req.method === 'POST') {
      // Only this synthetic identity document can send fixture receipts. Bound
      // storage so diagnostics cannot turn a failing input loop into a leak.
      let body = '';
      req.on('data', chunk => { if (body.length <= 8192) body += chunk.toString().slice(0, 8193 - body.length); });
      req.on('end', () => {
        if (body.length <= 8192 && inputReceipts.length < 100) {
          try { inputReceipts.push(JSON.parse(body)); } catch { /* malformed fixture receipt */ }
        }
        res.end();
      });
      return;
    }
    res.setHeader('Content-Type', 'text/html');
    res.end(`<html><body style="margin:0"><form action="http://127.0.0.1:${callbackPort}/callback">
      <input name="code" aria-label="Authorization code" style="position:absolute;left:40px;top:40px;width:300px;height:40px">
      <button style="position:absolute;left:40px;top:120px;width:200px;height:40px">Authorize</button>
      </form><script>
      let sequence = 0;
      for (const type of ['pointerdown', 'focusin', 'focusout', 'keydown', 'beforeinput', 'input', 'submit']) {
        document.addEventListener(type, event => {
          const input = document.querySelector('input');
          const rect = input.getBoundingClientRect();
          const describe = element => ({ tag: element?.tagName, name: element?.getAttribute?.('name') });
          navigator.sendBeacon('/fixture-input', JSON.stringify({
            sequence: ++sequence, type, key: event.key, target: describe(event.target),
            active: describe(document.activeElement), value: input.value,
            x: event.clientX, y: event.clientY, width: innerWidth, height: innerHeight,
            input: { x: rect.x, y: rect.y, width: rect.width, height: rect.height }
          }));
        }, true);
      }
      addEventListener('DOMContentLoaded', () => fetch('http://127.0.0.1:${callbackPort}/ready', { mode: 'no-cors' }));
      </script></body></html>`);
  });
  await new Promise<void>(resolve => identity.listen(0, '127.0.0.1', resolve));
  const identityURL = `http://127.0.0.1:${(identity.address() as { port: number }).port}/authorize`;
  const created = await request.post('/api/sessions', { data: { transport: 'local', cols: 80, rows: 24 } });
  expect(created.ok()).toBe(true);
  const session = await created.json();
  const browserPath = `/api/sessions/${session.id}/browser`;
  const location = (url: unknown) => url === identityURL ? 'fixture' : url === 'about:blank' ? 'blank' : 'other';
  type BrowserAction = {
    action: string;
    requestedLocation: string;
    startedAt: number;
    headersAt?: number;
    status?: number;
    finishedAt?: number;
    failedAt?: number;
  };
  const initialActions = new Map<Request, BrowserAction>();
  page.on('request', outgoing => {
    if (outgoing.method() !== 'POST' || new URL(outgoing.url()).pathname !== browserPath || initialActions.size >= 24) return;
    const { action, url } = (outgoing.postDataJSON() ?? {}) as { action?: string; url?: string };
    if (action !== 'start' && action !== 'navigate' && action !== 'resize') return;
    initialActions.set(outgoing, { action, requestedLocation: location(url), startedAt: elapsed() });
  });
  page.on('response', response => {
    const record = initialActions.get(response.request());
    if (record) {
      record.headersAt = elapsed();
      record.status = response.status();
    }
  });
  page.on('requestfinished', outgoing => {
    const record = initialActions.get(outgoing);
    if (record) record.finishedAt = elapsed();
  });
  page.on('requestfailed', outgoing => {
    const record = initialActions.get(outgoing);
    if (record) record.failedAt = elapsed();
  });
  const endFixtureBrowser = observeFixtureBrowser(page, request, session.id);
  if (interruptFirstFrames) {
    await page.route(`**/api/sessions/${session.id}/browser`, async route => {
      if (route.request().method() !== 'POST') { await route.continue(); return; }
      const action = route.request().postDataJSON() as { action: string };
      if (action.action === 'navigate') navigationRequests++;
      if (!['start', 'navigate'].includes(action.action) || interruptedActions.has(action.action)) {
        await route.continue(); return;
      }
      // Execute each real action once; only its screenshot response is lost.
      const response = await route.fetch();
      expect(response.ok()).toBe(true);
      const frame = await response.json();
      expect(frame.protocol).toBe(3);
      delete frame.image;
      interruptedActions.add(action.action);
      await route.fulfill({ response, json: { ...frame, error: 'Page rendering was interrupted; retry or open the site in your browser' } });
    });
  }
  const launchConfig = path.join(browserTestHome(__dirname), `browser-launch-${session.id}.json`);
  // Keep an earlier viewer connected: the active terminal must claim browser
  // requests instead of allowing the first tab to receive them forever.
  const idleViewer = linkKind === 'gh-browser' ? await page.context().newPage() : null;
  if (idleViewer) {
    traceModes(idleViewer, 'earlier');
    await idleViewer.goto('/');
    await expect(idleViewer.getByTestId(`tile-cell-${session.id}`).locator('.xterm-screen')).toBeVisible();
  }
  try {
    if (linkKind === 'osc8') {
      // Some tmux/terminfo combinations strip OSC 8. Inject that exact PTY
      // output at the transport boundary to exercise xterm's native link path.
      await page.routeWebSocket(/\/api\/term\//, socket => {
        const server = socket.connectToServer();
        server.onMessage(raw => {
          const message = JSON.parse(raw.toString());
          if (message.type === 'output') message.data = message.data.replaceAll('WEBMUX_OSC8_FIXTURE',
            `\x1b]8;;${identityURL}\x1b\\Remote sign-in\x1b]8;;\x1b\\`);
          socket.send(JSON.stringify(message));
        });
      });
    }
    await page.goto('/');
    let popups = 0;
    page.on('popup', () => { popups++; });
    if (shellLaunch) {
      writeFileSync(launchConfig, JSON.stringify({ url: identityURL, mode: linkKind }), { mode: 0o600 });
      const quote = (value: string) => "'" + value.replaceAll("'", "'\\''") + "'";
      await page.getByTestId(`tile-cell-${session.id}`).locator('.xterm-screen').click({ position: { x: 30, y: 100 } });
      await page.keyboard.type([process.execPath, path.resolve(__dirname, 'browser-launch-fixture.mts'), launchConfig].map(quote).join(' '));
      await page.keyboard.press('Enter');
      await expect(page.getByTestId(`tile-cell-${session.id}`).locator('.xterm-rows')).toContainText('Press Enter to launch the authentication browser.');
      // This is the user's exact action: Enter inside the CLI, no link click or URL paste.
      await page.keyboard.press('Enter');
    } else if (process.platform !== 'win32') {
      // Drive an actual CLI-produced terminal link, not the companion URL field.
      const input = page.getByTestId(`tile-cell-${session.id}`).locator('.xterm-helper-textarea');
      await input.focus();
      const command = linkKind === 'plain'
        ? String.raw`printf '\n${identityURL}\n'`
        : String.raw`printf '\nWEBMUX_OSC8_FIXTURE\n'`;
      await page.keyboard.type(command);
      await page.keyboard.press('Enter');
      const linkText = linkKind === 'plain' ? identityURL : 'Remote sign-in';
      const line = page.getByTestId(`tile-cell-${session.id}`).locator('.xterm-rows').getByText(linkText, { exact: true }).last();
      await expect(line).toBeVisible();
      // Row spans are an accessibility mirror; xterm-screen receives pointer
      // events. Reacquire geometry if a redraw replaces the span mid-click.
      await expect(async () => {
        const choice = page.getByRole('button', { name: 'Use browser on terminal host' });
        if (await choice.isVisible()) return;
        const box = await line.boundingBox();
        if (!box) throw new Error('Terminal row was redrawn before link activation');
        await page.mouse.move(box.x + 25, box.y + box.height / 2);
        await page.mouse.click(box.x + 25, box.y + box.height / 2);
        await expect(choice).toBeVisible({ timeout: 1000 });
      }).toPass({ timeout: 10_000 });
    } else {
      await page.getByTestId(`tile-cell-${session.id}`).getByRole('button', { name: 'Session tools', exact: true }).click();
      await page.getByRole('button', { name: 'Open browser', exact: true }).click();
    }
    if (process.platform !== 'win32') {
      openAction.startedAt = elapsed();
      await page.getByRole('button', { name: 'Use browser on terminal host' }).click();
      openAction.completedAt = elapsed();
    }
    const viewport = page.getByAltText('Interactive remote browser viewport');
    await expect(viewport).toBeVisible({ timeout: 30_000 });
    if (process.platform === 'win32') {
      await page.getByRole('textbox', { name: 'Remote browser URL' }).fill(identityURL);
      openAction.startedAt = elapsed();
      await page.getByRole('button', { name: 'Go', exact: true }).click();
      openAction.completedAt = elapsed();
    }
    // Wait for navigation to reach the worker before interacting with its frame.
    await expect.poll(async () => {
      const poll: FramePoll = { startedAt: elapsed() };
      if (firstFramePolls.length < 24) firstFramePolls.push(poll);
      const res = await request.post(browserPath, { data: { action: 'frame' } });
      poll.completedAt = elapsed();
      poll.status = res.status();
      const { url } = await res.json();
      poll.location = location(url);
      return url;
    }).toBe(identityURL);
    // Navigation can report its URL before the new document can receive input.
    await expect.poll(() => pageReady).toBe(true);
    // The viewport follows the drawer after a debounced resize. Match all
    // three geometries: an old image and worker can agree while that resize
    // is still pending, causing a precomputed click to miss its field.
    let geometry = { width: 1100, height: 760 };
    await expect.poll(async () => {
      const response = await request.post(`/api/sessions/${session.id}/browser`, { data: { action: 'frame' } });
      const remote = await response.json();
      const displayed = await viewport.evaluate(el => {
        const image = el as HTMLImageElement;
        const area = image.parentElement!.getBoundingClientRect();
        return { width: image.naturalWidth, height: image.naturalHeight,
          requestedWidth: Math.max(320, Math.min(2560, Math.round(area.width))),
          requestedHeight: Math.max(240, Math.min(1600, Math.round(area.height))) };
      });
      geometry = { width: remote.width, height: remote.height };
      geometrySamples.push({ displayed, remote: { width: remote.width, height: remote.height, error: remote.error } });
      if (geometrySamples.length > 20) geometrySamples.shift();
      return displayed.width === remote.width && displayed.height === remote.height
        && displayed.requestedWidth === remote.width && displayed.requestedHeight === remote.height;
    }).toBe(true);
    const bounds = (await viewport.boundingBox())!;
    inputGeometry = { bounds, geometry };
    await viewport.click({ position: { x: 100 * bounds.width / geometry.width, y: 60 * bounds.height / geometry.height } });
    if (linkKind === 'gh-browser') {
      // Real combined modifiers previously failed JSON decoding at both hops.
      await page.keyboard.press('Control+Shift+ArrowRight');
      await page.keyboard.press('Meta+Shift+ArrowRight');
      await expect(page.getByRole('alert')).toHaveCount(0);
    }
    await page.keyboard.type('callback-proof');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Enter');
    await expect(page.getByRole('alert')).toHaveCount(0);
    await expect.poll(() => received, { timeout: 15_000 }).toBe('callback-proof');
    await expect.poll(() => inputReceipts).toEqual(expect.arrayContaining([
      expect.objectContaining({ type: 'pointerdown', target: { tag: 'INPUT', name: 'code' } }),
      expect.objectContaining({ type: 'input', value: 'callback-proof' }),
      expect.objectContaining({ type: 'submit', value: 'callback-proof' }),
    ]));
    const receiptPath = info.outputPath('browser-input-receipts.json');
    writeFileSync(receiptPath, JSON.stringify({ linkKind, received, inputGeometry, inputReceipts }));
    await info.attach('browser-input-receipts', {
      path: receiptPath,
      contentType: 'application/json',
    });
    expect(popups).toBe(0);
    expect(page.context().pages()).toHaveLength(idleViewer ? 2 : 1);
    if (idleViewer) await expect(idleViewer.locator('aside.browser-companion')).toHaveCount(0);
    await expect(page.getByRole('textbox', { name: 'Remote browser URL' })).toHaveValue(/\/callback\?code=callback-proof/, { timeout: 20_000 }).catch(async error => {
      const state = await page.evaluate(() => ({ visibility: document.visibilityState, active: document.activeElement?.tagName }));
      await info.attach('browser-navigation-diagnostics', { body: JSON.stringify({ state, replies }), contentType: 'application/json' });
      console.error(JSON.stringify({ state, replies }));
      throw error;
    });
    if (interruptFirstFrames) {
      expect([...interruptedActions].sort()).toEqual(['navigate', 'start']);
      expect(navigationRequests).toBe(1);
    }
    const before = await request.post(`/api/sessions/${session.id}/browser`, { data: { action: 'frame' } });
    const target = (await before.json()).target;
    await page.screenshot({ path: 'test-results/browser-companion.png' });
    await page.getByRole('button', { name: 'Return to terminal' }).click();
    await expect(viewport).not.toBeVisible();
    await page.getByTestId(`tile-cell-${session.id}`).getByRole('button', { name: 'Session tools', exact: true }).click();
    await page.getByRole('button', { name: 'Open browser', exact: true }).click();
    await expect(viewport).toBeVisible();
    const reopened = await request.post(`/api/sessions/${session.id}/browser`, { data: { action: 'frame' } });
    expect((await reopened.json()).target).toBe(target);
    await page.getByRole('button', { name: 'End browser', exact: true }).click();
    await expect(viewport).not.toBeVisible();
    const ended = await request.post(`/api/sessions/${session.id}/browser`, { data: { action: 'frame' } });
    expect(ended.status()).toBe(503);
  } catch (error) {
    // Snapshot before querying the page or cleaning up the fixture. Aborting
    // an outstanding action during teardown would obscure its state at failure.
    const initialNavigation = {
      observedAt: elapsed(), openAction, identityReachedAt, documentReadyAt,
      actions: Array.from(initialActions.values(), record => ({ ...record })),
      framePolls: firstFramePolls.map(record => ({ ...record })),
    };
    const viewer = await page.evaluate(() => ({
      visibility: document.visibilityState,
      active: { tag: document.activeElement?.tagName, label: document.activeElement?.getAttribute('aria-label') },
    })).catch(() => null);
    // The worker runs one action at a time and only reports its navigation
    // trace in a reply. A frame request queues behind a still-pending navigate,
    // so it returns that trace once the worker's 15-second step bound ends.
    const workerSettlement = initialNavigation.actions.some(record =>
      record.action === 'navigate' && record.headersAt === undefined && record.failedAt === undefined)
      ? await (async () => {
        const startedAt = elapsed();
        try {
          const res = await request.post(browserPath, { data: { action: 'frame' }, timeout: 20_000 });
          const frame = await res.json().catch(() => ({}));
          return { startedAt, completedAt: elapsed(), status: res.status(), location: location(frame.url),
            navigationDiagnostics: frame.navigationDiagnostics ?? null };
        } catch (settleError) {
          return { startedAt, failedAt: elapsed(), error: String(settleError).split('\n')[0].slice(0, 200) };
        }
      })()
      : null;
    const diagnosticsPath = info.outputPath('browser-input-diagnostics.json');
    writeFileSync(diagnosticsPath, JSON.stringify({
      linkKind, received, pageReady, inputGeometry, geometrySamples, inputReceipts, viewer, replies, initialNavigation,
      workerSettlement,
    }));
    await info.attach('browser-input-diagnostics', {
      path: diagnosticsPath,
      contentType: 'application/json',
    });
    console.error('Browser companion workflow failed:', String(error).split('\n').slice(0, 4).join('\n'));
    throw error;
  } finally {
    if (linkKind === 'gh-browser') {
      const trafficPath = info.outputPath('terminal-mode-traffic.json');
      writeFileSync(trafficPath, JSON.stringify(modeTraffic));
      await info.attach('terminal-mode-traffic', { path: trafficPath, contentType: 'application/json' });
    }
    await idleViewer?.close();
    rmSync(launchConfig, { force: true });
    try {
      await endFixtureBrowser();
      await disposeFixtureTerminal(request, session.id, info);
    } finally {
      // Local Unix terminals intentionally persist in tmux after disconnection.
      if (process.platform !== 'win32') { try { execFileSync('tmux', ['kill-session', '-t', `webmux-${session.id}`]); } catch { /* already exited */ } }
      identity.closeAllConnections(); callback.closeAllConnections();
      await Promise.all([new Promise<void>(resolve => identity.close(() => resolve())), new Promise<void>(resolve => callback.close(() => resolve()))]);
    }
  }
});

}

// Each case loads a complete workspace; the full suite shares one client IP.
// Let the production API budget reset before unrelated workspace tests start.
// Browser input itself has its own independently tested rate limit.
test.afterAll(async ({ request }) => {
  test.setTimeout(75_000);
  const response = await request.get('/api/auth/status');
  const seconds = Number(response.headers()['ratelimit-reset']);
  if (Number.isFinite(seconds) && seconds > 0) {
    await new Promise(resolve => setTimeout(resolve, Math.min(seconds, 60) * 1000 + 100));
  }
});
