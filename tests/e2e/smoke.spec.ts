import { test, expect } from '@playwright/test';

test.describe('Health check', () => {
  test('API health endpoint returns ok', async ({ request }) => {
    const res = await request.get('/api/health');
    expect(res.ok()).toBe(true);
    const body = await res.json();
    expect(body.status).toBe('ok');
    expect(body.name).toBe('webmux');
  });

  test('auth status reports mode none', async ({ request }) => {
    const res = await request.get('/api/auth/status');
    expect(res.ok()).toBe(true);
    const body = await res.json();
    expect(body.mode).toBe('none');
  });
});

test.describe('UI loads', () => {
  test('serves index.html with correct title', async ({ page }) => {
    await page.goto('/');
    await expect(page).toHaveTitle('WebMux');
  });

  test('skips login in no-auth mode and shows workspace', async ({ page }) => {
    await page.goto('/');
    // Both panes render in DOM (one hidden via display:none); .first() picks the
    // active terminals pane which is always rendered first.
    await expect(page.locator('text=Click to add a session').first()).toBeVisible({ timeout: 10_000 });
  });

  test('top bar renders with logo and controls', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('text=Click to add a session').first()).toBeVisible({ timeout: 10_000 });

    await expect(page.locator('text=WebMux').first()).toBeVisible();
    await expect(page.locator('text=Type to All')).toBeVisible();
  });

  test('add cell defaults to local tmux', async ({ page }) => {
    await page.goto('/');
    // Both panes render add-cell-0-0; .first() targets the terminals pane.
    const addCell = page.getByTestId('add-cell-0-0').first();
    await expect(addCell).toBeVisible({ timeout: 10_000 });

    await addCell.click();
    const dialog = page.getByRole('dialog', { name: 'Connect to Host' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Localhost', exact: true })).toBeFocused();
    await expect(dialog.getByRole('combobox', { name: 'Coordinator' })).toHaveCount(0);
    await expect(dialog.getByText('New or one-time remote connection', { exact: true })).toBeVisible();
  });

  test('config endpoint returns valid app config', async ({ request }) => {
    // Auth mode is none, but config endpoint still needs a token for the
    // middleware to pass — in "none" mode, middleware lets everything through.
    const res = await request.get('/api/config');
    expect(res.ok()).toBe(true);
    const body = await res.json();
    expect(body.app).toBeDefined();
    expect(body.app.default_term).toBeDefined();
    expect(body.app.default_term.cols).toBe(80);
  });

  test('settings gear enables session transcript logging', async ({ page, request }) => {
    await page.goto('/');
    await expect(page.locator('text=Click to add a session').first()).toBeVisible({ timeout: 10_000 });

    await page.getByRole('button', { name: 'More', exact: true }).click();
    await page.getByRole('button', { name: 'Settings' }).click();
    const dialog = page.getByRole('dialog', { name: 'Settings' });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('checkbox', { name: /Log terminal sessions to disk/ }).check();
    await dialog.getByRole('button', { name: 'Save settings' }).click();
    await expect(dialog.getByText('Settings saved')).toBeVisible();

    const configRes = await request.get('/api/config');
    expect(configRes.ok()).toBe(true);
    expect((await configRes.json()).app.session_logging.enabled).toBe(true);

    const resetRes = await request.put('/api/config', {
      data: { app: { session_logging: { enabled: false } } },
    });
    expect(resetRes.ok()).toBe(true);
  });
  test('settings persists an idle timeout and can restore Never', async ({ page, request }) => {
    await page.goto('/');
    await page.getByRole('button', { name: 'More', exact: true }).click();
    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    let dialog = page.getByRole('dialog', { name: 'Settings' });
    await dialog.getByLabel('Idle session timeout', { exact: true }).selectOption('custom');
    await dialog.getByLabel('Idle timeout (minutes)', { exact: true }).fill('45');
    await dialog.getByRole('button', { name: 'Save settings' }).click();
    await expect(dialog.getByText('Settings saved')).toBeVisible();
    expect((await (await request.get('/api/config')).json()).app.session_timeout.idle_minutes).toBe(45);
    for (const invalid of [-1, 1.5, 10081, '45']) {
      expect((await request.put('/api/config', { data: { app: { session_timeout: { idle_minutes: invalid } } } })).status()).toBe(400);
    }
    expect((await (await request.get('/api/config')).json()).app.session_timeout.idle_minutes).toBe(45);
    await dialog.getByRole('button', { name: 'Close settings' }).click();
    await page.reload();
    await page.getByRole('button', { name: 'More', exact: true }).click();
    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    dialog = page.getByRole('dialog', { name: 'Settings' });
    await expect(dialog.getByLabel('Idle timeout (minutes)', { exact: true })).toHaveValue('45');
    await dialog.getByLabel('Idle session timeout', { exact: true }).selectOption('never');
    await dialog.getByRole('button', { name: 'Save settings' }).click();
    await expect(dialog.getByText('Settings saved')).toBeVisible();
    expect((await (await request.get('/api/config')).json()).app.session_timeout.idle_minutes).toBe(0);
  });

  test('idle browser sign-out preserves the server terminal (synthetic login view)', async ({ page, request }) => {
    // The shared fixture intentionally uses auth:none. Intercept only the view's
    // identity to exercise App wiring; this does not qualify server authentication.
    await page.route('**/api/auth/status', route => route.fulfill({ json: { mode: 'local', bootstrap_required: false } }));
    await page.route('**/api/auth/me', route => route.fulfill({ json: { username: 'local', admin: true } }));
    await page.addInitScript(() => localStorage.setItem('webmux_token', `fixture.${btoa(JSON.stringify({ sub: 'local', exp: Math.floor(Date.now() / 1000) + 28800 }))}.fixture`));
    const created = await request.post('/api/sessions', { data: { transport: 'local', cols: 80, rows: 24 } });
    expect(created.ok()).toBe(true);
    const session = await created.json();
    try {
      expect((await request.put('/api/config', { data: { app: { session_timeout: { idle_minutes: 1 } } } })).ok()).toBe(true);
      await page.clock.install();
      await page.goto('/');
      await expect(page.getByTestId(`tile-cell-${session.id}`)).toBeVisible();
      await page.clock.fastForward(60_001);
      await expect(page.getByRole('button', { name: 'Sign In', exact: true })).toBeVisible();
      expect(await page.evaluate(() => localStorage.getItem('webmux_token'))).toBeNull();
      const sessions = await (await request.get('/api/sessions')).json();
      expect(sessions.some((item: { id: string }) => item.id === session.id)).toBe(true);
    } finally {
      expect((await request.put('/api/config', { data: { app: { session_timeout: { idle_minutes: 0 } } } })).ok()).toBe(true);
      await request.delete(`/api/sessions/${session.id}`);
    }
  });

});
