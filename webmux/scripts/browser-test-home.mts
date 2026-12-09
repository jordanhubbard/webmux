import fs from 'node:fs';
import path from 'node:path';
import { randomUUID } from 'node:crypto';

export function browserTestHome(fixturesDirectory: string, env = process.env): string {
  return env.WEBMUX_E2E_TEST_HOME ?? path.join(fixturesDirectory, '.test-home');
}

export function selectBrowserTestHome(fixturesDirectory: string, windows: boolean, env = process.env): string {
  const selected = windows
    ? env.WEBMUX_E2E_TEST_HOME ?? path.join(fixturesDirectory, '.test-home-retained', randomUUID())
    : path.join(fixturesDirectory, '.test-home');
  env.WEBMUX_E2E_TEST_HOME = selected;
  return selected;
}

export function prepareBrowserTestHome(home: string, windows: boolean): void {
  if (!windows) fs.rmSync(home, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  fs.mkdirSync(path.dirname(home), { recursive: true, mode: 0o700 });
  // An unconfirmed Windows provider can still own paths in its original home.
  // Exclusive allocation refuses collisions without moving an earlier home.
  fs.mkdirSync(home, { mode: 0o700 });
}
