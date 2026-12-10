import path from 'node:path';
import { createRequire } from 'node:module';
import { spawnSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { selectBrowserCompanion, preflightBrowserCompanion, needsCompanionPreflight } from './browser-companion-preflight.mts';
import { runWithPrivateTmux } from './private-test-tmux.mts';
import { withPrivateBrowserKeyring } from './private-browser-keyring.mts';
import { canIsolatePlaywrightFiles, isolatedPlaywrightRuns, withPlaywrightOutput } from './playwright-runs.mts';
import { selectPlaywrightPort } from './playwright-port.mts';

const require = createRequire(import.meta.url);

const webmuxDir = path.resolve(import.meta.dirname, '..');
const nodeModules = path.join(webmuxDir, 'node_modules');
const playwrightCli = require.resolve('@playwright/test/cli', { paths: [webmuxDir] });
const args = process.argv.slice(2);
const childEnv: NodeJS.ProcessEnv = {
  ...process.env,
  NODE_PATH: [nodeModules, process.env.NODE_PATH].filter(Boolean).join(path.delimiter),
};

// Refuse an unusable default-application companion before fixture allocation.
// Freeze the selected executable for every child; never silently substitute it.
if (process.platform === 'linux' && needsCompanionPreflight(args, webmuxDir)) {
  const selection = selectBrowserCompanion(childEnv);
  console.error('Browser companion preflight:', JSON.stringify(await preflightBrowserCompanion(selection)));
  childEnv.WEBMUX_BROWSER_EXECUTABLE = selection.executablePath;
}

// Default application runs own an OS-selected endpoint, shared consistently by
// config discovery, browser baseURL and every per-file child. Custom configs and
// metadata-only/screen-only runs keep their existing listener-free behavior.
if (needsCompanionPreflight(args, webmuxDir) && childEnv.WEBMUX_SCREEN_REPLAY_ONLY !== '1') {
  const selection = await selectPlaywrightPort(childEnv);
  childEnv.WEBMUX_E2E_PORT = String(selection.port);
  console.error('Browser fixture port:', JSON.stringify(selection));
}

// The suite shares one client address. Give each discovered file a fresh server
// so unrelated browser workflows cannot exhaust its production request budget.
// Every invocation owns a directory, so a later focused/visual run cannot clear
// earlier per-file receipts before CI uploads them. Explicit --output wins.
const outputRoot = path.join('test-results', `run-${randomUUID()}`);
let runs = [withPlaywrightOutput(args, outputRoot)];
if (canIsolatePlaywrightFiles(args)) {
  const discovery = spawnSync(process.execPath, [playwrightCli, 'test', '--list', '--reporter=json', ...args], {
    cwd: webmuxDir, env: childEnv, encoding: 'utf8', timeout: 60_000, maxBuffer: 8 << 20,
  });
  if (discovery.error) throw discovery.error;
  if (discovery.status !== 0) throw new Error(`Playwright discovery failed (${discovery.status}): ${discovery.stderr.slice(-4000)}`);
  runs = isolatedPlaywrightRuns(JSON.parse(discovery.stdout), outputRoot);
}
let exitCode = 0;
for (const runArgs of runs) {
  const run = (env: NodeJS.ProcessEnv) => runWithPrivateTmux(
    process.execPath,
    [playwrightCli, 'test', ...runArgs],
    { cwd: webmuxDir, env },
  );
  const status = process.platform === 'linux' && needsCompanionPreflight(runArgs, webmuxDir)
    ? await withPrivateBrowserKeyring(childEnv, run) : await run(childEnv);
  if (status !== 0) exitCode = status;
  if (status === 130 || status === 143) break;
}
process.exitCode = exitCode;
