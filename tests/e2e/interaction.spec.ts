import { test, expect } from '@playwright/test';
import path from 'node:path';

test('a disconnected saved window cannot cover a focused live terminal in the same cell', async ({ page, request }) => {
  const response = await request.post('/api/sessions', { data: {
    hostname: 'localhost', username: 'collision-test', transport: 'exec', row: 0, col: 0,
    exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'terminal-fixture.mts')}"`,
  } });
  expect(response.ok()).toBe(true);
  const live = await response.json();
  const legacyID = '22222222-2222-4222-8222-222222222222';
  let legacyReconnects = 0;
  let output = '';
  await page.addInitScript(id => sessionStorage.setItem('webmux-focused-session', id), live.id);
  await page.route('**/api/sessions', async route => {
    if (route.request().method() !== 'GET') { await route.continue(); return; }
    const result = await route.fetch();
    const sessions = await result.json();
    await route.fulfill({ json: [
      { ...live, id: legacyID, state: 'disconnected', external_attachment: true, title: 'Legacy dashboard', exec_argv: ['unsupported-dashboard-fixture'] },
      ...sessions,
    ] });
  });
  await page.route(`**/api/session-external-attachments/${legacyID}`, async route => {
    legacyReconnects++;
    await route.fulfill({ status: 409, json: { error: 'The legacy destination has not been verified' } });
  });
  page.on('websocket', socket => {
    if (!socket.url().includes(`/api/term/${live.id}`)) return;
    socket.on('framereceived', event => {
      const msg = JSON.parse(String(event.payload));
      if (msg.type === 'output') output += msg.data;
    });
  });
  try {
    await page.goto('/');
    await expect.poll(() => output).toContain('READY');
    const tile = page.getByTestId(`tile-cell-${live.id}`);
    await expect(page.getByTestId(`tile-cell-${legacyID}`).getByRole('button', { name: 'Reconnect', exact: true })).toBeVisible();
    const body = await tile.locator('[data-terminal-session]').boundingBox();
    expect(body).not.toBeNull();
    const point = { x: body!.x + body!.width / 2, y: body!.y + body!.height / 2 };
    expect(await page.evaluate(({ id, x, y }) => document.elementFromPoint(x, y)?.closest('[data-testid^="tile-cell-"]')?.getAttribute('data-testid') === `tile-cell-${id}`, { id: live.id, ...point })).toBe(true);
    await page.mouse.click(point.x, point.y);
    output = '';
    await page.keyboard.type('x');
    await expect.poll(() => output).toContain('KEY:78;');
    expect(legacyReconnects).toBe(0);
  } finally {
    await request.delete(`/api/sessions/${live.id}`);
  }
});

test('a disconnected viewer reconnects without restarting its connected provider', async ({ page, request }) => {
  await page.addInitScript(() => {
    const sockets: WebSocket[] = [];
    Object.assign(window, { testTerminalSockets: sockets });
    const NativeWebSocket = window.WebSocket;
    window.WebSocket = class extends NativeWebSocket {
      constructor(url: string | URL, protocols?: string | string[]) {
        super(url, protocols);
        sockets.push(this);
      }
    };
  });
  const response = await request.post('/api/sessions', { data: {
    hostname: 'localhost', username: 'viewer-test', transport: 'exec', row: 0, col: 0,
    exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'viewer-reconnect-fixture.mts')}"`,
  } });
  expect(response.ok()).toBe(true);
  const session = await response.json();
  let reconnectCalls = 0;
  let output = '';
  page.on('request', req => { if (req.method() === 'POST' && req.url().endsWith(`/sessions/${session.id}/reconnect`)) reconnectCalls++; });
  page.on('websocket', socket => {
    if (!socket.url().includes(`/api/term/${session.id}`)) return;
    socket.on('framereceived', event => {
      const msg = JSON.parse(String(event.payload));
      if (msg.type === 'output') output += msg.data;
    });
  });
  try {
    await page.goto('/');
    const tile = page.getByTestId(`tile-cell-${session.id}`);
    await expect.poll(() => output).toContain(';READY');
    const pid = output.match(/VIEWER_PID=(\d+);READY/)?.[1];
    expect(pid).toBeTruthy();
    await page.evaluate(id => {
      const sockets = (window as unknown as { testTerminalSockets: WebSocket[] }).testTerminalSockets;
      const socket = sockets.find(socket => socket.url.includes(`/api/term/${id}`) && socket.readyState === WebSocket.OPEN);
      if (!socket) throw new Error('No connected terminal viewer');
      socket.close(1000, 'Controlled viewer disconnect');
    }, session.id);
    const reconnect = tile.getByRole('button', { name: 'Reconnect viewer', exact: true });
    await expect(reconnect).toBeVisible();
    await expect(tile.getByRole('status').filter({ hasText: 'terminal provider still reports connected' })).toBeVisible();
    const before = await (await request.get('/api/sessions')).json();
    expect(before.find((s: { id: string }) => s.id === session.id).state).toBe('connected');
    output = '';
    await reconnect.click();
    await expect.poll(() => output).toContain(';READY');
    await expect(reconnect).toHaveCount(0);
    await tile.locator('.xterm-helper-textarea').focus();
    output = '';
    await page.keyboard.type('v');
    await expect.poll(() => output).toContain(`VIEWER_PID=${pid};LIVE`);
    expect(reconnectCalls).toBe(0);
  } finally {
    await request.delete(`/api/sessions/${session.id}`);
  }
});

test('Equalize balances tiled split panes and retains the layout after reload', async ({ page, request }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  const ids: string[] = [];
  try {
    for (const [row, col] of [[0, 1], [2, 0], [3, 1]]) {
      const response = await request.post('/api/sessions', { data: {
        hostname: 'localhost', username: 'pack-test', transport: 'exec', row, col,
        exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'terminal-fixture.mts')}"`,
      } });
      expect(response.ok()).toBe(true);
      ids.push((await response.json()).id);
    }
    await page.goto('/');
    const equalize = page.getByRole('toolbar', { name: 'Terminal layout' }).getByRole('button', { name: 'Equalize', exact: true });
    await page.getByTestId('workspace-scroll').evaluate(el => { el.scrollTop = el.scrollHeight; });
    await expect(equalize).toBeInViewport();
    const divider = page.getByRole('separator').first();
    const dividerBox = (await divider.boundingBox())!;
    await page.mouse.move(dividerBox.x + dividerBox.width / 2, dividerBox.y + dividerBox.height / 2);
    await page.mouse.down();
    await page.mouse.move(dividerBox.x - 160, dividerBox.y + dividerBox.height / 2, { steps: 6 });
    await page.mouse.up();
    await equalize.click();
    await page.reload();
    await expect(equalize).toBeVisible();
    for (const id of ids) {
      const tile = page.getByTestId(`tile-cell-${id}`);
      await expect(tile).toBeVisible();
      await expect(tile.locator('.xterm-helper-textarea')).toBeAttached();
    }
  } finally {
    for (const id of ids) await request.delete(`/api/sessions/${id}`);
  }
});

test('connection dialog contains focus, dismisses with Escape, and restores its keyboard opener', async ({ page }) => {
  await page.goto('/');
  const add = page.getByTestId('add-cell-0-0').first();
  await expect(add).toBeVisible();
  await add.focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Connect to Host' });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Localhost', exact: true })).toBeFocused();

  // The workspace is inert. Native Tab navigation may visit browser chrome
  // (reported as document.body), but must never focus a background control.
  await page.getByRole('button', { name: 'More', exact: true }).evaluate(element => element.focus());
  expect(await dialog.evaluate(element => element.contains(document.activeElement))).toBe(true);
  for (let i = 0; i < 16; i++) {
    await page.keyboard.press(i < 8 ? 'Tab' : 'Shift+Tab');
    expect(await dialog.evaluate(element => element.contains(document.activeElement) || document.activeElement === document.body)).toBe(true);
  }
  await dialog.getByRole('button', { name: 'Close connect to host' }).focus();
  await page.keyboard.press('Escape');
  await expect(dialog).not.toBeVisible();
  await expect(add).toBeFocused();
});

test('clicking the backdrop dismisses a dialog without activating the workspace', async ({ page }) => {
  await page.goto('/');
  const settings = page.getByRole('button', { name: 'Settings', exact: true });
  await settings.click();
  const dialog = page.getByRole('dialog', { name: 'Settings' });
  await expect(dialog.getByLabel('Application name')).toBeVisible();
  await page.mouse.click(2, 2);
  await expect(dialog).not.toBeVisible();
  await expect(settings).toBeFocused();
});

test('Settings gear stays directly available in the toolbar on desktop and narrow screens', async ({ page }) => {
  await page.goto('/');
  for (const viewport of [{ width: 1280, height: 800 }, { width: 375, height: 667 }]) {
    await page.setViewportSize(viewport);
    for (const pane of ['Terminals', 'Desktops']) {
      await page.getByRole('button', { name: pane, exact: true }).click();
      const gear = page.locator('.webmux-topbar').getByRole('button', { name: 'Settings', exact: true });
      await expect(page.getByRole('button', { name: '+ New Terminal', exact: true })).toBeInViewport();
      await expect(gear).toBeInViewport();
      await gear.click();
      const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
      await expect(dialog.getByLabel('Application name')).toBeVisible();
      await expect(page.getByRole('dialog', { name: 'More', exact: true })).toHaveCount(0);
      await page.keyboard.press('Escape');
      await expect(gear).toBeFocused();
    }
  }
});

test('desktop picker and connection forms share keyboard dismissal and fit narrow screens', async ({ page }) => {
  await page.goto('/');
  await page.getByRole('button', { name: 'Desktops', exact: true }).click();
  await page.setViewportSize({ width: 375, height: 667 });
  for (const protocol of ['VNC', 'RDP']) {
    const add = page.getByTestId('add-cell-0-0').filter({ visible: true });
    await add.focus();
    await page.keyboard.press('Enter');
    const picker = page.getByRole('dialog', { name: 'Add Graphics Session' });
    await picker.getByRole('button', { name: new RegExp(protocol) }).click();
    const dialog = page.getByRole('dialog', { name: `Connect to ${protocol} Desktop` });
    await expect(dialog).toBeVisible();
    const bounds = await dialog.locator('.webmux-dialog-panel').boundingBox();
    expect(bounds).not.toBeNull();
    expect(bounds!.x).toBeGreaterThanOrEqual(0);
    expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(375);
    expect(bounds!.y + bounds!.height).toBeLessThanOrEqual(667);
    await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeInViewport();
    await page.keyboard.press('Escape');
    await expect(dialog).not.toBeVisible();
  }
});

test('terminal control keys reach a real PTY and search and logging use explicit controls', async ({ page, request }) => {
  // An isolated raw-mode process reports the bytes it actually receives from xterm.
  const fixture = path.resolve(__dirname, 'terminal-fixture.mts');
  const response = await request.post('/api/sessions', { data: {
    hostname: 'localhost', username: 'keyboard-test', transport: 'exec',
    exec_command: `"${process.execPath}" "${fixture}"`,
  } });
  expect(response.ok()).toBe(true);
  const session = await response.json();
  let output = '';
  const pageErrors: string[] = [];
  page.on('pageerror', error => pageErrors.push(error.message));
  page.on('websocket', socket => {
    if (!socket.url().includes(session.id)) return;
    socket.on('framereceived', frame => {
      const message = JSON.parse(frame.payload.toString());
      if (message.type === 'output') output += message.data;
    });
  });
  try {
    await page.goto('/');
    const tile = page.getByTestId(`tile-cell-${session.id}`);
    const input = tile.locator('.xterm-helper-textarea');
    await expect(input).toBeAttached();
    await expect.poll(() => output).toContain('READY');
    await input.focus();
    for (const [key, hex] of [['Control+f', '06'], ['Control+b', '02'], ['Control+l', '0c'], ['F3', '1b4f52']]) {
      output = '';
      await page.keyboard.press(key);
      await expect.poll(() => output).toContain(`KEY:${hex};`);
      await expect(input).toBeFocused();
      await expect(tile.getByRole('textbox', { name: 'Search terminal scrollback' })).not.toBeVisible();
      await expect(tile.getByRole('button', { name: 'Log session' })).toHaveAttribute('aria-pressed', 'false');
    }

    // xterm 5 does not encode all Ctrl+Shift chords. WebMux must still leave
    // them alone instead of switching panes or toggling transcript logging.
    for (const key of ['Control+Shift+L', 'Control+Shift+,', 'Control+Shift+.']) {
      await page.keyboard.press(key);
      await expect(input).toBeFocused();
      await expect(tile.getByRole('button', { name: 'Log session' })).toHaveAttribute('aria-pressed', 'false');
    }

    await page.getByRole('button', { name: 'Type to All', exact: true }).click();
    await tile.getByRole('button', { name: 'Search terminal', exact: true }).click();
    const search = tile.getByRole('textbox', { name: 'Search terminal scrollback' });
    await expect(search).toBeFocused();
    await search.fill('READY');
    await expect(tile.getByText('1/1', { exact: true })).toBeVisible();
    await search.press('Escape');
    await expect(input).toBeFocused();
    await page.getByRole('button', { name: 'Type to All: ON', exact: true }).click();
    const log = tile.getByRole('button', { name: 'Log session' });
    await log.click();
    await expect(log).toHaveAttribute('aria-pressed', 'true');
    await log.click();
    await expect(log).toHaveAttribute('aria-pressed', 'false');
    expect(pageErrors).toEqual([]);
  } finally {
    const deleted = await request.delete(`/api/sessions/${session.id}`);
    expect(deleted.ok()).toBe(true);
  }
});
