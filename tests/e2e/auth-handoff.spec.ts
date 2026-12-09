import { test, expect } from '@playwright/test';
import http from 'node:http';
import { existsSync, readFileSync, writeFileSync, rmSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { browserTestHome } from '../../webmux/scripts/browser-test-home.mts';

test.use({ trace: 'retain-on-failure', screenshot: 'only-on-failure' });

for (const mode of ['device', 'callback']) {
  test(`session sign-in completes ${mode} flow in viewer browser and originating CLI`, async ({ page, request }, testInfo) => {
    test.skip(process.platform === 'win32', 'Fixture runs in a local tmux shell');
    test.setTimeout(90_000);
    let approved = false;
    const identity = http.createServer((req, res) => {
      const url = new URL(req.url!, 'http://localhost');
      res.setHeader('Content-Type', 'text/html');
      if (url.pathname.endsWith('/token')) { res.end(JSON.stringify({ approved })); return; }
      if (url.pathname === '/approve') {
        approved = url.searchParams.get('code') === 'FIXTURE-1234';
        res.end('Return to WebMux'); return;
      }
      const callback = url.searchParams.get('redirect_uri');
      if (callback) {
        res.end(`<a href="${callback}?state=fixture-state&code=fixture-code">Approve sign-in</a>`);
      } else {
        res.end('<form action="/approve"><input name="code" aria-label="Device code"><button>Approve sign-in</button></form>');
      }
    });
    await new Promise<void>(resolve => identity.listen(0, '127.0.0.1', resolve));
    const port = (identity.address() as { port: number }).port;
    // Use a real provider-shaped HTTPS URL intercepted only at the browser for
    // device flow. The CLI polls the fixture's separate HTTP token endpoint.
    const identityURL = `http://127.0.0.1:${port}/authorize`;
    const created = await request.post('/api/sessions', { data: { transport: 'local', cols: 100, rows: 30 } });
    expect(created.ok()).toBe(true);
    const session = await created.json();
    const config = path.join(browserTestHome(__dirname), `auth-${session.id}.json`);
    const observations = path.join(browserTestHome(__dirname), `auth-phases-${session.id}.jsonl`);
    const viewerPhases: Record<string, unknown>[] = [];
    const viewerInput = { frames: 0, bytes: 0, firstAt: 0, lastAt: 0 };
    const observe = (phase: string, fields: Record<string, unknown> = {}) => {
      if (viewerPhases.length < 256) viewerPhases.push({ phase, at: Date.now(), ...fields });
    };
    // Observe the original path without sending input, adding waits or recording
    // frame payloads (which may contain a URL or authentication material).
    page.on('websocket', socket => {
      if (new URL(socket.url()).pathname !== `/api/term/${session.id}`) return;
      observe('viewer-socket-created');
      socket.on('framesent', frame => {
        try {
          const message = JSON.parse(frame.payload.toString());
          if (message.type === 'input') {
            viewerInput.frames++;
            viewerInput.bytes += Buffer.byteLength(message.data ?? '');
            viewerInput.lastAt = Date.now();
            viewerInput.firstAt ||= viewerInput.lastAt;
          }
        } catch { /* Non-JSON frames cannot establish a protocol phase. */ }
      });
      socket.on('framereceived', frame => {
        try {
          const message = JSON.parse(frame.payload.toString());
          if (message.type === 'status') observe('viewer-status', { state: message.state });
          if (message.type === 'browser_open') observe('viewer-browser-request');
          if (message.type === 'input_error') observe('viewer-input-error');
        } catch { /* Preserve the original test's protocol handling. */ }
      });
      socket.on('close', () => observe('viewer-socket-closed'));
    });
    let callbackURL = '';
    try {
      writeFileSync(config, JSON.stringify({ identity: identityURL, mode, observations, verification: mode === 'device' ? 'https://github.com/login/device' : undefined }), { mode: 0o600 });
      if (mode === 'device') {
        await page.context().route('https://github.com/login/device', async route => {
          const response = await request.get(identityURL);
          await route.fulfill({ contentType: 'text/html', body: (await response.text()).replace('action="/approve"', `action="http://127.0.0.1:${port}/approve"`) });
        });
      } else {
        // Simulate a viewer on another computer: its localhost cannot reach the
        // CLI listener. Only the subsequent WebMux relay may deliver the code.
        await page.context().route(/http:\/\/127\.0\.0\.1:\d+\/callback\?/, route => {
          callbackURL = route.request().url(); return route.abort('connectionrefused');
        });
      }
      await page.goto('/');
      const tile = page.getByTestId(`tile-cell-${session.id}`);
      await tile.locator('.xterm-helper-textarea').focus();
      const quote = (value: string) => "'" + value.replaceAll("'", "'\\''") + "'";
      await page.keyboard.type([process.execPath, path.resolve(__dirname, 'auth-handoff-fixture.mts'), config].map(quote).join(' '));
      await page.keyboard.press('Enter');
      observe('viewer-command-entered');
      const panel = tile.getByRole('region', { name: `Sign-in for ${session.title}` });
      await expect(panel).toBeVisible();
      observe('viewer-panel-visible');
      await expect(page.getByAltText('Interactive remote browser viewport')).toHaveCount(0);
      // Pending helper requests survive a viewer reload until explicit dismissal.
      await page.reload();
      await expect(panel).toBeVisible();
      if (mode === 'callback') await panel.getByRole('button', { name: 'Prepare callback relay' }).click();
      const popupPromise = page.waitForEvent('popup');
      await panel.getByRole('link', { name: 'Continue in this browser' }).click();
      const popup = await popupPromise;
      if (mode === 'device') await popup.getByRole('textbox', { name: 'Device code' }).fill('FIXTURE-1234');
      await popup.getByText('Approve sign-in', { exact: true }).click();
      if (mode === 'callback') {
        await expect.poll(() => callbackURL).toContain('code=fixture-code');
        await expect(tile.locator('.xterm-rows')).not.toContainText('CLI_AUTHENTICATED_ON_ORIGINATING_HOST');
        await panel.getByRole('textbox', { name: 'Final callback URL' }).fill(callbackURL.replace('fixture-state', 'wrong-state'));
        await panel.getByRole('button', { name: 'Deliver callback' }).click();
        await expect(panel.getByRole('alert')).toContainText('must match');
        await panel.getByRole('textbox', { name: 'Final callback URL' }).fill(callbackURL);
        await panel.getByRole('button', { name: 'Deliver callback' }).click();
        await expect(panel.getByRole('status')).toContainText('Callback delivered');
      }
      await expect(tile.locator('.xterm-rows')).toContainText('CLI_AUTHENTICATED_ON_ORIGINATING_HOST');
      await popup.close();
      await panel.getByRole('button', { name: 'Dismiss sign-in' }).click();
      await page.reload();
      await expect(panel).toHaveCount(0);
    } finally {
      // Take the snapshot before destroying the original session/CLI. A passing
      // observation is not a repair of any earlier failed native execution.
      const cliPhases = existsSync(observations) ? readFileSync(observations, 'utf8') : '';
      rmSync(config, { force: true });
      await request.delete(`/api/sessions/${session.id}`);
      try { execFileSync('tmux', ['kill-session', '-t', `webmux-${session.id}`]); } catch { /* exited */ }
      rmSync(observations, { force: true });
      await new Promise<void>(resolve => identity.close(() => resolve()));
      const phaseArtifact = testInfo.outputPath('auth-handoff-phases.json');
      writeFileSync(phaseArtifact, JSON.stringify({ viewerPhases, viewerInput, cliPhases }, null, 2));
      await testInfo.attach('auth-handoff-phases', { path: phaseArtifact, contentType: 'application/json' });
    }
  });
}
