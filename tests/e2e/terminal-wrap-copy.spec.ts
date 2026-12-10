import { test, expect } from '@playwright/test';
import path from 'node:path';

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
        const firstRowColumns = () => terminalRows.evaluate(rows => [...rows.children]
          .find(row => row.textContent?.startsWith('WRAP_BEGIN'))?.textContent?.length ?? 0);
        const originalColumns = await firstRowColumns();
        expect(originalColumns).toBeGreaterThan(0);

        await page.getByRole('button', { name: 'Display', exact: true }).click();
        const display = page.getByRole('dialog', { name: 'Terminal display' });
        await display.getByTitle('Decrease columns', { exact: true }).click();
        await display.getByRole('button', { name: 'Close terminal display' }).click();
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
      const geometry = await terminalRows.evaluate(element => {
        const rows = [...element.children];
        const first = rows.find(row => row.textContent?.startsWith('WRAP_BEGIN'));
        const last = rows.find(row => row.textContent?.startsWith('REAL_NEWLINE'));
        if (!first || !last) throw new Error('Missing logical line markers');
        const box = first.getBoundingClientRect(), end = last.getBoundingClientRect();
        return { x: box.x, y: box.y + box.height / 2, endY: end.y + end.height / 2,
          cellWidth: box.width / first.textContent!.length, columns: first.textContent!.length };
      });
      expect(geometry.columns).toBeLessThan(logical.length);
      await page.mouse.move(geometry.x + 1, geometry.y);
      await page.mouse.down();
      await page.mouse.move(geometry.x + geometry.cellWidth * 12 + 1, geometry.endY, { steps: 20 });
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
          await page.mouse.move(geometry.x + geometry.cellWidth * 5 + 1, geometry.y);
          await page.mouse.down();
          await page.mouse.move(geometry.x + geometry.cellWidth * 4 + 1, geometry.endY, { steps: 20 });
          await page.mouse.up();
          await expect.poll(clipboard).toBe(logical.slice(5) + '\nREAL');
        }
      }
    } finally { await request.delete(`/api/sessions/${id}`); }
  });
}

test('mouse selection follows words and complete logical lines across wraps', async ({ page, request }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const fixture = path.resolve(__dirname, 'terminal-wrap-fixture.mts');
  const result = await request.post('/api/sessions', { data: {
    transport: 'exec', hostname: 'localhost', username: 'wrap-selection',
    exec_command: `"${process.execPath}" "${fixture}" --selection-lines`,
  } });
  expect(result.ok()).toBe(true);
  const { id } = await result.json();
  try {
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
    await page.goto('/');
    const tile = page.getByTestId(`tile-cell-${id}`);
    const rows = tile.locator('.xterm-rows');
    await expect(rows).toContainText('WRAP_COPY_READY');
    await tile.locator('.xterm-helper-textarea').focus();
    await page.keyboard.press('Control+g');
    await expect(rows).toContainText('REAL_NEWLINE');

    const bounds = await rows.evaluate(element => {
      const lines = [...element.children];
      const first = lines.findIndex(row => row.textContent?.startsWith('WRAP_BEGIN'));
      const second = lines.findIndex(row => row.textContent?.startsWith('SECOND_LINE'));
      const end = lines.findIndex(row => row.textContent?.startsWith('REAL_NEWLINE'));
      if (first < 0 || second <= first + 1 || end <= second + 2) throw new Error('Expected two wrapped logical lines');
      const box = lines[first].getBoundingClientRect();
      const center = (row: number) => lines[row].getBoundingClientRect().y + box.height / 2;
      return { x: box.x, cellWidth: box.width / lines[first].textContent!.length,
        first: center(first), firstWrap: center(first + 1), secondWrap: center(second + 1) };
    });
    const readClipboard = () => page.evaluate(async () => (await navigator.clipboard.readText()).replace(/\r\n/g, '\n'));
    const resetClipboard = () => page.evaluate(() => navigator.clipboard.writeText('selection sentinel'));
    const x = (column: number) => bounds.x + bounds.cellWidth * column + 1;
    const word = 'b'.repeat(280);
    const whole = logical + '\nSECOND_LINE ' + word + ' TAIL';

    async function drag(fromX: number, fromY: number, toX: number, toY: number, clickCount: number) {
      await resetClipboard();
      if (clickCount === 3) await page.mouse.click(fromX, fromY, { clickCount: 2 });
      await page.mouse.move(fromX, fromY);
      await page.mouse.down({ clickCount });
      await page.mouse.move(toX, toY, { steps: 12 });
      await page.mouse.up({ clickCount });
    }

    await drag(x(0), bounds.first, x(4), bounds.first, 1);
    await expect.poll(readClipboard).toBe('WRAP');
    await resetClipboard();
    await page.mouse.dblclick(x(3), bounds.secondWrap);
    await expect.poll(readClipboard).toBe(word);
    await resetClipboard();
    await page.mouse.click(x(3), bounds.firstWrap, { clickCount: 3 });
    await expect.poll(readClipboard).toBe(logical);
    await drag(x(3), bounds.firstWrap, x(3), bounds.secondWrap, 3);
    await expect.poll(readClipboard).toBe(whole);
    await drag(x(3), bounds.secondWrap, x(3), bounds.firstWrap, 3);
    await expect.poll(readClipboard).toBe(whole);
  } finally {
    expect((await request.delete(`/api/sessions/${id}`)).ok()).toBe(true);
  }
});
