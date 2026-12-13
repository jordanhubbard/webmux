import { test, expect } from '@playwright/test';
import path from 'node:path';

test('tile drag docks and swaps tiled panes and stops cleanly on Escape or blur', async ({ page, request }) => {
  test.setTimeout(60_000);
  await page.setViewportSize({ width: 1100, height: 720 });
  const ids: string[] = [];
  try {
    for (const [row, col] of [[0, 0], [0, 1]]) {
      const response = await request.post('/api/sessions', { data: {
        hostname: 'localhost', username: 'edge-test', transport: 'exec', row, col,
        exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'terminal-fixture.mts')}"`,
      } });
      expect(response.ok()).toBe(true);
      ids.push((await response.json()).id);
    }
    await page.goto('/');
    const firstTile = page.getByTestId(`tile-cell-${ids[0]}`);
    const secondTile = page.getByTestId(`tile-cell-${ids[1]}`);
    await expect(firstTile.locator('.xterm-rows')).toContainText('READY');
    await expect(secondTile.locator('.xterm-rows')).toContainText('READY');
    await firstTile.locator('.xterm-helper-textarea').focus();

    const firstBefore = (await firstTile.boundingBox())!;
    const secondBefore = (await secondTile.boundingBox())!;
    expect(firstBefore.x).toBeLessThan(secondBefore.x);

    // Drag first pane onto center of second pane to swap positions.
    const firstTitle = firstTile.getByTestId('session-title');
    await firstTitle.hover({ position: { x: 15, y: 8 } });
    await page.mouse.down();
    await page.mouse.move(secondBefore.x + secondBefore.width / 2, secondBefore.y + secondBefore.height / 2, { steps: 6 });
    await expect(page.getByTestId(`drop-preview-${ids[1]}-center`)).toBeVisible();
    await page.mouse.up();
    await expect(page.getByTestId(`drop-preview-${ids[1]}-center`)).toHaveCount(0);

    await expect.poll(async () => {
      const a = (await firstTile.boundingBox())!;
      const b = (await secondTile.boundingBox())!;
      return a.x > b.x;
    }).toBe(true);

    // Cancel an active drag with Escape: drop preview closes and Escape does not leak to the PTY.
    const movedFirst = (await firstTile.boundingBox())!;
    const movedSecond = (await secondTile.boundingBox())!;
    await firstTitle.hover({ position: { x: 15, y: 8 } });
    await page.mouse.down();
    await page.mouse.move(movedSecond.x + movedSecond.width / 2, movedSecond.y + movedSecond.height / 2, { steps: 4 });
    await expect(page.getByTestId(`drop-preview-${ids[1]}-center`)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId(`drop-preview-${ids[1]}-center`)).toHaveCount(0);
    await expect(firstTile.locator('.xterm-rows')).not.toContainText('KEY:1b;');
    await page.mouse.up();
    expect((await firstTile.boundingBox())!.x).toBeCloseTo(movedFirst.x, 0);

    // Cancel an active drag on window blur.
    await firstTitle.hover({ position: { x: 15, y: 8 } });
    await page.mouse.down();
    await page.mouse.move(movedSecond.x + movedSecond.width / 2, movedSecond.y + movedSecond.height / 2, { steps: 4 });
    await expect(page.getByTestId(`drop-preview-${ids[1]}-center`)).toBeVisible();
    await page.evaluate(() => window.dispatchEvent(new Event('blur')));
    await expect(page.getByTestId(`drop-preview-${ids[1]}-center`)).toHaveCount(0);
    await page.mouse.up();
    expect(await page.evaluate(() => ({ x: window.scrollX, y: window.scrollY }))).toEqual({ x: 0, y: 0 });
  } finally {
    await page.mouse.up();
    for (const id of ids) await request.delete(`/api/sessions/${id}`);
  }
});
