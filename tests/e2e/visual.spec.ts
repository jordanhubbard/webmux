import { test, expect } from '@playwright/test';
import { capture, captureBoth } from './visual-capture';
import path from 'node:path';
import { randomBytes } from 'node:crypto';
import { startVisualVnc } from './visual-vnc-fixture.mts';
import { startVisualRdp } from './visual-rdp-fixture.mts';

test.skip(process.env.WEBMUX_VISUAL_PARITY !== '1', 'Run through test:visual to create the Go repeatability baseline first');
test.use({ viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1, locale: 'en-US', timezoneId: 'UTC', colorScheme: 'dark', contextOptions: { reducedMotion: 'reduce' } });

test('workspace and dialogs render identically across Go runs', async ({ page }, info) => {
  test.skip(process.env.WEBMUX_E2E_AUTH === 'local', 'Trusted workspace uses the no-auth fixture');
  await page.goto('/');
  const add = page.getByTestId('add-cell-0-0').first();
  await expect(add).toBeVisible();
  await capture(page, info, 'workspace.png');
  await add.click();
  await expect(page.getByRole('dialog', { name: 'Connect to Host' })).toBeVisible();
  await capture(page, info, 'terminal-dialog.png');
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await expect(page.getByRole('dialog', { name: 'Settings' }).getByLabel('Application name')).toBeVisible();
  await capture(page, info, 'settings.png');
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Desktops', exact: true }).click();
  await capture(page, info, 'desktops.png');
  for (const protocol of ['VNC', 'RDP']) {
    await page.getByTestId('add-cell-0-0').filter({ visible: true }).click();
    await page.getByRole('dialog', { name: 'Add Graphics Session' }).getByRole('button', { name: new RegExp(protocol) }).click();
    await expect(page.getByRole('dialog', { name: `Connect to ${protocol} Desktop` })).toBeVisible();
    await capture(page, info, `${protocol.toLowerCase()}-dialog.png`);
    await page.setViewportSize({ width: 375, height: 667 });
    await capture(page, info, `${protocol.toLowerCase()}-dialog-narrow.png`);
    await page.keyboard.press('Escape');
    await page.setViewportSize({ width: 1280, height: 800 });
  }
});

test('setup and sign-in render identically across Go runs', async ({ page }, info) => {
  test.skip(process.env.WEBMUX_E2E_AUTH !== 'local', 'Authentication uses an isolated local-auth fixture');
  const password = randomBytes(12).toString('hex');
  const incorrect = randomBytes(12).toString('hex');
  await page.goto('/');
  await expect(page.getByText('First-time setup', { exact: true })).toBeVisible();
  await captureBoth(page, info, 'auth-setup');
  await page.getByLabel('Username', { exact: true }).fill('visual-owner');
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByLabel('Confirm Password', { exact: true }).fill(incorrect);
  await page.getByRole('button', { name: 'Create Account', exact: true }).click();
  await expect(page.getByText('Passwords do not match', { exact: true })).toBeVisible();
  await captureBoth(page, info, 'auth-setup-error');
  await page.getByLabel('Confirm Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Create Account', exact: true }).click();
  await expect(page.getByTestId('add-cell-0-0').first()).toBeVisible();
  await page.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('button', { name: 'Sign out', exact: true }).click();
  await expect(page.getByText('Sign in to your session', { exact: true })).toBeVisible();
  await expect(page.getByLabel('Confirm Password', { exact: true })).toHaveCount(0);
  await captureBoth(page, info, 'auth-sign-in');
  await page.getByLabel('Username', { exact: true }).fill('visual-owner');
  await page.getByLabel('Password', { exact: true }).fill(incorrect);
  await page.getByRole('button', { name: 'Sign In', exact: true }).click();
  await expect(page.getByText('Invalid credentials', { exact: true })).toBeVisible();
  await captureBoth(page, info, 'auth-sign-in-error');
  await page.getByLabel('Password', { exact: true }).fill(password);
  await page.getByRole('button', { name: 'Sign In', exact: true }).click();
  await expect(page.getByTestId('add-cell-0-0').first()).toBeVisible();
  await page.reload();
  await expect(page.getByTestId('add-cell-0-0').first()).toBeVisible();
  await page.getByRole('button', { name: 'More', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible();
});

// Open the fixture at each viewport size for reproducible screenshot baselines.
for (const { width, height, suffix } of [
  { width: 1280, height: 800, suffix: '' },
  { width: 375, height: 667, suffix: '-narrow' },
]) {
  test(`active terminal, search and reconnect render identically across Go runs (${width}px)`, async ({ page, request }, info) => {
    test.skip(process.env.WEBMUX_E2E_AUTH === 'local', 'Terminal rendering uses the trusted fixture');
    await page.setViewportSize({ width, height });
    const fixture = path.resolve(__dirname, 'visual-terminal-fixture.mts');
    const response = await request.post('/api/sessions', { data: {
      hostname: 'localhost', username: 'visual-test', transport: 'exec',
      exec_command: `"${process.execPath}" "${fixture}"`,
    } });
    expect(response.ok()).toBe(true);
    const session: { id: string } = await response.json();
    const errors: string[] = [];
    page.on('pageerror', error => errors.push(error.message));
    try {
      await page.goto('/');
      const tile = page.getByTestId(`tile-cell-${session.id}`).filter({ visible: true });
      const rows = tile.locator('.xterm-rows');
      const input = tile.locator('.xterm-helper-textarea');
      if (suffix) {
        // A tiled pane is wider than the narrow viewport. Focusing its search
        // field can pan the workspace and clip highlights at the left edge.
        await tile.getByRole('button', { name: 'Zoom pane', exact: true }).click();
        await expect(tile.getByRole('button', { name: 'Restore pane size', exact: true })).toBeVisible();
      }
      await expect(rows).toContainText('fixture ready');
      await input.focus();
      await page.keyboard.type('hello');
      await page.keyboard.press('Enter');
      await expect(rows).toContainText('input: hello');
      // The overview reflects connection state in the tiled layout.
      const overview = page.getByTitle('Workspace overview — click or drag to jump').locator('rect').first();
      if (!suffix) await expect(overview).toHaveAttribute('fill', '#4aaa6a');
      await capture(page, info, `terminal-active${suffix}.png`);
      await tile.getByRole('button', { name: 'Search terminal', exact: true }).click();
      const search = tile.getByRole('textbox', { name: 'Search terminal scrollback' });
      const canvas = tile.locator('.ghostty-screen canvas');
      await expect(search).toBeFocused();
      await search.fill('needle');
      await expect(tile.getByText('1/2', { exact: true })).toBeVisible();
      await expect(canvas).toHaveAttribute('data-rendered-search-matches', '2');
      await expect(canvas).toBeInViewport({ ratio: 1 });
      await capture(page, info, `terminal-search${suffix}.png`);
      await search.press('Escape');
      await expect(canvas).toHaveAttribute('data-rendered-search-matches', '0');
      await input.focus();
      // Failed exits remain visible for inspection and reconnect.
      await page.keyboard.type('fail');
      await page.keyboard.press('Enter');
      const reconnect = tile.getByRole('button', { name: 'Reconnect', exact: true }).last();
      await expect(reconnect).toBeVisible();
      if (!suffix) await expect(overview).toHaveAttribute('fill', '#555');
      await capture(page, info, `terminal-disconnected${suffix}.png`);
      await reconnect.click();
      await expect(tile.getByRole('button', { name: 'Reconnect', exact: true })).toHaveCount(0);
      await expect(rows).toContainText('fixture ready');
      await expect(rows).not.toContainText('fixture stopped');
      if (!suffix) {
        const surface = tile.locator('.ghostty-screen');
        const wideColumns = Number(await surface.getAttribute('data-terminal-columns'));
        await tile.getByRole('button', { name: 'Search terminal', exact: true }).click();
        await search.fill('needle');
        await expect(canvas).toHaveAttribute('data-rendered-search-matches', '2');

        // Keep enough rows for fixture output when the narrow layout takes more vertical space.
        await page.setViewportSize({ width: 375, height: 1000 });
        await expect.poll(async () => Number(await surface.getAttribute('data-terminal-columns'))).toBeLessThan(wideColumns);
        await expect(rows).toContainText('needle second');
        await expect(search).toHaveValue('needle');
        await expect(tile.getByText('1/2', { exact: true })).toBeVisible();
        await expect(canvas).toHaveAttribute('data-rendered-search-matches', /^[12]$/);

        // Deliver the redraw through the PTY after the reflow has already painted.
        await input.focus();
        await page.keyboard.type('redraw');
        await page.keyboard.press('Enter');
        await expect(rows).toContainText('new needle');
        await expect(search).toHaveValue('needle');
        await expect(tile.getByText('1/1', { exact: true })).toBeVisible();
        await expect(canvas).toHaveAttribute('data-rendered-search-matches', '1');
        await page.setViewportSize({ width, height });
        await expect.poll(async () => Number(await surface.getAttribute('data-terminal-columns'))).toBe(wideColumns);
      }
      // A subsequent successful exit closes the window and survives reload,
      // while retaining its registration for inspection through Sessions.
      await input.focus();
      await page.keyboard.type('exit');
      await page.keyboard.press('Enter');
      await expect(tile).toHaveCount(0);
      const saved = await request.get('/api/sessions');
      expect(saved.ok()).toBe(true);
      expect((await saved.json()).find((value: { id: string }) => value.id === session.id))
        .toMatchObject({ state: 'disconnected', minimized: true });
      await page.reload();
      await page.getByRole('button', { name: 'Go to session', exact: true }).click();
      await expect(page.getByTestId(`session-option-${session.id}`)).toContainText('minimized');
      await expect(tile).toHaveCount(0);
      expect(errors).toEqual([]);
    } finally {
      expect((await request.delete(`/api/sessions/${session.id}`)).ok()).toBe(true);
    }
  });
}

test('active VNC pixels and input render identically across Go runs', async ({ page, request }, info) => {
  test.skip(process.env.WEBMUX_E2E_AUTH === 'local', 'Desktop uses the trusted fixture');
  const desktop = await startVisualVnc();
  let id: string | undefined;
  try {
    const response = await request.post('/api/vnc/sessions', { data: { hostname: '127.0.0.1', vnc_port: desktop.port } });
    expect(response.ok()).toBe(true);
    id = (await response.json() as { id: string }).id;
    await page.goto('/');
    await page.getByRole('button', { name: 'Desktops', exact: true }).click();
    const canvas = page.locator('canvas').filter({ visible: true }).first();
    await expect.poll(() => canvas.evaluate(node => {
      const pixel = (node as HTMLCanvasElement).getContext('2d')?.getImageData(0, 0, 1, 1).data;
      return pixel ? Array.from(pixel) : [];
    })).toEqual([48, 80, 112, 255]);
    await captureBoth(page, info, 'vnc-active');
    // The thumbnail itself disables pointer events; double-click its body.
    await canvas.locator('..').locator('..').locator('..').dblclick({ position: { x: 100, y: 100 } });
    await expect(page.getByTitle('Back to grid', { exact: true })).toBeVisible();
    const fullscreen = page.locator('canvas').filter({ visible: true }).first();
    await expect.poll(() => fullscreen.evaluate(node => (node as HTMLCanvasElement).width)).toBe(320);
    await fullscreen.click({ position: { x: 20, y: 20 } });
    await page.keyboard.press('a');
    await expect.poll(() => desktop.keys.includes(97)).toBe(true);
    await expect.poll(() => desktop.pointers.some(mask => (mask & 1) !== 0)).toBe(true);
    await page.mouse.move(0, 0);
    await captureBoth(page, info, 'vnc-fullscreen');
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(page.url()).origin });
    const clipboard = 'WebMux clipboard\nsecond line';
    // Clipboard API writeText uses platform line endings on Windows. Keep the
    // wire assertion exact: the app must forward the browser's complete payload.
    const expectedClipboard = process.platform === 'win32' ? clipboard.replaceAll('\n', '\r\n') : clipboard;
    await page.evaluate(text => navigator.clipboard.writeText(text), clipboard);
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(expectedClipboard);
    await page.getByTitle('VNC Options', { exact: true }).click();
    await page.getByRole('button', { name: 'Clipboard', exact: true }).click();
    await page.getByRole('button', { name: 'Read clipboard', exact: true }).click();
    await expect(page.getByRole('status')).toContainText('Clipboard loaded');
    await page.getByRole('button', { name: 'Send text', exact: true }).click();
    await expect.poll(() => desktop.clipboard).toContain(expectedClipboard);
    expect(desktop.errors).toEqual([]);
  } finally {
    try {
      if (id) expect((await request.delete(`/api/vnc/sessions/${id}`)).ok()).toBe(true);
    } finally {
      await desktop.close();
    }
  }
});

test('active RDP pixels and input render identically across Go runs', async ({ page, request }, info) => {
  test.skip(process.env.WEBMUX_E2E_AUTH === 'local', 'Desktop uses the trusted fixture');
  page.setDefaultTimeout(5000);
  const desktop = await startVisualRdp();
  let id: string | undefined;
  try {
    const response = await request.post('/api/rdp/sessions', { data: {
      hostname: '127.0.0.1', rdp_port: 3389, rdp_username: 'visual-user',
    } });
    expect(response.ok()).toBe(true);
    id = (await response.json() as { id: string }).id;
    await page.goto('/');
    await page.getByRole('button', { name: 'Desktops', exact: true }).click();
    const canvas = page.locator('canvas[width="640"]').filter({ visible: true }).first();
    const pixel = () => canvas.evaluate(node => Array.from((node as HTMLCanvasElement).getContext('2d')!.getImageData(0, 0, 1, 1).data));
    await expect.poll(pixel).toEqual([48, 80, 112, 255]);
    await captureBoth(page, info, 'rdp-active');
    // Click the tile's body, outside the scaled display's disabled pointer events.
    await canvas.locator('xpath=ancestor::div[@data-1p-ignore]/..').dblclick({ position: { x: 100, y: 100 }, timeout: 5000 });
    await expect(page.getByTitle('Back to grid', { exact: true })).toBeVisible();
    const viewer = page.locator('div[data-1p-ignore][tabindex="0"]');
    const fullscreen = viewer.locator('canvas[width="640"]');
    await expect.poll(() => fullscreen.evaluate(node => Array.from((node as HTMLCanvasElement).getContext('2d')!.getImageData(0, 0, 1, 1).data))).toEqual([48, 80, 112, 255]);
    // Assert composited screen pixels too: a painted canvas can sit behind an
    // opaque background and still pass getImageData() and baseline comparisons.
    await expect.poll(async () => {
      const bounds = await viewer.boundingBox();
      if (!bounds) return [];
      const screen = await page.screenshot({ clip: { x: bounds.x + 10, y: bounds.y + 10, width: 1, height: 1 } });
      return page.evaluate(async encoded => {
        const image = new Image(); image.src = `data:image/png;base64,${encoded}`; await image.decode();
        const canvas = document.createElement('canvas'); canvas.width = canvas.height = 1;
        const context = canvas.getContext('2d')!; context.drawImage(image, 0, 0);
        return Array.from(context.getImageData(0, 0, 1, 1).data);
      }, screen.toString('base64'));
    }).toEqual([48, 80, 112, 255]);
    await viewer.click({ position: { x: 20, y: 20 } });
    await page.keyboard.press('a');
    await expect.poll(() => desktop.keys.some(args => args[0] === '97' && args[1] === '1')).toBe(true);
    await expect.poll(() => desktop.pointers.some(args => (Number(args[2]) & 1) !== 0)).toBe(true);
    await page.mouse.move(0, 0);
    await captureBoth(page, info, 'rdp-fullscreen');
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(page.url()).origin });
    // Exceed a Guacamole blob's size and retain multi-byte characters across
    // clipboard chunks, including newlines used by the application's paste UI.
    const clipboard = `WebMux clipboard\n${'é😀'.repeat(3000)}\nlast line`;
    // Clipboard API writeText uses platform line endings on Windows. Keep the
    // wire assertion exact: the app must forward the browser's complete payload.
    const expectedClipboard = process.platform === 'win32' ? clipboard.replaceAll('\n', '\r\n') : clipboard;
    await page.evaluate(text => navigator.clipboard.writeText(text), clipboard);
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(expectedClipboard);
    await page.getByTitle('RDP Options', { exact: true }).click();
    await page.getByRole('button', { name: 'Clipboard', exact: true }).click();
    await page.getByRole('button', { name: 'Read clipboard', exact: true }).click();
    await expect(page.getByRole('status')).toContainText('Clipboard loaded');
    await page.getByRole('button', { name: 'Send text', exact: true }).click();
    await expect.poll(() => desktop.clipboard.includes(expectedClipboard)).toBe(true);
    expect(desktop.clipboardChunks[0]).toBeGreaterThan(1);
    expect(desktop.errors).toEqual([]);
  } finally {
    try { if (id) expect((await request.delete(`/api/rdp/sessions/${id}`)).ok()).toBe(true); }
    finally { await desktop.close(); }
  }
});


test('selected desktop owns wheel input and Shift pans the graphics grid without remote input', async ({ page, request }) => {
  test.skip(process.env.WEBMUX_E2E_AUTH === 'local', 'Desktop uses the trusted fixture');
  await page.setViewportSize({ width: 1000, height: 600 });
  const vnc = await startVisualVnc();
  const rdp = await startVisualRdp();
  let vncId: string | undefined; let rdpId: string | undefined;
  const wheelCount = () => [vnc.pointers.filter(mask => (mask & 120) !== 0).length, rdp.pointers.filter(args => (Number(args[2]) & 24) !== 0).length];
  try {
    const a = await request.post('/api/vnc/sessions', { data: { hostname: '127.0.0.1', vnc_port: vnc.port, row: 0, col: 0 } });
    expect(a.ok()).toBe(true); vncId = (await a.json()).id;
    const b = await request.post('/api/rdp/sessions', { data: { hostname: '127.0.0.1', rdp_port: 3389, rdp_username: 'visual-user', row: 2, col: 3 } });
    expect(b.ok()).toBe(true); rdpId = (await b.json()).id;
    await page.goto('/');
    await page.getByRole('button', { name: 'Desktops', exact: true }).click();
    const grid = page.getByTestId('graphics-scroll');
    const first = page.locator(`[data-desktop-session="${vncId}"]`);
    const second = page.locator(`[data-desktop-session="${rdpId}"]`);
    await expect(first.locator('canvas')).toBeAttached();
    await expect(second.locator('canvas[width="640"]')).toBeAttached();
    await expect(first).toHaveAttribute('data-selected', 'true');
    await expect.poll(() => first.locator('canvas').evaluate(node => Array.from((node as HTMLCanvasElement).getContext('2d')!.getImageData(0, 0, 1, 1).data))).toEqual([48, 80, 112, 255]);
    await expect.poll(() => second.locator('canvas[width="640"]').evaluate(node => Array.from((node as HTMLCanvasElement).getContext('2d')!.getImageData(0, 0, 1, 1).data))).toEqual([48, 80, 112, 255]);
    const position = () => grid.evaluate(node => [node.scrollLeft, node.scrollTop]);
    const hoverEmptyCell = async () => {
      const rect = (await grid.boundingBox())!;
      await page.mouse.move(rect.x + 500, rect.y + 100);
    };
    await hoverEmptyCell();
    const initial = await position(); const before = wheelCount();
    await page.mouse.wheel(0, 120);
    await expect.poll(() => wheelCount()[0]).toBeGreaterThan(before[0]);
    expect(wheelCount()[1]).toBe(before[1]); expect(await position()).toEqual(initial);
    // Select the remote desktop's chrome without enabling thumbnail clicks.
    await second.locator('span').filter({ hasText: '127.0.0.1' }).first().click();
    await expect(second).toHaveAttribute('data-selected', 'true');
    await grid.evaluate(node => { node.scrollLeft = 0; node.scrollTop = 0; });
    await hoverEmptyCell(); const next = wheelCount();
    await page.mouse.wheel(0, -120);
    await expect.poll(() => wheelCount()[1]).toBeGreaterThan(next[1]);
    expect(wheelCount()[0]).toBe(next[0]); expect(await position()).toEqual([0, 0]);
    const beforeShift = wheelCount();
    await page.keyboard.down('Shift');
    try { await page.mouse.wheel(100, 100); } finally { await page.keyboard.up('Shift'); }
    await expect.poll(async () => (await position()).every(value => value > 0)).toBe(true);
    await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
    expect(wheelCount()).toEqual(beforeShift);
    expect(vnc.keys).toEqual([]); expect(rdp.keys).toEqual([]);
    expect(vnc.errors).toEqual([]); expect(rdp.errors).toEqual([]);
  } finally {
    if (vncId) expect((await request.delete(`/api/vnc/sessions/${vncId}`)).ok()).toBe(true);
    if (rdpId) expect((await request.delete(`/api/rdp/sessions/${rdpId}`)).ok()).toBe(true);
    await vnc.close(); await rdp.close();
  }
});
