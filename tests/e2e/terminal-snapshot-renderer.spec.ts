import { expect, test } from '@playwright/test';

test('an existing native session restores through its negotiated snapshot renderer', async ({ page, request }) => {
  const created = await request.post('/api/sessions', {
    data: { transport: 'exec', hostname: 'localhost', username: 'snapshot-renderer', exec_command: 'sleep 30' },
  });
  expect(created.ok()).toBe(true);
  const { id } = await created.json();
  const offered: string[] = [];
  const inputs: string[] = [];
  let output: ((data: string) => void) | undefined;
  const required = 'webmux-xterm-state-v2';
  const token = 'a'.repeat(32);
  const refusal = 'Reload WebMux to restore this terminal; the existing job is still running';
  const packet = '\x1b]7777;webmux.replay.v2;' + token + ';eyJ1IjoyLCJyIjoiWiJ9\x07';
  const viewerPath = new RegExp('/api/term/' + id);
  try {
    await page.routeWebSocket(viewerPath, socket => {
      const profile = new URL(socket.url()).searchParams.get('snapshot_profile') ?? '';
      offered.push(profile);
      if (profile !== required) {
        socket.send(JSON.stringify({ type: 'error', message: refusal }));
        socket.close({ code: 1008, reason: refusal });
        return;
      }
      socket.send(JSON.stringify({
        type: 'status', state: 'connected', viewer_id: 'snapshot-viewer',
        snapshot_profile: required, snapshot_token: token,
      }));
      output = data => socket.send(JSON.stringify({ type: 'output', data }));
      output('\x1b[2J\x1b[HPROFILE READY Z' + packet + '\x1b[2b');
      socket.onMessage(raw => {
        const message = JSON.parse(raw.toString());
        if (message.type === 'input' && message.data !== '\x1b[I' && message.data !== '\x1b[O') {
          inputs.push(message.data);
        }
      });
    });
    await page.goto('/');
    const tile = page.getByTestId('tile-cell-' + id);
    await expect(tile.locator('.xterm-rows')).toContainText('PROFILE READY ZZZ');
    await expect(tile.locator('.ghostty-screen')).toHaveCount(0);
    expect(offered).toEqual(['', required]);
    expect(inputs).toEqual([]);

    const rows = tile.locator('.xterm-rows');
    const history = 'ALTERNATE OLD\r\n' + 'scrolled output\r\n'.repeat(160);
    output?.('\x1b[?1049h\x1b[H' + history + '\x1b[2J\x1b[HALTERNATE LIVE');
    await expect(rows).toContainText('ALTERNATE LIVE');
    await expect(rows).not.toContainText('ALTERNATE OLD');
    await tile.locator('.xterm-screen').hover();
    await page.mouse.wheel(0, -10000);
    await expect(rows).toContainText('ALTERNATE OLD');
    expect(inputs).toEqual([]);
    await page.mouse.wheel(0, 10000);
    await expect(rows).toContainText('ALTERNATE LIVE');

    output?.('\x1b[3J');
    await page.mouse.wheel(0, -10000);
    await expect(rows).toContainText('ALTERNATE LIVE');
    await expect(rows).not.toContainText('ALTERNATE OLD');
    expect(inputs).toEqual([]);

    await tile.locator('.xterm-helper-textarea').focus();
    await page.keyboard.type('P');
    await expect.poll(() => inputs).toEqual(['P']);
    expect(offered).toEqual(['', required]);
  } finally {
    expect((await request.delete('/api/sessions/' + id)).ok()).toBe(true);
  }
});

test('typing continues in order while the snapshot renderer loads', async ({ page, request }) => {
  const created = await request.post('/api/sessions', {
    data: { transport: 'exec', hostname: 'localhost', username: 'snapshot-input', exec_command: 'sleep 30' },
  });
  expect(created.ok()).toBe(true);
  const { id } = await created.json();
  let releaseSnapshotChunk!: () => void;
  const snapshotChunk = new Promise<void>(resolve => { releaseSnapshotChunk = resolve; });
  const required = 'webmux-xterm-state-v2';
  const refusal = 'Reload WebMux to restore this terminal; the existing job is still running';
  const received: string[] = [];
  let refuse: (() => void) | undefined;
  try {
    await page.route(/\/assets\/WindowsSnapshotTerminal-[^/]+\.js$/, async route => {
      await snapshotChunk;
      await route.continue();
    });
    await page.routeWebSocket(new RegExp('/api/term/' + id), socket => {
      const profile = new URL(socket.url()).searchParams.get('snapshot_profile');
      if (profile !== required) {
        refuse = () => socket.close({ code: 1008, reason: refusal });
        return;
      }
      socket.onMessage(raw => {
        const message = JSON.parse(raw.toString());
        if (message.type === 'input' && message.data !== '\x1b[I' && message.data !== '\x1b[O') {
          received.push(message.data);
        }
      });
      socket.send(JSON.stringify({
        type: 'status', state: 'connected', viewer_id: 'snapshot-input',
        snapshot_profile: required, snapshot_token: 'b'.repeat(32),
      }));
    });
    await page.goto('/');
    const tile = page.getByTestId('tile-cell-' + id);
    await expect.poll(() => Boolean(refuse)).toBe(true);
    const input = tile.locator('.xterm-helper-textarea');
    await input.focus();
    await page.keyboard.type('before-');
    refuse?.();

    const loading = tile.getByRole('status').and(tile.getByText('Opening terminal…', { exact: true }));
    await expect(loading).toBeVisible();
    await expect(input).toBeFocused();
    await page.keyboard.type('during-');
    releaseSnapshotChunk();
    await page.keyboard.type('after', { delay: 20 });
    await page.keyboard.press('Enter');
    await expect.poll(() => received.join('')).toBe('before-during-after\r');
  } finally {
    releaseSnapshotChunk();
    expect((await request.delete('/api/sessions/' + id)).ok()).toBe(true);
  }
});
