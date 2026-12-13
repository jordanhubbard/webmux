import { test, expect } from '@playwright/test';
import path from 'node:path';

test('text typed while the terminal engine loads reaches the original PTY in order', async ({ page, request }) => {
  const created = await request.post('/api/sessions', { data: {
    transport: 'exec', hostname: 'localhost', username: 'startup-input-test',
    exec_command: `"${process.execPath}" "${path.resolve(__dirname, 'clipboard-terminal-fixture.mts')}"`,
  } });
  expect(created.ok()).toBe(true);
  const { id } = await created.json() as { id: string };
  let allowEngine!: () => void;
  const held = new Promise<void>(resolve => { allowEngine = resolve; });
  await page.route('**/wasm/ghostty-vt.wasm', async route => {
    await held;
    await route.continue();
  });
  try {
    await page.goto('/', { waitUntil: 'domcontentloaded' });
    const tile = page.getByTestId(`tile-cell-${id}`);
    const input = tile.getByRole('textbox', { name: 'Terminal input', exact: true });
    const rows = tile.locator('.xterm-rows');
    await input.focus();
    await page.keyboard.type('pre');
    await page.keyboard.press('Enter');
    allowEngine();
    await expect(rows).toContainText('CLIPBOARD_READY');
    await page.keyboard.type('fix');
    await page.keyboard.press('Enter');
    await expect.poll(async () => {
      const text = await rows.innerText();
      return Buffer.from([...text.matchAll(/INPUT_HEX:([0-9a-f]+);/g)].map(match => match[1]).join(''), 'hex').toString();
    }).toBe('pre\rfix\r');
  } finally {
    allowEngine();
    await page.unrouteAll({ behavior: 'ignoreErrors' });
    expect((await request.delete(`/api/sessions/${id}`)).ok()).toBe(true);
  }
});
