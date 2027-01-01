import { disposeFixtureTerminal } from './terminal-lifecycle.mts';
import { writeFileSync } from 'node:fs';
import { test, expect, type Page } from '@playwright/test';
import path from 'node:path';
import { spawnSync } from 'node:child_process';

for (const renderer of ['ghostty', 'snapshot'] as const) {
for (const transport of ['exec', 'local'] as const) {
test(`${renderer}/${transport}: different browser sizes share one terminal grid and retain workspace interactions`, async ({ page, browser, request }) => {
  test.setTimeout(60_000);
  test.skip(transport === 'local' && process.platform === 'win32', 'Local tmux terminals require Unix');
  const fixture = path.resolve(__dirname, 'shared-size-terminal-fixture.mts');
  const created = await request.post('/api/sessions', { data: {
    transport,
    ...(transport === 'exec'
      ? { hostname: 'localhost', username: 'shared-size-test', exec_command: `"${process.execPath}" "${fixture}"` }
      : { cols: 80, rows: 24 }),
  } });
  expect(created.ok(), await created.text()).toBe(true);
  const { id } = await created.json() as { id: string };
  const context = await browser.newContext({ viewport: { width: 1050, height: 720 } });
  const other = await context.newPage();
  const resizeTrace: unknown[] = [];
  const requestedSizes = new Map<Page, { cols: number; rows: number }>();
  for (const viewer of [page, other]) {
    viewer.on('websocket', socket => socket.on('framesent', frame => {
      const message = JSON.parse(frame.payload.toString()) as { type: string; cols: number; rows: number };
      if (message.type === 'resize') requestedSizes.set(viewer, message);
      if (message.type === 'resize' || message.type === 'focus') resizeTrace.push({ viewer: viewer === page ? 'large' : 'small', ...message });
    }));
    if (renderer === 'snapshot') {
      await viewer.routeWebSocket(new RegExp(`/api/term/${id}`), socket => {
        if (new URL(socket.url()).searchParams.get('snapshot_profile')) {
          socket.connectToServer();
        } else {
          const reason = 'Reload WebMux to restore this terminal; the existing job is still running';
          socket.send(JSON.stringify({ type: 'error', message: reason }));
          socket.close({ code: 1008, reason });
        }
      });
    }
  }
  const tile = (viewer: Page) => viewer.getByTestId(`tile-cell-${id}`);
  const grid = (viewer: Page) => tile(viewer).locator('.xterm-rows > div').allTextContents();
  const waitForFit = async (viewer: Page) => {
    await expect.poll(async () => {
      const size = renderer === 'snapshot' ? requestedSizes.get(viewer) : await tile(viewer).locator('.ghostty-screen').evaluate(element => ({
        rows: Math.floor(element.clientHeight / Number((element as HTMLElement).dataset.cellHeight)),
        cols: Math.floor(element.clientWidth / Number((element as HTMLElement).dataset.cellWidth)),
      }));
      if (!size) return false;
      const lines = await grid(viewer);
      return lines.length === size.rows && lines[0] === `ROW 1 / ${size.rows} COLS ${size.cols}`;
    }).toBe(true);
  };
  const expectSharedGrid = async () => {
    await expect.poll(async () => JSON.stringify(await grid(page)) === JSON.stringify(await grid(other))).toBe(true);
  };
  try {
    await page.setViewportSize({ width: 1600, height: 1050 });
    await page.goto('/');
    if (transport === 'local') {
      const target = `webmux-${id}`;
      const tmux = (...args: string[]) => spawnSync('tmux', args, { encoding: 'utf8', timeout: 5000 });
      await expect.poll(() => tmux('display-message', '-p', '-t', target, '#{session_attached}').stdout.trim()).toBe('1');
      expect(tmux('set-option', '-t', target, 'status', 'off').status).toBe(0);
      expect(tmux('send-keys', '-t', target, `"${process.execPath}" "${fixture}"`, 'Enter').status).toBe(0);
    }
    await expect(tile(page).locator('.xterm-rows')).toContainText('ROW 1 /');
    const visiblePanes = page.getByTestId('workspace-scroll').getByTestId(/^tile-cell-/).filter({ visible: true });
    await expect(visiblePanes).toHaveCount(1);
    await waitForFit(page);
    const original = await grid(page);
    await other.goto(page.url());
    await expect(tile(other).locator('.xterm-rows')).toContainText('ROW 1 /');
    await waitForFit(other);
    expect((await grid(other)).length).not.toBe(original.length);
    await expectSharedGrid();

    const previousSize = requestedSizes.get(other);
    await other.setViewportSize({ width: 1200, height: 820 });
    await expect.poll(() => requestedSizes.get(other)).not.toEqual(previousSize);
    await waitForFit(other);
    await expectSharedGrid();
    // A focus transfer requests this browser's dimensions and redraws both grids.
    await tile(page).locator('.xterm-screen').click({ position: { x: 20, y: 20 } });
    await expect.poll(() => grid(page)).toEqual(original);
    await expect.poll(() => grid(other)).toEqual(original);

    const overview = page.getByTestId('workspace-overview');
    const before = await overview.boundingBox();
    const handle = page.getByRole('button', { name: 'Move workspace overview' });
    await handle.hover();
    await page.mouse.down();
    await page.mouse.move(before!.x - 180, before!.y - 120);
    await page.mouse.up();
    const after = await overview.boundingBox();
    expect(after!.x).toBeLessThan(before!.x - 100);
    expect(after!.y).toBeLessThan(before!.y - 60);

    const scroll = page.getByTestId('workspace-scroll');
    await scroll.evaluate(element => { element.scrollLeft = element.scrollWidth; });
    await page.getByTestId('add-cell-right').click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.screenshot({ path: test.info().outputPath('shared-terminal-workspace.png') });
  } finally {
    const trace = test.info().outputPath('resize-trace.json');
    writeFileSync(trace, JSON.stringify({ events: resizeTrace,
      large: { requested: requestedSizes.get(page), rows: await grid(page).catch(() => []) },
      small: { requested: requestedSizes.get(other), rows: await grid(other).catch(() => []) },
    }));
    await test.info().attach('resize-trace', { path: trace, contentType: 'application/json' });
    await context.close();
    await disposeFixtureTerminal(request, id, test.info());
  }
});
}
}
