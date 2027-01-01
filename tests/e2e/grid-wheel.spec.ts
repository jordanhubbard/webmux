import { test, expect } from '@playwright/test';
import path from 'node:path';
import { writeFileSync } from 'node:fs';
import { arrangeWheelGrid } from './wheel-grid-fixture';

test('wheel stays with the selected terminal; Shift pans both grid axes without scrolling either terminal', async ({ page, request }) => {
  test.setTimeout(60_000);
  const ids: string[] = [];
  try {
    for (const [row, col] of [[0, 0], [0, 1], [2, 2]]) {
      const created = await request.post('/api/sessions', { data: {
        hostname: 'localhost', username: 'scroll-test', transport: 'exec', row, col,
        exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'scroll-terminal-fixture.mts')}"`,
      } });
      expect(created.ok()).toBe(true); ids.push((await created.json()).id);
    }
    await arrangeWheelGrid(page, [ids[1], ids[0], ids[2]], 900);
    await page.goto('/');
    const source = page.getByTestId(`tile-cell-${ids[0]}`);
    const peer = page.getByTestId(`tile-cell-${ids[1]}`);
    const grid = page.getByTestId('workspace-scroll');
    const sourceRows = source.locator('.xterm-rows');
    const peerRows = peer.locator('.xterm-rows');
    await expect(source.locator('[data-terminal-session]')).toHaveAttribute('data-terminal-session', ids[0]);
    await expect(sourceRows).toContainText('SCROLL READY');
    await expect(peerRows).toContainText('SCROLL READY');
    await expect.poll(() => grid.evaluate(element =>
      element.scrollWidth - element.clientWidth >= 4 &&
      element.scrollHeight - element.clientHeight >= 28)).toBe(true);
    // WebKit's mouse driver rounds wheel deltas before the browser delivers
    // the event. Use DOM events here to exercise the same fractional input
    // everywhere. The native wheel routing is covered above and below.
    await peer.locator('.xterm-screen').evaluate(element => {
      for (let step = 0; step < 16; step++) {
        element.dispatchEvent(new WheelEvent('wheel', {
          bubbles: true, cancelable: true, shiftKey: true,
          deltaMode: WheelEvent.DOM_DELTA_PIXEL, deltaX: .25, deltaY: 1.75,
        }));
      }
    });
    await expect.poll(() => grid.evaluate(el => [el.scrollLeft, el.scrollTop])).toEqual([4, 28]);
    await source.locator('.xterm-helper-textarea').focus();
    await grid.evaluate(el => { el.scrollTop = 0; el.scrollLeft = 0; });
    const position = () => grid.evaluate(el => [el.scrollLeft, el.scrollTop]);
    const peerSurface = peer.locator('.xterm-screen');
    await peerSurface.scrollIntoViewIfNeeded();
    const pointer = await peerSurface.evaluate(element => {
      const pane = element.getBoundingClientRect();
      const grid = element.closest('[data-testid="workspace-scroll"]')!.getBoundingClientRect();
      return {
        x: (Math.max(pane.left, grid.left) + Math.min(pane.right, grid.right, innerWidth)) / 2,
        y: (Math.max(pane.top, grid.top) + Math.min(pane.bottom, grid.bottom, innerHeight)) / 2,
      };
    });
    const initial = await position();
    const before = await sourceRows.innerText();
    const peerBefore = await peerRows.innerText();
    await page.mouse.move(pointer.x, pointer.y);
    for (let step = 0; step < 30; step++) await page.mouse.wheel(.25, -3.25);
    await expect.poll(() => sourceRows.innerText()).not.toBe(before);
    expect(await peerRows.innerText()).toBe(peerBefore);
    expect(await position()).toEqual(initial);
    // Saturate the selected window's history in both directions. Browser
    // ancestor scroll chaining must not move the grid at either boundary.
    for (let step = 0; step < 60; step++) await page.mouse.wheel(0, -120);
    await expect(sourceRows).toContainText('SCROLL-LINE-0');
    for (let step = 0; step < 60; step++) await page.mouse.wheel(0, 120);
    await expect(sourceRows).toContainText('SCROLL READY');
    expect(await position()).toEqual(initial);
    const terminalBeforeShift = await sourceRows.innerText();
    await page.keyboard.down('Shift');
    try {
      await page.mouse.wheel(initial[0] > 0 ? -140 : 140, initial[1] > 0 ? -180 : 180);
    } finally { await page.keyboard.up('Shift'); }
    await expect.poll(async () => (await position()).every((value, axis) => value !== initial[axis])).toBe(true);
    expect(await sourceRows.innerText()).toBe(terminalBeforeShift);
    expect(await peerRows.innerText()).toBe(peerBefore);
  } finally {
    for (const id of ids) expect((await request.delete(`/api/sessions/${id}`)).ok()).toBe(true);
  }
});

test('Shift wheel is intercepted before an application mouse report', async ({ page, request }) => {
  const inputs: string[] = [];
  page.on('websocket', socket => socket.on('framesent', frame => {
    const message = JSON.parse(frame.payload.toString());
    if (message.type === 'input') inputs.push(message.data);
  }));
  const created = await request.post('/api/sessions', { data: {
    hostname: 'localhost', username: 'wheel-mouse-test', transport: 'exec',
    exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'mouse-terminal-fixture.mts')}" mouse unused`,
  } });
  expect(created.ok()).toBe(true); const { id } = await created.json();
  try {
    await page.goto('/'); const tile = page.getByTestId(`tile-cell-${id}`);
    await expect(tile.locator('.xterm-rows')).toContainText('MOUSE READY');
    await tile.locator('.xterm-helper-textarea').focus();
    await tile.locator('.xterm-screen').hover();
    const wheelButtons = () => inputs.flatMap(data =>
      Array.from(data.matchAll(/\x1b\[<(6[4-9]|7[01]);/g), match => match[1]));
    await page.mouse.wheel(0, -120);
    await expect.poll(wheelButtons).toContain('64');
    // A single gesture can produce several reports across WebSocket frames.
    // Use the opposite direction to distinguish a leaked Shift gesture.
    await page.keyboard.down('Shift');
    try { await page.mouse.wheel(0, 120); } finally { await page.keyboard.up('Shift'); }
    await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
    await page.keyboard.press('q');
    await expect.poll(() => inputs).toContain('q');
    expect([...new Set(wheelButtons())]).toEqual(['64']);
  } finally { expect((await request.delete(`/api/sessions/${id}`)).ok()).toBe(true); }
});

test('wheel scrolls alternate-screen output without sending shell history keys', async ({ page, request }) => {
  const ids: string[] = []; const input = new Map<string, string[]>();
  page.on('websocket', socket => socket.on('framesent', frame => {
    const id = ids.find(value => socket.url().includes(value));
    const message = JSON.parse(frame.payload.toString());
    if (id && message.type === 'input') input.get(id)!.push(message.data);
  }));
  try {
    for (const mode of ['alternate', 'normal']) {
      const response = await request.post('/api/sessions', { data: {
        hostname: 'localhost', username: 'wheel-broadcast-test', transport: 'exec',
        exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'scroll-terminal-fixture.mts')}" ${mode}`,
      } });
      expect(response.ok()).toBe(true); const { id } = await response.json(); ids.push(id); input.set(id, []);
    }
    await page.goto('/'); const source = page.getByTestId(`tile-cell-${ids[0]}`);
    const rows = source.locator('.xterm-rows');
    await expect(rows).toContainText('ALT FIXTURE READY');
    await source.locator('.xterm-helper-textarea').focus();
    await page.keyboard.press('Control+g');
    await expect(rows).toContainText('ALT WHEEL READY');
    await expect(rows).not.toContainText('ALT OUTPUT START');
    await expect(page.getByTestId(`tile-cell-${ids[1]}`).locator('.xterm-rows')).toContainText('SCROLL READY');
    await source.locator('.xterm-helper-textarea').focus();
    await page.getByRole('button', { name: 'Type to All', exact: true }).click();
    await source.locator('.xterm-helper-textarea').focus();
    await page.keyboard.type('k');
    await expect.poll(() => ids.every(id => input.get(id)!.includes('k'))).toBe(true);
    ids.forEach(id => { input.get(id)!.length = 0; });
    await source.locator('.xterm-screen').hover();
    for (let step = 0; step < 60; step++) await page.mouse.wheel(0, -120);
    await expect(rows).toContainText('ALT OUTPUT START');
    for (let step = 0; step < 60; step++) await page.mouse.wheel(0, 120);
    await expect(rows).toContainText('ALT WHEEL READY');
    for (const id of ids) {
      expect(input.get(id)!.filter(data => data && data !== '\x1b[I' && data !== '\x1b[O')).toEqual([]);
    }
  } finally { for (const id of ids) expect((await request.delete(`/api/sessions/${id}`)).ok()).toBe(true); }
});

test.describe('terminal touch scroll buttons', () => {
  test.use({ hasTouch: true });

  test('retained alternate-screen output scrolls locally', async ({ page, request }, info) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    const response = await request.post('/api/sessions', { data: {
      hostname: 'localhost', username: 'touch-scroll-test', transport: 'exec',
      exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'scroll-terminal-fixture.mts')}" alternate`,
    } });
    expect(response.ok()).toBe(true);
    const { id } = await response.json();
    const pageKeys: string[] = [];
    let geometry: number[][] = [];
    page.on('websocket', socket => socket.on('framesent', frame => {
      const message = JSON.parse(frame.payload.toString());
      if (socket.url().includes(id) && message.type === 'input' && /\x1b\[[56]~/.test(message.data)) {
        pageKeys.push(message.data);
      }
    }));
    try {
      await page.goto('/');
      const tile = page.getByTestId(`tile-cell-${id}`);
      const rows = tile.locator('.xterm-rows');
      const up = tile.getByRole('button', { name: 'Scroll up', exact: true });
      const down = tile.getByRole('button', { name: 'Scroll down', exact: true });
      await expect(rows).toContainText('ALT FIXTURE READY');
      // The inline overview must not resize its own source viewport each frame.
      // Sample real layout rather than bypassing tap's normal stability checks.
      await expect.poll(async () => {
        geometry = await up.evaluate(async button => {
          const viewport = button.closest<HTMLElement>('[data-testid="workspace-scroll"]')!;
          const samples: number[][] = [];
          for (let frame = 0; frame < 8; frame++) {
            await new Promise<void>(resolve => requestAnimationFrame(() => resolve()));
            const bounds = button.getBoundingClientRect();
            samples.push([viewport.clientWidth, viewport.clientHeight, bounds.x, bounds.y, bounds.width, bounds.height]);
          }
          return samples;
        });
        return new Set(geometry.map(sample => JSON.stringify(sample))).size;
      }).toBe(1);

      await up.tap();
      await expect(rows).toContainText('INPUT:1b5b357e;');
      await tile.locator('.xterm-helper-textarea').focus();
      await page.keyboard.press('Control+g');
      await expect(rows).toContainText('ALT WHEEL READY');
      await expect(rows).not.toContainText('ALT OUTPUT START');
      const liveRows = await rows.innerText();
      await up.tap();
      await expect(rows).not.toContainText('ALT WHEEL READY');
      await down.tap();
      await expect(rows).toHaveText(liveRows, { useInnerText: true });
      expect(pageKeys).toEqual(['\x1b[5~']);
    } finally {
      if (geometry.length) {
        const evidence = info.outputPath('touch-workspace-geometry.json');
        writeFileSync(evidence, JSON.stringify(geometry));
        await info.attach('touch-workspace-geometry', { path: evidence, contentType: 'application/json' });
      }
      expect((await request.delete(`/api/sessions/${id}`)).ok()).toBe(true);
    }
  });

  test('an app that reports mouse events owns scrolling even with retained alternate rows', async ({ page, request }) => {
    const response = await request.post('/api/sessions', { data: {
      hostname: 'localhost', username: 'touch-app-scroll-test', transport: 'exec',
      exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'scroll-terminal-fixture.mts')}" alternate-mouse`,
    } });
    expect(response.ok()).toBe(true);
    const { id } = await response.json();
    const inputs: string[] = [];
    page.on('websocket', socket => socket.on('framesent', frame => {
      const message = JSON.parse(frame.payload.toString());
      if (socket.url().includes(id) && message.type === 'input') inputs.push(message.data);
    }));
    try {
      await page.goto('/');
      const tile = page.getByTestId(`tile-cell-${id}`);
      const rows = tile.locator('.xterm-rows');
      await expect(rows).toContainText('ALT FIXTURE READY');
      await tile.locator('.xterm-helper-textarea').focus();
      await page.keyboard.press('Control+g');
      await expect(rows).toContainText('ALT WHEEL READY');
      await expect(rows).not.toContainText('ALT OUTPUT START');
      await tile.getByRole('button', { name: 'Scroll up', exact: true }).tap();
      await expect.poll(() => inputs.some(input => /\x1b\[<64;/.test(input))).toBe(true);
      await tile.getByRole('button', { name: 'Scroll down', exact: true }).tap();
      await expect.poll(() => inputs.some(input => /\x1b\[<65;/.test(input))).toBe(true);
      expect(inputs.some(input => /\x1b\[(?:[56]~|[AB])/.test(input))).toBe(false);
    } finally {
      expect((await request.delete(`/api/sessions/${id}`)).ok()).toBe(true);
    }
  });

});
