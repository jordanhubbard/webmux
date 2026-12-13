import path from 'node:path';
import { expect, test } from '@playwright/test';

test('wrapped alternate history can be selected after a resized viewer reconnects', async ({page, request}) => {
  await page.setViewportSize({width: 1350, height: 840});
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  const capture: string[] = [];
  page.on('websocket', socket => socket.on('framesent', frame => {
    const data = JSON.parse(frame.payload.toString());
    if (data.type === 'input') capture.push(data.data);
  }));
  const created = await request.post('/api/sessions', {data: {transport: 'exec', hostname: 'localhost', username: 'alt-reconnect-probe',
      exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'scroll-terminal-fixture.mts')}" alternate wrapped`}});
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
    const before = capture.length;
    await screen.hover();
    for (let index=0; index<50; index++) await page.mouse.wheel(0,-120);
    await expect(rows).toContainText('ALT OUTPUT START');
    expect(capture.slice(before).filter(input => input !== '\x1b[I' && input !== '\x1b[O')).toEqual([]);

    const logical = 'ALT OUTPUT START ' + 'abcdefghijklmnop'.repeat(12);
    const origin = await screen.evaluate(node => {
      const canvas = node.querySelector('canvas')!.getBoundingClientRect();
      const a11y = node.querySelector('.ghostty-a11y-rows')!;
      const lines = a11y.childElementCount > 0
        ? [...a11y.children].map(child => child.textContent ?? '')
        : a11y.textContent!.split('\n');
      const row = lines.findIndex(line=>line.startsWith('ALT OUTPUT START'));
      if (row < 0) throw new Error('older statement is outside the visible history');
      return {x:canvas.x,y:canvas.y,cellW:Number((node as HTMLElement).dataset.cellWidth),
              cellH:Number((node as HTMLElement).dataset.cellHeight), columns:Number((node as HTMLElement).dataset.terminalColumns),row};
    });
    const readClipboard=()=>page.evaluate(()=>navigator.clipboard.readText());
    const x=(col:number)=>origin.x+origin.cellW*col + 1;
    const y=origin.y+origin.cellH*(origin.row+0.5);
    expect(origin.columns).toBeLessThan(logical.length);
    await page.mouse.dblclick(x(5),y);
    await expect.poll(readClipboard).toBe('OUTPUT');
    await page.mouse.click(x(5),y,{ clickCount: 3 });
    await expect.poll(readClipboard).toBe(logical);
    await page.waitForTimeout(500);
    await page.mouse.move(x(0),y);
    await page.mouse.down();
    await page.mouse.move(x(3),y+origin.cellH,{steps:12});
    await page.mouse.up();
    await expect.poll(readClipboard).toBe(logical.slice(0,origin.columns+3));
  } finally {
    expect((await request.delete('/api/sessions/'+id)).ok()).toBe(true);
  }
});
