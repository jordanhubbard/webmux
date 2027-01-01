import { test, expect, type Locator } from '@playwright/test';
import { spawnSync } from 'node:child_process';

function workspaceBounds(locator: Locator) {
  return locator.evaluate(element => {
    const pane = element.getBoundingClientRect();
    const canvas = element.closest('[data-testid="workspace-scroll"]')!;
    const viewport = canvas.getBoundingClientRect();
    return {
      left: pane.left - viewport.left + canvas.scrollLeft,
      top: pane.top - viewport.top + canvas.scrollTop,
      width: pane.width,
      height: pane.height,
    };
  });
}

test('one-click localhost terminals fill empty slots and the workspace keeps room to move', async ({ page, request }) => {
  test.skip(process.platform === 'win32', 'Local tmux terminals require Unix');
  test.setTimeout(90_000);
  const ids: string[] = [];
  try {
    await page.setViewportSize({ width: 1200, height: 800 });
    await page.addInitScript(() => {
      // Exercise the toolbar while the local workspace is not mounted.
      if (!sessionStorage.getItem('workspace-slot-fixture')) {
        sessionStorage.setItem('webmux-server-view', 'all');
        sessionStorage.setItem('workspace-slot-fixture', 'ready');
      }
    });
    await page.goto('/');
    const created = page.waitForResponse(response => response.url().endsWith('/api/sessions') && response.request().method() === 'POST');
    await page.getByRole('button', { name: '+ New Terminal' }).click();
    const response = await created;
    expect(response.ok(), await response.text()).toBe(true);
    const first = await response.json() as { id: string; transport: string; hostname: string };
    ids.push(first.id);
    expect(first.transport).toBe('local');
    expect(first.hostname).toBe('localhost');
    const firstTile = page.getByTestId(`tile-cell-${first.id}`);
    await expect(firstTile).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    expect(await page.evaluate(() => sessionStorage.getItem('webmux-server-view'))).toBe('local');

    const scroll = page.getByTestId('workspace-scroll');
    const extents = await scroll.evaluate(element => {
      const canvas = element.querySelector<HTMLElement>('[data-testid="tiling-workspace"]')!;
      const pane = element.querySelector<HTMLElement>('[data-tiling-pane]')!;
      return {
        extraWidth: element.scrollWidth - canvas.offsetWidth,
        extraHeight: element.scrollHeight - canvas.offsetHeight,
        paneWidth: pane.offsetWidth, paneHeight: pane.offsetHeight,
      };
    });
    expect(extents.extraWidth).toBeGreaterThanOrEqual(extents.paneWidth);
    expect(extents.extraHeight).toBeGreaterThanOrEqual(extents.paneHeight);
    await page.getByRole('button', { name: 'Pan workspace right' }).click();
    await expect.poll(() => scroll.evaluate(element => element.scrollLeft)).toBeGreaterThan(100);
    await page.getByRole('button', { name: 'Pan workspace down' }).click();
    await expect.poll(() => scroll.evaluate(element => element.scrollTop)).toBeGreaterThan(100);
    await scroll.evaluate(element => { element.scrollLeft = 0; element.scrollTop = 0; });
    const originalBounds = await workspaceBounds(firstTile);

    // Start a real titlebar drag, pan into the empty column, and drop there.
    await firstTile.getByTestId('session-title').hover({ position: { x: 15, y: 8 } });
    await page.mouse.down();
    await scroll.evaluate(element => { element.scrollLeft = element.scrollWidth; });
    const right = page.getByTestId('add-cell-right');
    const rightBounds = await workspaceBounds(right);
    const target = (await right.boundingBox())!;
    await page.mouse.move(target.x + target.width / 2, target.y + Math.min(60, target.height / 2), { steps: 5 });
    await page.mouse.up();
    const vacated = page.getByRole('button', { name: 'Open terminal in empty slot' });
    await expect(vacated).toHaveCount(1);
    expect(await workspaceBounds(vacated)).toEqual(originalBounds);
    expect(await workspaceBounds(firstTile)).toEqual(rightBounds);
    await expect(page.getByRole('dialog')).toHaveCount(0);
    const readLayout = () => page.evaluate(() => JSON.parse(localStorage.getItem('webmux-tiling-layout-v1')!));
    const moved = await readLayout();
    expect(moved.first.kind).toBe('empty');
    expect(moved.second.sessionId).toBe(first.id);

    await page.reload();
    await expect(firstTile).toBeVisible();
    expect(await readLayout()).toEqual(moved);
    expect(await workspaceBounds(firstTile)).toEqual(rightBounds);

    await firstTile.getByRole('button', { name: 'Zoom pane' }).click();
    await expect(page.getByRole('button', { name: 'Exit zoom' })).toBeVisible();
    const createdAgain = page.waitForResponse(reply => reply.url().endsWith('/api/sessions') && reply.request().method() === 'POST');
    await page.getByRole('button', { name: '+ New Terminal' }).click();
    const secondResponse = await createdAgain;
    expect(secondResponse.ok(), await secondResponse.text()).toBe(true);
    const second = await secondResponse.json() as { id: string };
    ids.push(second.id);
    await expect(page.getByRole('button', { name: 'Exit zoom' })).toHaveCount(0);
    const secondTile = page.getByTestId(`tile-cell-${second.id}`);
    await expect(secondTile).toBeInViewport();
    const filled = await readLayout();
    expect(filled.first.sessionId).toBe(second.id);
    expect(filled.second.sessionId).toBe(first.id);
    expect(filled.ratio).toBe(moved.ratio);

    // Dropping into a row also preserves the position of the other terminal.
    const firstBeforeBelow = await workspaceBounds(firstTile);
    await secondTile.getByTestId('session-title').hover({ position: { x: 15, y: 8 } });
    await page.mouse.down();
    await scroll.evaluate(element => { element.scrollTop = element.scrollHeight; });
    const below = page.getByTestId('add-cell-below');
    const belowBounds = await workspaceBounds(below);
    const belowTarget = (await below.boundingBox())!;
    await page.mouse.move(belowTarget.x + belowTarget.width / 2, belowTarget.y + 60, { steps: 5 });
    await page.mouse.up();
    await expect.poll(() => workspaceBounds(secondTile)).toEqual(belowBounds);
    expect(await workspaceBounds(firstTile)).toEqual(firstBeforeBelow);
    await expect(vacated).toHaveCount(2);

    // A second click may finish before the first inventory reply. Keep both
    // requested placements in order, without changing either occupied pane.
    const occupiedBefore = await Promise.all([workspaceBounds(firstTile), workspaceBounds(secondTile)]);
    const emptyBefore = await Promise.all((await vacated.all()).map(slot => workspaceBounds(slot)));
    emptyBefore.sort((a, b) => a.top - b.top || a.left - b.left);
    let releaseStale!: () => void;
    let firstInventoryStarted!: () => void;
    const held = new Promise<void>(resolve => { releaseStale = resolve; });
    const started = new Promise<void>(resolve => { firstInventoryStarted = resolve; });
    let inventories = 0;
    await page.route('**/api/sessions', async route => {
      if (route.request().method() !== 'GET') { await route.continue(); return; }
      const inventory = await route.fetch();
      if (++inventories === 1) { firstInventoryStarted(); await held; }
      await route.fulfill({ response: inventory });
    });
    try {
      const createAnother = async () => {
        const created = page.waitForResponse(reply => reply.url().endsWith('/api/sessions') && reply.request().method() === 'POST');
        await page.getByRole('button', { name: '+ New Terminal' }).click();
        const response = await created;
        expect(response.ok(), await response.text()).toBe(true);
        const session = await response.json() as { id: string };
        ids.push(session.id);
        return page.getByTestId(`tile-cell-${session.id}`);
      };
      const thirdTile = await createAnother();
      await started;
      const fourthTile = await createAnother();
      await expect(thirdTile).toBeAttached();
      await expect(fourthTile).toBeAttached();
      expect(await workspaceBounds(thirdTile)).toEqual(emptyBefore[0]);
      expect(await workspaceBounds(fourthTile)).toEqual(emptyBefore[1]);
      expect(await Promise.all([workspaceBounds(firstTile), workspaceBounds(secondTile)])).toEqual(occupiedBefore);
      const filledAll = await readLayout();
      const staleReply = page.waitForResponse(reply => reply.url().endsWith('/api/sessions') && reply.request().method() === 'GET');
      releaseStale();
      await staleReply;
      await expect(fourthTile).toBeAttached();
      expect(await readLayout()).toEqual(filledAll);
    } finally {
      releaseStale();
      await page.unroute('**/api/sessions');
    }
  } finally {
    await page.mouse.up();
    for (const id of ids) {
      // These are newly created shells in the runner's private tmux namespace.
      // Stop only those exact sessions; a protected API record may be retained.
      await request.delete(`/api/sessions/${id}`);
      spawnSync('tmux', ['kill-session', '-t', `webmux-${id}`], { timeout: 5000 });
    }
  }
});
