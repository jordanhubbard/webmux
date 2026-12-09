import { defineConfig } from '@playwright/test';
import path from 'path';
import { selectBrowserTestHome } from './scripts/browser-test-home.mts';

const TEST_PORT = Number(process.env.WEBMUX_E2E_PORT || 18080);
const WEBMUX_DIR = path.resolve(__dirname);
const CHROMIUM_EXECUTABLE = process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH;
const SCREEN_REPLAY_ONLY = process.env.WEBMUX_SCREEN_REPLAY_ONLY === '1';
const VISUAL_PARITY = process.env.WEBMUX_VISUAL_PARITY === '1';
const TEST_HOME = SCREEN_REPLAY_ONLY ? undefined : selectBrowserTestHome(path.resolve(__dirname, '../tests/e2e'), process.platform === 'win32');

export default defineConfig({
  testDir: '../tests/e2e',
  testMatch: SCREEN_REPLAY_ONLY ? 'screen-replay.spec.ts' : '*.spec.ts',
  testIgnore: '**/*.native.spec.ts',
  timeout: 30_000,
  retries: 0,
  workers: 1,
  reporter: [['list']],
  snapshotPathTemplate: '{testDir}/.visual-baseline/{platform}/{arg}{ext}',
  use: {
    baseURL: `http://localhost:${TEST_PORT}`,
    headless: true,
  },
  projects: [
    {
      name: 'chromium',
      use: {
        browserName: 'chromium',
        launchOptions: {
          chromiumSandbox: true,
          // Permit the actual-runtime sandbox argument admission check.
          args: ['--enable-automation'],
          ...(CHROMIUM_EXECUTABLE ? { executablePath: CHROMIUM_EXECUTABLE } : {}),
          // Partial raster reuse in Chromium 145 can change rounded-border
          // channels between identical runs. Render whole tiles for this exact
          // comparison; ordinary browser workflow tests keep default rendering.
          ...(VISUAL_PARITY ? { args: ['--enable-automation', '--disable-gpu', '--force-color-profile=srgb', '--disable-partial-raster'] } : {}),
        },
      },
    },
  ],
  webServer: TEST_HOME === undefined ? undefined : {
    command: 'node ../tests/e2e/start-server.mts',
    port: TEST_PORT,
    cwd: WEBMUX_DIR,
    reuseExistingServer: false,
    timeout: 120_000,
    env: {
      WEBMUX_ROOT: WEBMUX_DIR,
      WEBMUX_HOME: TEST_HOME,
      WEBMUX_E2E_TEST_HOME: TEST_HOME,
      HTTP_PORT: String(TEST_PORT),
      NODE_ENV: 'test',
      NODE_OPTIONS: '--no-deprecation',
    },
  },
});
