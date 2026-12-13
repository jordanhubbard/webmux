import path from 'node:path';
import { expect, test } from '@playwright/test';

test('alternate history survives viewer reconnect and can be selected at the new width', async ({page, request}) => {
  await page.setViewportSize({width: 1350, height: 840});
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  const capture: string[] = [];
  page.on('websocket', socket => socket.on('framesent', frame => {
    const data = JSON.parse(frame.payload.toString());
    if (data.type === 'input') capture.push(data.data);
  }));
  const created = await request.post('/api/sessions', {data: {transport: 'exec', hostname: 'localhost', username: 'alt-reconnect-probe',
      exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'scroll-terminal-fixture.mts')}" alternate`}});
  expect(created.ok()).toBe(true);
  const {id} = await created.json();
  try {
    await page.goto('/');
    const tile = page.getByTestId('tile-cell-'+id);
    const rows = tile.locator('.ghostty-a11y-rows');
    const screen = tile.locator('.ghostty-screen');
    await expect(rows).toContainText('ALT FIXTURE READY');
    await tile.locator('textarea.xterm-helper-textarea').focus();
    await page.keyboard.press('Control+g');
    await expect(rows).toContainText('ALT WHEEL READY');
    const width = await screen.getAttribute('data-terminal-columns');
    expect(width).toBeTruthy();

    await page.setViewportSize({width: 920, height: 720});
    await page.reload();
    await expect(rows).toContainText('ALT WHEEL READY');
    await expect.poll(()=>screen.getAttribute('data-terminal-columns')).not.toBe(width);
    await expect(rows).not.toContainText('ALT OUTPUT START');
    await tile.locator('textarea.xterm-helper-textarea').focus();
    const before = capture.length;
    await page.keyboard.press('Shift+Home');
    await expect(rows).toContainText('ALT OUTPUT START');
    await page.keyboard.press('Shift+End');
    await expect(rows).toContainText('ALT WHEEL READY');
    await expect(rows).not.toContainText('ALT OUTPUT START');
    await tile.getByRole('scrollbar').click({ position: { x: 3, y: 1 } });
    await expect(rows).toContainText('ALT OUTPUT START');
    await tile.locator('textarea.xterm-helper-textarea').focus();
    await page.keyboard.press('Shift+End');
    await expect(rows).toContainText('ALT WHEEL READY');
    await screen.hover();
    for (let index=0; index<50; index++) await page.mouse.wheel(0,-120);
    await expect(rows).toContainText('ALT OUTPUT START');
    expect(capture.slice(before).filter(input => input !== '\x1b[I' && input !== '\x1b[O')).toEqual([]);

    const origin = await screen.evaluate(node => {
      const canvas = node.querySelector('canvas')!.getBoundingClientRect();
      const a11y = node.querySelector('.ghostty-a11y-rows')!;
      const lines = a11y.childElementCount > 0
        ? [...a11y.children].map(child => child.textContent ?? '')
        : a11y.textContent!.split('\n');
      const row = lines.findIndex(line=>line.startsWith('ALT OUTPUT START'));
      if (row < 0) throw new Error('older statement is outside the visible history');
      return {x:canvas.x,y:canvas.y,cellW:Number((node as HTMLElement).dataset.cellWidth),
              cellH:Number((node as HTMLElement).dataset.cellHeight),row};
    });
    const readClipboard=()=>page.evaluate(()=>navigator.clipboard.readText());
    const x=(col:number)=>origin.x+origin.cellW*col + 1;
    const y=origin.y+origin.cellH*(origin.row+0.5);
    await page.mouse.dblclick(x(5),y);
    await expect.poll(readClipboard).toBe('OUTPUT');
    await page.mouse.click(x(5),y,{ clickCount: 3 });
    await expect.poll(readClipboard).toBe('ALT OUTPUT START');
    await page.waitForTimeout(500);
    await page.mouse.move(x(0),y);
    await page.mouse.down();
    await page.mouse.move(x(3),y,{steps:12});
    await page.mouse.up();
    await expect.poll(readClipboard).toBe('ALT');
    const mac = await page.evaluate(() => /Mac|iPhone|iPad/.test(navigator.platform));
    await page.evaluate(() => navigator.clipboard.writeText('keyboard copy sentinel'));
    await page.keyboard.press(mac ? 'Meta+c' : 'Control+c');
    await expect.poll(readClipboard).toBe('ALT');
    await page.evaluate(() => navigator.clipboard.writeText('button copy sentinel'));
    await tile.getByRole('button', { name: 'Copy terminal selection', exact: true }).click();
    await expect.poll(readClipboard).toBe('ALT');
    expect(capture.slice(before).filter(input => input !== '\x1b[I' && input !== '\x1b[O')).toEqual([]);
  } finally {
    expect((await request.delete('/api/sessions/'+id)).ok()).toBe(true);
  }
});


test('viewer reconnect reconstructs the alternate screen after its entry leaves the replay ring', async ({ page, request }) => {
  const created = await request.post('/api/sessions', { data: {
    transport: 'exec',
    hostname: 'localhost',
    username: 'alt-rollover-probe',
    exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'scroll-terminal-fixture.mts')}" alternate overflow`,
  } });
  expect(created.ok()).toBe(true);
  const { id } = await created.json();
  let recordingReplay = false;
  let replay = '';
  page.on('websocket', socket => socket.on('framereceived', frame => {
    if (!recordingReplay || !socket.url().includes(id)) return;
    const data = JSON.parse(frame.payload.toString());
    if (data.type === 'output') replay += data.data;
  }));
  try {
    await page.setViewportSize({ width: 960, height: 720 });
    await page.goto('/');
    const tile = page.getByTestId('tile-cell-' + id);
    const rows = tile.locator('.ghostty-a11y-rows');
    const screen = tile.locator('.ghostty-screen');
    await expect(rows).toContainText('ALT FIXTURE READY');
    await tile.locator('textarea.xterm-helper-textarea').focus();
    await page.keyboard.press('Control+g');
    await expect(rows).toContainText('ALT WHEEL READY');
    recordingReplay = true;
    await page.reload();
    await expect(rows).toContainText('ALT WHEEL READY');
    expect(replay.startsWith('\x1b[?1049h')).toBe(true);
    expect(replay).not.toContain('ALT FIXTURE READY');
    expect(replay).toContain('ALT OUTPUT START');

    await expect(rows).not.toContainText('ALT OUTPUT START');
    await screen.hover();
    const cellHeight = Number(await screen.getAttribute('data-cell-height'));
    expect(cellHeight).toBeGreaterThan(0);
    await expect.poll(async () => {
      if (!(await rows.textContent())?.includes('ALT OUTPUT START')) {
        await page.mouse.wheel(0, -cellHeight * 4);
      }
      return rows.textContent();
    }, { timeout: 12_000, intervals: [60] }).toContain('ALT OUTPUT START');
  } finally {
    expect((await request.delete('/api/sessions/' + id)).ok()).toBe(true);
  }
});
