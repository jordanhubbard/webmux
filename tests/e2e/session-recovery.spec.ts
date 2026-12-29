import { test, expect, type WebSocketRoute } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import path from 'node:path';
import { browserTestHome } from '../../webmux/scripts/browser-test-home.mts';
import type { Session } from '../../webmux/frontend/src/types';
import { disposeFixtureTerminal } from './terminal-lifecycle.mts';

test('nested pane resizing keeps Close at the upper-right corner', async ({ page }) => {
  // This exercises the real layout and pointer handlers. Native shell startup
  // has its own tests, including the separately hosted Windows Stop fixture.
  const ids = Array.from({ length: 5 }, () => randomUUID());
  const timestamp = new Date().toISOString();
  const sessions: Session[] = ids.map((id, index) => ({
    id, kind: 'terminal', transport: 'local', state: 'connected',
    hostname: 'localhost', title: `Pane ${index + 1}`, owner: '', username: '', host_id: '', key_id: '',
    cols: 80, rows: 24, row: index, col: 0, persistent: true, minimized: false,
    created_at: timestamp, updated_at: timestamp,
  }));
  await page.route('**/api/sessions', route => route.request().method() === 'GET'
    ? route.fulfill({ json: sessions })
    : route.fallback());
  await page.routeWebSocket(/\/api\/term\//, socket => {
    const id = new URL(socket.url()).pathname.split('/').at(-1);
    expect(ids).toContain(id);
    socket.send(JSON.stringify({ type: 'status', session_id: id, state: 'connected', viewer_id: id }));
  });
  const leaf = (sessionId: string) => ({ kind: 'leaf', sessionId } as const);
  const vertical = {
    kind: 'split', id: 'close-height', direction: 'vertical', ratio: 0.5,
    first: leaf(ids[0]), second: leaf(ids[1]),
  };
  const heightOuter = {
    kind: 'split', id: 'outer-height', direction: 'vertical', ratio: 0.12,
    first: vertical, second: leaf(ids[2]),
  };
  const horizontal = {
    kind: 'split', id: 'close-width', direction: 'horizontal', ratio: 0.65,
    first: heightOuter, second: leaf(ids[3]),
  };
  const layout = {
    kind: 'split', id: 'outer-width', direction: 'horizontal', ratio: 0.12,
    first: horizontal, second: leaf(ids[4]),
  };
  await page.setViewportSize({ width: 1050, height: 650 });
  await page.addInitScript(tree => localStorage.setItem('webmux-tiling-layout-v1', JSON.stringify(tree)), layout);
  await page.goto('/');
  const pane = page.locator(`[data-tiling-pane="${ids[0]}"]`);
  const close = pane.getByRole('button', { name: 'Close window', exact: true });
  await expect(close).toBeVisible();
  const expectCloseAtCorner = async (bounds: NonNullable<Awaited<ReturnType<typeof pane.boundingBox>>>) => {
    const button = (await close.boundingBox())!;
    expect(bounds.x + bounds.width - button.x - button.width).toBeCloseTo(2, 0);
    expect(button.y - bounds.y).toBeCloseTo(2, 0);
    expect(button.y + button.height).toBeLessThanOrEqual(bounds.y + bounds.height);
    await close.click({ trial: true });
  };
  const initial = (await pane.boundingBox())!;
  await expectCloseAtCorner(initial);

  for (const [id, axis] of [['close-width', 'x'], ['close-height', 'y']] as const) {
    const split = page.locator(`[data-split-id="${id}"]`);
    const divider = (await split.locator(':scope > [role="separator"]').boundingBox())!;
    const bounds = (await split.boundingBox())!;
    const x = divider.x + Math.min(16, divider.width / 2);
    const y = divider.y + Math.min(16, divider.height / 2);
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(axis === 'x' ? bounds.x + 1 : x, axis === 'y' ? bounds.y + 1 : y);
    await page.mouse.up();
  }

  const resized = (await pane.boundingBox())!;
  expect(resized.width).toBeLessThan(initial.width);
  expect(resized.height).toBeLessThan(initial.height);
  await expectCloseAtCorner(resized);
});

test('a normally closed viewer reconnects to the same live terminal', async ({ page, request }) => {
  test.skip(process.platform === 'win32', 'Native tmux lifecycle qualification requires Unix');
  const created = await request.post('/api/sessions', { data: { transport: 'local', cols: 100, rows: 30 } });
  expect(created.ok()).toBe(true);
  const { id } = await created.json();
  const target = `webmux-${id}`;
  const endpoint = `/api/term/${encodeURIComponent(id)}`;
  const panePid = () => execFileSync('tmux', ['display-message', '-p', '-t', target, '#{pane_pid}'], { encoding: 'utf8' }).trim();
  let viewer: WebSocketRoute | undefined;
  let connections = 0;
  await page.routeWebSocket(url => url.pathname === endpoint, route => {
    viewer = route;
    connections++;
    route.connectToServer();
  });
  await page.clock.install();
  try {
    await page.goto('/');
    const tile = page.getByTestId(`tile-cell-${id}`);
    await expect(tile.locator('.xterm-helper-textarea')).toBeVisible();
    await expect.poll(async () => (await (await request.get(`/api/session-recovery/${id}`)).json()).shell_ready).toBe(true);
    const originalPid = panePid();
    await expect.poll(() => connections).toBe(1);

    // Only the viewer closes. Its provider and shell remain owned by WebMux.
    await viewer!.close({ code: 1000 });
    expect((await (await request.get(`/api/sessions/${id}`)).json()).state).toBe('connected');
    await expect.poll(() => connections, { timeout: 6000 }).toBe(2);
    await expect(tile.getByRole('button', { name: 'Reconnect viewer', exact: true })).toHaveCount(0);
    await tile.locator('.xterm-helper-textarea').focus();
    await page.keyboard.type("printf '\\nVIEWER_%s\\n' RECOVERED");
    await page.keyboard.press('Enter');
    await expect(tile.locator('.xterm-rows')).toContainText('VIEWER_RECOVERED');
    expect(panePid()).toBe(originalPid);

    await viewer!.close({ code: 1000, reason: 'Session deleted' });
    await expect(tile.getByRole('button', { name: 'Reconnect viewer', exact: true })).toBeVisible();
    await page.clock.runFor(1500);
    expect(connections).toBe(2);

    // Keep assertions scoped to the grid while the terminal stays mounted off-screen.
    const gridTile = page.getByTestId('tiling-workspace').getByTestId(`tile-cell-${id}`);
    const protectedClose = await request.delete(`/api/sessions/${id}?preserve_recovery=true`);
    expect(protectedClose.status()).toBe(409);
    expect(await protectedClose.json()).toMatchObject({ code: 'session-window-keeps-terminal' });
    const live = await (await request.get(`/api/sessions/${id}`)).json();
    await gridTile.getByRole('button', { name: 'Close window', exact: true }).click();
    if (live.local_lifecycle) {
      await page.getByRole('button', { name: 'Hide and keep running', exact: true }).click();
    }
    await expect(gridTile).toBeHidden();
    const stored = await request.get(`/api/sessions/${id}`);
    expect(stored.ok()).toBe(true);
    expect(await stored.json()).toMatchObject({ id, minimized: true, state: 'connected' });
    await page.reload();
    await expect(gridTile).toBeHidden();
    await page.getByRole('button', { name: 'Go to session', exact: true }).click();
    await page.getByTestId(`session-option-${id}`).click();
    await expect(gridTile.locator('.xterm-helper-textarea')).toBeVisible();
    expect(panePid()).toBe(originalPid);
  } finally {
    await request.delete(`/api/sessions/${id}`);
  }
});

test('a viewer that stops receiving frames reconnects to the same live terminal', async ({ page, request }) => {
  test.skip(process.platform === 'win32', 'Native tmux lifecycle qualification requires Unix');
  const created = await request.post('/api/sessions', { data: { transport: 'local', cols: 100, rows: 30 } });
  expect(created.ok()).toBe(true);
  const { id } = await created.json();
  const target = `webmux-${id}`;
  const endpoint = `/api/term/${encodeURIComponent(id)}`;
  const panePid = () => execFileSync('tmux', ['display-message', '-p', '-t', target, '#{pane_pid}'], { encoding: 'utf8' }).trim();
  let connections = 0;
  let heartbeatReceived = false;
  let dropFrames = false;
  await page.routeWebSocket(url => url.pathname === endpoint, route => {
    const original = ++connections === 1;
    const upstream = route.connectToServer();
    upstream.onMessage(message => {
      if (original && dropFrames) return;
      route.send(message);
      if (original && typeof message === 'string' && JSON.parse(message).type === 'viewer_heartbeat') {
        heartbeatReceived = true;
      }
    });
  });
  await page.clock.install();
  try {
    await page.goto('/');
    const tile = page.getByTestId(`tile-cell-${id}`);
    await expect(tile.locator('.xterm-helper-textarea')).toBeVisible();
    await expect.poll(async () => (await (await request.get(`/api/session-recovery/${id}`)).json()).shell_ready).toBe(true);
    await expect.poll(() => heartbeatReceived, { timeout: 10_000 }).toBe(true);
    const originalPid = panePid();
    expect(connections).toBe(1);

    // Leave both transports open while the first viewer receives no frames.
    dropFrames = true;
    await page.clock.fastForward(20_100);
    await page.clock.runFor(1_100);
    await expect.poll(() => connections).toBe(2);
    expect((await (await request.get(`/api/sessions/${id}`)).json()).state).toBe('connected');
    await expect(tile.getByRole('button', { name: 'Reconnect viewer', exact: true })).toHaveCount(0);
    await tile.locator('.xterm-helper-textarea').focus();
    await page.keyboard.type("printf '\\nSTALLED_%s\\n' RECOVERED");
    await page.keyboard.press('Enter');
    await expect(tile.locator('.xterm-rows')).toContainText('STALLED_RECOVERED');
    expect(panePid()).toBe(originalPid);
  } finally {
    await request.delete(`/api/sessions/${id}`);
  }
});

test('local recovery keeps surviving jobs, requires explicit replay, and restores a terminal with one click', async ({ page, request }, info) => {
  test.skip(process.platform === 'win32', 'Native tmux lifecycle qualification requires Unix');
  test.setTimeout(90_000);
  const previous = (await (await request.get('/api/config')).json()).app.session_logging?.enabled ?? false;
  expect((await request.put('/api/config', { data: { app: { session_logging: { enabled: true } } } })).ok()).toBe(true);
  const created = await request.post('/api/sessions', { data: { transport: 'local', cols: 100, rows: 30 } });
  expect(created.ok()).toBe(true);
  const session = await created.json();
  const target = `webmux-${session.id}`;
  const marker = `RECOVERY_MARKER_${session.id}`;
  const executions = path.join(browserTestHome(__dirname), `recovery-executions-${session.id}.txt`);
  const panePid = () => execFileSync('tmux', ['display-message', '-p', '-t', target, '#{pane_pid}'], { encoding: 'utf8' }).trim();
  const count = () => { try { return readFileSync(executions, 'utf8').trim().split('\n').length; } catch { return 0; } };
  const observations: unknown[] = [{ kind: 'test environment', shell: process.env.SHELL ?? null }];
  const recovery = async () => {
    const value = await (await request.get(`/api/session-recovery/${session.id}`)).json();
    observations.push({ at: Date.now(), live: value.live, waiting: value.waiting, shell_ready: value.shell_ready, message: value.message, host_revision: value.host_revision, instance: value.instance, disposition: value.state?.disposition, pending: value.state?.pending, activity_running: value.state?.activity?.running });
    return value;
  };
  let holdRecoveryUpdates = true;
  await page.routeWebSocket(url => url.pathname === `/api/term/${session.id}`, route => {
    const server = route.connectToServer();
    server.onMessage(message => {
      if (holdRecoveryUpdates && typeof message === 'string' && JSON.parse(message).type === 'recovery_status') return;
      route.send(message);
    });
  });
  // Successful exits refresh inventory as well as sending WebSocket status.
  // Keep this viewer's recovery metadata stale across both delivery paths.
  await page.route(url => url.pathname === '/api/sessions', async route => {
    if (!holdRecoveryUpdates || route.request().method() !== 'GET') return route.continue();
    const response = await route.fetch();
    const sessions = await response.json();
    await route.fulfill({ response, json: sessions.map((value: { id: string }) =>
      value.id === session.id ? { ...value, recovery: undefined } : value) });
  });
  try {
    await page.goto('/');
    // A minimized terminal stays mounted offscreen to preserve its scrollback.
    const tile = page.getByTestId(`tile-cell-${session.id}`).filter({ visible: true });
    await expect(tile.locator('.xterm-screen')).toBeVisible();
    await expect.poll(async () => (await recovery()).shell_ready).toBe(true);
    const originalPid = panePid();
    const code = `require('node:fs').appendFileSync(${JSON.stringify(executions)}, 'execution\\n'); console.log(${JSON.stringify(marker)}); setInterval(() => {}, 1000)`;
    const quote = (value: string) => "'" + value.replaceAll("'", "'\\''") + "'";
    const command = [process.execPath, '-e', code].map(quote).join(' ');
    await tile.locator('.xterm-helper-textarea').focus();
    await page.keyboard.type(command);
    await page.keyboard.press('Enter');
    await expect.poll(count).toBe(1);
    await expect.poll(async () => (await recovery()).state?.activity?.command ?? '').toContain(marker);

    // Client replacement must retain the original process and running job.
    expect((await request.post(`/api/sessions/${session.id}/reconnect`, { data: { onlyIfInactive: true } })).ok()).toBe(true);
    expect(panePid()).toBe(originalPid);
    expect((await request.post(`/api/sessions/${session.id}/reconnect`, { data: {} })).ok()).toBe(true);
    await expect.poll(panePid).toBe(originalPid);
    await expect.poll(async () => (await recovery()).state?.disposition).toBe('reattached');
    expect(count()).toBe(1);

    // Destroy only this test's provider. Reconnect must wait for a choice.
    execFileSync('tmux', ['kill-session', '-t', target]);
    await expect.poll(async () => (await (await request.get(`/api/sessions/${session.id}`)).json()).state).toBe('disconnected');
    expect((await request.post(`/api/sessions/${session.id}/reconnect`, { data: {} })).ok()).toBe(true);
    await expect.poll(async () => (await recovery()).waiting).toBe(true);
    await expect.poll(async () => (await recovery()).history).toContain(marker);
    expect(count()).toBe(1);
    const replacementPid = panePid();
    expect(replacementPid).not.toBe(originalPid);

    const waitingInstance = (await recovery()).instance;
    const expectMinimized = async () => {
      await expect(tile).toHaveCount(0);
      await expect.poll(async () => (await (await request.get(`/api/sessions/${session.id}`)).json()).minimized).toBe(true);
    };
    const reopenFromNavigator = async (expectHidden = true) => {
      await page.getByRole('button', { name: 'Go to session', exact: true }).click();
      if (expectHidden) await expect(tile).toHaveCount(0);
      await page.getByTestId(`session-option-${session.id}`).click();
      await expect(tile).toBeVisible();
    };

    const hideWindow = async (reviewLocalStop: boolean) => {
      await tile.getByRole('button', { name: 'Close window', exact: true }).click();
      if (reviewLocalStop) {
        await page.getByRole('button', { name: 'Hide and keep running', exact: true }).click();
      }
      await expectMinimized();
    };

    // A stale viewer must preserve waiting recovery work on both API and UI paths.
    const blocked = await request.delete(`/api/sessions/${session.id}?preserve_recovery=true`);
    expect(blocked.status()).toBe(409);
    expect((await blocked.json()).code).toBe('session-recovery-waiting');
    // tmux reports a successful client exit when its provider disappears.
    // Reopen the automatically closed window before testing an explicit Close.
    await expectMinimized();
    await reopenFromNavigator();
    await hideWindow(process.platform === 'linux');

    // A fresh view can hide the same waiting session without disturbing recovery.
    holdRecoveryUpdates = false;
    await page.reload();
    await reopenFromNavigator();
    await expect(tile.getByRole('img', { name: 'Waiting for recovery', exact: true })).toBeVisible();
    await hideWindow(false);
    await page.reload();
    await reopenFromNavigator();
    expect(panePid()).toBe(replacementPid);
    expect(await recovery()).toMatchObject({ waiting: true, instance: waitingInstance });
    expect(count()).toBe(1);

    const preview = await recovery();
    const action = {
      id: randomUUID(), kind: 'replay', instance: preview.instance, host_revision: preview.host_revision,
      revision: preview.state.revision, confirm: true,
    };
    const unconfirmed = await request.post(`/api/session-recovery/${session.id}`, { data: { ...action, confirm: false } });
    expect(unconfirmed.ok()).toBe(false);
    expect(count()).toBe(1);
    const response = await request.post(`/api/session-recovery/${session.id}`, { data: action });
    expect(response.ok(), await response.text()).toBe(true);
    await expect.poll(count).toBe(2);
    await expect(tile.getByRole('img', { name: 'Terminal connection: connected', exact: true })).toBeVisible();
    // Repeating the exact request is a receipt lookup, not another execution.
    expect((await request.post(`/api/session-recovery/${session.id}`, { data: action })).ok()).toBe(true);
    expect((await request.post(`/api/sessions/${session.id}/reconnect`, { data: {} })).ok()).toBe(true);
    await expect.poll(panePid).toBe(replacementPid);
    expect(count()).toBe(2);

    execFileSync('tmux', ['kill-session', '-t', target]);
    // A viewer can reattach before the click, or Recover can reattach it.
    await expect.poll(async () => {
      const view = await recovery();
      return view.waiting || !view.live;
    }).toBe(true);
    const summary = await (await request.get(`/api/session-recovery/${session.id}?view=summary`)).json();
    expect(summary.history).toBe('');
    const replies: number[] = [];
    await page.route(url => url.pathname === `/api/session-recovery/${session.id}`, async route => {
      if (route.request().method() !== 'POST') return route.continue();
      if (replies.length === 0) {
        // Saving the existing setting changes only the broker revision between
        // the button's summary read and its first action.
        expect((await request.patch(`/api/session-recovery/${session.id}`, { data: { auto_resume: false } })).ok()).toBe(true);
      }
      const response = await route.fetch();
      replies.push(response.status());
      await route.fulfill({ response });
    });
    await page.reload();
    await reopenFromNavigator(false);
    await tile.getByRole('button', { name: 'Recover work', exact: true }).click();
    await expect(tile.getByText('Opening a shell in the terminal.')).toBeVisible();
    expect(replies).toEqual([409, 200]);
    await expect(page.getByRole('dialog', { name: 'Recover work', exact: true })).toHaveCount(0);
    await expect.poll(async () => (await recovery()).shell_ready).toBe(true);
    expect(count()).toBe(2);
  } catch (error) {
    // Preserve the first failure. Observe before teardown, without retrying
    // the test or allowing any additional startup wait.
    try {
      const tmux = (...args: string[]) => execFileSync('tmux', args, { encoding: 'utf8', timeout: 1000 }).trim();
      observations.push({ kind: 'failed provider', pane: tmux('display-message', '-p', '-t', target, '#{pane_pid}|#{pane_current_command}|#{pane_dead}') });
      const cache = tmux('show-environment', '-t', target, 'WEBMUX_RECOVERY_CACHE_HOME').replace(/^WEBMUX_RECOVERY_CACHE_HOME=/, '');
      if (path.isAbsolute(cache)) {
        const state = JSON.parse(readFileSync(path.join(cache, 'webmux/recovery', session.id, 'state.json'), 'utf8'));
        const event = (value: { kind?: string; mode?: string; ready?: boolean; platform?: string } | undefined) => value && ({ kind: value.kind, mode: value.mode, ready: value.ready, platform: value.platform });
        // Never attach keys, tokens, command text, argv or native state paths.
        observations.push({ kind: 'failed host state', revision: state.revision, recording: state.recording,
          control: event(state.control), provider: event(state.provider), shell: event(state.shell), complete: event(state.complete) });
      }
      await recovery();
    } catch { observations.push({ kind: 'failure snapshot unavailable' }); }
    throw error;
  } finally {
    const observationFile = info.outputPath('recovery-observations.json');
    mkdirSync(path.dirname(observationFile), { recursive: true });
    writeFileSync(observationFile, JSON.stringify(observations, null, 2), { mode: 0o600 });
    await info.attach('recovery-observations', { path: observationFile, contentType: 'application/json' });
    await request.delete(`/api/sessions/${session.id}`).catch(() => {});
    try { execFileSync('tmux', ['kill-session', '-t', target], { stdio: 'ignore' }); } catch { /* owned provider already stopped */ }
    await request.put('/api/config', { data: { app: { session_logging: { enabled: previous } } } }).catch(() => {});
  }
});
