import { test, expect, type Locator } from '@playwright/test';
import path from 'node:path';

async function terminalGrid(tile: Locator) {
  return tile.locator('.xterm-screen').evaluate(element => {
    const viewport = element.querySelector('.xterm-rows');
    if (!viewport) throw new Error('Missing terminal rows');
    if (element.classList.contains('ghostty-screen')) {
      const surface = element as HTMLElement;
      const canvas = surface.querySelector('canvas')!.getBoundingClientRect();
      const cellHeight = Number(surface.dataset.cellHeight);
      const text = viewport.childElementCount > 0
        ? [...viewport.children].map(row => row.textContent ?? '')
        : (viewport.textContent ?? '').split('\n');
      return {
        x: canvas.x,
        cellWidth: Number(surface.dataset.cellWidth),
        columns: Number(surface.dataset.terminalColumns),
        rows: text.map((text, index) => ({ text, y: canvas.y + (index + 0.5) * cellHeight })),
      };
    }
    const rows = [...viewport.children];
    const first = rows.find(row => row.textContent?.startsWith('WRAP_BEGIN'));
    const bounds = first?.getBoundingClientRect();
    const columns = first?.textContent?.length ?? 0;
    return {
      x: bounds?.x ?? 0,
      cellWidth: columns && bounds ? bounds.width / columns : 0,
      columns,
      rows: rows.map(row => {
        const rect = row.getBoundingClientRect();
        return { text: row.textContent ?? '', y: rect.y + rect.height / 2 };
      }),
    };
  });
}

const logical = 'WRAP_BEGIN ' + 'alpha beta gamma '.repeat(22) + ' WRAP_END';
for (const stage of ['live', 'reconnected', 'reconnected-resized', 'prewrapped'] as const) {
  test(stage === 'prewrapped' ? 'application hard wraps remain distinct from source-text clipboard copies' : `copy preserves soft wraps and real newlines in ${stage} terminal output`, async ({ page, request }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    const response = await request.post('/api/sessions', { data: { transport: 'exec', hostname: 'localhost', username: 'wrap-copy',
      exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'terminal-wrap-fixture.mts')}"${stage === 'prewrapped' ? ' --prewrapped' : ''}` } });
    expect(response.ok()).toBe(true);
    const { id } = await response.json();
    try {
      await page.context().grantPermissions(['clipboard-read','clipboard-write']);
      const clipboard = () => page.evaluate(async () => (await navigator.clipboard.readText()).replace(/\r\n/g, '\n'));
      await page.goto('/');
      const tile = page.getByTestId(`tile-cell-${id}`);
      await expect(tile.locator('.xterm-rows')).toContainText('WRAP_COPY_READY');
      await tile.locator('.xterm-helper-textarea').focus();
      await page.keyboard.press('Control+g');
      await expect(tile.locator('.xterm-rows')).toContainText('REAL_NEWLINE');
      const terminalRows = tile.locator('.xterm-rows');
      if (stage === 'reconnected' || stage === 'reconnected-resized') await page.reload();
      await expect(terminalRows).toContainText('REAL_NEWLINE');
      if (stage === 'reconnected-resized') {
        const firstRowColumns = async () => (await terminalGrid(tile)).columns;
        const originalColumns = await firstRowColumns();
        expect(originalColumns).toBeGreaterThan(0);

        if (await tile.locator('.ghostty-screen').count()) {
          // The tiling canvas sizes its primary pane from the browser viewport.
          await page.setViewportSize({ width: 980, height: 900 });
        } else {
          await page.getByRole('button', { name: 'Display', exact: true }).click();
          const display = page.getByRole('dialog', { name: 'Terminal display' });
          await display.getByTitle('Decrease columns', { exact: true }).click();
          await display.getByRole('button', { name: 'Close terminal display' }).click();
        }
        await expect.poll(async () => {
          const cols = await firstRowColumns();
          return cols > 0 && cols < originalColumns;
        }).toBe(true);
        const resizedColumns = await firstRowColumns();

        // Query the original fixture after resizing the reconnected viewer.
        // This marker must come from the PTY, after the copied lines.
        const queryPtyWidth = async () => {
          await tile.locator('.xterm-helper-textarea').focus();
          await page.keyboard.press('Control+r');
          return terminalRows.textContent();
        };
        await expect.poll(queryPtyWidth).toContain(`PTY_COLUMNS:${resizedColumns};`);
      }
      const geometry = await terminalGrid(tile);
      const first = geometry.rows.find(row => row.text.startsWith('WRAP_BEGIN'));
      const last = geometry.rows.find(row => row.text.startsWith('REAL_NEWLINE'));
      if (!first || !last) throw new Error('Missing logical line markers');
      expect(geometry.columns).toBeLessThan(logical.length);
      await page.mouse.move(geometry.x + 1, first.y);
      await page.mouse.down();
      await page.mouse.move(geometry.x + geometry.cellWidth * 12 + 1, last.y, { steps: 20 });
      await page.mouse.up();
      const original = logical + '\nREAL_NEWLINE';
      if (stage === 'prewrapped') {
        await expect.poll(async () => (await clipboard()).split('\n').length).toBeGreaterThan(2);
        // The application emitted these breaks. Selection must not guess which
        // ones were formatting and which were intentional command boundaries.
        const displayed = await clipboard();
        expect(displayed).not.toBe(original);
        expect(displayed).toContain('\nREAL_NEWLINE');
        await tile.locator('.xterm-helper-textarea').focus();
        await page.keyboard.press('Control+o');
        await expect.poll(clipboard).toBe(original);
      } else {
        await expect.poll(clipboard).toBe(original);
        const mac = await page.evaluate(() => /Mac|iPhone|iPad/.test(navigator.platform));
        await page.evaluate(() => navigator.clipboard.writeText('keyboard-copy sentinel'));
        await page.keyboard.press(mac ? 'Meta+c' : 'Control+c');
        await expect.poll(clipboard).toBe(original);
        await page.evaluate(() => navigator.clipboard.writeText('button-copy sentinel'));
        await tile.getByRole('button', { name: 'Copy terminal selection', exact: true }).click();
        await expect.poll(clipboard).toBe(original);
        if (stage === 'reconnected-resized') {
          await page.mouse.move(geometry.x + geometry.cellWidth * 5 + 1, first.y);
          await page.mouse.down();
          await page.mouse.move(geometry.x + geometry.cellWidth * 4 + 1, last.y, { steps: 20 });
          await page.mouse.up();
          await expect.poll(clipboard).toBe(logical.slice(5) + '\nREAL');
        }
      }
    } finally { await request.delete(`/api/sessions/${id}`); }
  });
}

for (const repaint of [false, true]) test(`mouse selection follows words and complete logical lines across wraps (${repaint ? 'repainting' : 'static'})`, async ({ page, request }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const fixture = path.resolve(__dirname, 'terminal-wrap-fixture.mts');
  const result = await request.post('/api/sessions', { data: {
    transport: 'exec', hostname: 'localhost', username: 'wrap-selection',
    exec_command: `"${process.execPath}" "${fixture}" --selection-lines${repaint ? " --selection-refresh" : ""}`,
  } });
  expect(result.ok()).toBe(true);
  const { id } = await result.json();
  const additional: string[] = [];
  try {
    for (let index = 0; index < 4; index++) {
      const neighbor = await request.post('/api/sessions', { data: {
        transport: 'exec', hostname: 'localhost', username: 'neighbor-selection',
        exec_command: `"${process.execPath}" "${fixture}"`,
      } });
      expect(neighbor.ok()).toBe(true);
      additional.push((await neighbor.json()).id);
    }
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
    await page.goto('/');
    const tile = page.getByTestId(`tile-cell-${id}`);
    const rows = tile.locator('.xterm-rows');
    await expect(rows).toContainText('WRAP_COPY_READY');
    await tile.locator('.xterm-helper-textarea').focus();
    await page.keyboard.press('Control+g');
    await expect(rows).toContainText('REAL_NEWLINE');

    const grid = await terminalGrid(tile);
    const first = grid.rows.findIndex(row => row.text.startsWith('WRAP_BEGIN'));
    const second = grid.rows.findIndex(row => row.text.startsWith('SECOND_LINE'));
    const end = grid.rows.findIndex(row => row.text.startsWith('REAL_NEWLINE'));
    if (first < 0 || second <= first + 1 || end <= second + 1) throw new Error('Expected two wrapped logical lines');
    const firstRow = grid.rows[first].y;
    const firstWrap = grid.rows[first + 1].y;
    const secondWrap = grid.rows[second + 1].y;
    const readClipboard = () => page.evaluate(async () => (await navigator.clipboard.readText()).replace(/\r\n/g, '\n'));
    const resetClipboard = () => page.evaluate(() => navigator.clipboard.writeText('selection sentinel'));
    const x = (column: number) => grid.x + grid.cellWidth * column + 1;
    const word = 'b'.repeat(280);
    const whole = logical + '\nSECOND_LINE ' + word + ' TAIL';

    async function drag(fromX: number, fromY: number, toX: number, toY: number, clickCount: number) {
      await resetClipboard();
      if (clickCount > 1) await page.mouse.click(fromX, fromY, { clickCount: clickCount - 1 });
      await page.mouse.move(fromX, fromY);
      await page.mouse.down({ clickCount });
      await page.mouse.move(toX, toY, { steps: 12 });
      await page.mouse.up({ clickCount });
    }

    const canvas = tile.locator('.ghostty-screen canvas');
    const pixel = (column: number) => canvas.evaluate((element, point) => {
      const view = element as HTMLCanvasElement;
      const bounds = view.getBoundingClientRect();
      const context = view.getContext('2d')!;
      return [...context.getImageData(
        Math.floor((point.x - bounds.left) * view.width / bounds.width),
        Math.floor((point.y - bounds.top) * view.height / bounds.height),
        1, 1,
      ).data];
    }, { x: x(column), y: firstRow - (grid.rows[1].y - grid.rows[0].y) / 2 + 1 });

    const normal = await pixel(2);
    // A page widget can consume bubbling mouse movements while a drag is still
    // in progress. Selection must keep tracking the browser's pointer position.
    await tile.evaluate(node => {
      node.addEventListener('mousemove', event => event.stopPropagation());
    });
    await page.mouse.move(x(0), firstRow);
    await page.mouse.down();
    await page.mouse.move(x(4), firstRow, { steps: 12 });
    await expect.poll(() => pixel(2)).not.toEqual(normal);
    await page.mouse.up();
    await expect.poll(readClipboard).toBe('WRAP');
    await expect.poll(() => pixel(2)).not.toEqual(normal);

    await drag(x(12), firstRow, x(24), firstRow, 2);
    await expect.poll(readClipboard).toBe('alpha beta gamma');

    await resetClipboard();
    await page.mouse.move(x(0), firstRow);
    await page.evaluate(() => {
      window.addEventListener('mousemove', event => event.stopImmediatePropagation(), { capture: true, once: true });
    });
    await page.mouse.down();
    await page.mouse.move(x(4), firstRow);
    await page.mouse.up();
    await expect.poll(readClipboard).toBe('WRAP');

    await resetClipboard();
    await page.mouse.dblclick(x(3), secondWrap);
    await expect.poll(readClipboard).toBe(word);
    await resetClipboard();
    await page.mouse.click(x(3), firstWrap, { clickCount: 3 });
    await expect.poll(readClipboard).toBe(logical);
    await drag(x(3), firstWrap, x(3), secondWrap, 3);
    await expect.poll(readClipboard).toBe(whole);
    await drag(x(3), secondWrap, x(3), firstWrap, 3);
    await expect.poll(readClipboard).toBe(whole);
  } finally {
    for (const sessionId of [id, ...additional]) {
      expect((await request.delete(`/api/sessions/${sessionId}`)).ok()).toBe(true);
    }
  }
});
