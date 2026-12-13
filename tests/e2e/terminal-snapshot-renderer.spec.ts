import { expect, test } from '@playwright/test';

test('an existing native session restores through its negotiated snapshot renderer', async ({ page, request }) => {
  const created = await request.post('/api/sessions', {
    data: { transport: 'exec', hostname: 'localhost', username: 'snapshot-renderer', exec_command: 'sleep 30' },
  });
  expect(created.ok()).toBe(true);
  const { id } = await created.json();
  const offered: string[] = [];
  const inputs: string[] = [];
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
      socket.send(JSON.stringify({
        type: 'output', data: '\x1b[2J\x1b[HPROFILE READY Z' + packet + '\x1b[2b',
      }));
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
    await tile.locator('.xterm-helper-textarea').focus();
    await page.keyboard.type('P');
    await expect.poll(() => inputs).toEqual(['P']);
    expect(offered).toEqual(['', required]);
  } finally {
    expect((await request.delete('/api/sessions/' + id)).ok()).toBe(true);
  }
});
