import { test, expect } from '@playwright/test';
import { spawnSync } from 'node:child_process';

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

    // Start a real titlebar drag, pan into the empty column, and drop there.
    await firstTile.getByTestId('session-title').hover({ position: { x: 15, y: 8 } });
    await page.mouse.down();
    await scroll.evaluate(element => { element.scrollLeft = element.scrollWidth; });
    const right = page.getByTestId('add-cell-right');
    const target = (await right.boundingBox())!;
    await page.mouse.move(target.x + target.width / 2, target.y + Math.min(60, target.height / 2), { steps: 5 });
    await page.mouse.up();
    await expect(page.getByRole('button', { name: 'Open terminal in empty slot' })).toHaveCount(1);
    await expect(page.getByRole('dialog')).toHaveCount(0);
    const readLayout = () => page.evaluate(() => JSON.parse(localStorage.getItem('webmux-tiling-layout-v1')!));
    const moved = await readLayout();
    expect(moved.first.kind).toBe('empty');
    expect(moved.second.sessionId).toBe(first.id);

    await page.reload();
    await expect(firstTile).toBeVisible();
    expect(await readLayout()).toEqual(moved);

    await firstTile.getByRole('button', { name: 'Zoom pane' }).click();
    await expect(page.getByRole('button', { name: 'Exit zoom' })).toBeVisible();
    const createdAgain = page.waitForResponse(reply => reply.url().endsWith('/api/sessions') && reply.request().method() === 'POST');
    await page.getByRole('button', { name: '+ New Terminal' }).click();
    const secondResponse = await createdAgain;
    expect(secondResponse.ok(), await secondResponse.text()).toBe(true);
    const second = await secondResponse.json() as { id: string };
    ids.push(second.id);
    await expect(page.getByRole('button', { name: 'Exit zoom' })).toHaveCount(0);
    await expect(page.getByTestId(`tile-cell-${second.id}`)).toBeInViewport();
    const filled = await readLayout();
    expect(filled.first.sessionId).toBe(second.id);
    expect(filled.second.sessionId).toBe(first.id);
    expect(filled.ratio).toBe(moved.ratio);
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
