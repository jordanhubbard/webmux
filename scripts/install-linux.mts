#!/usr/bin/env node
// Publish a self-contained server before changing the service registration.
import assert from 'node:assert/strict';
import { createHash, randomBytes } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { renderService } from './render-service.mts';

export async function installRuntime(binary: string, prefix: string): Promise<string> {
  assert(path.isAbsolute(prefix), 'SERVER_INSTALL_ROOT must be absolute');
  const bytes = await fs.readFile(binary);
  const digest = createHash('sha256').update(bytes).digest('hex');
  const root = path.join(prefix, 'releases', `source-${digest}`);
  const executable = path.join(root, 'bin/webmux');
  await fs.mkdir(path.dirname(root), { recursive: true });
  const stage = await fs.mkdtemp(path.join(path.dirname(root), '.install-'));
  try {
    await fs.mkdir(path.join(stage, 'bin'));
    await fs.writeFile(path.join(stage, 'bin/webmux'), bytes, { mode: 0o755, flag: 'wx' });
    // Validate the copied artifact before publishing it or touching systemd.
    JSON.parse(execFileSync(path.join(stage, 'bin/webmux'), ['--build-info'], { encoding: 'utf8', timeout: 5000 }));
    try { await fs.rename(stage, root); }
    catch (error) {
      if (!['EEXIST', 'ENOTEMPTY'].includes((error as NodeJS.ErrnoException).code ?? '')) throw error;
      assert((await fs.readFile(executable)).equals(bytes), `Installed runtime differs: ${executable}`);
    }
  } finally { await fs.rm(stage, { recursive: true, force: true }); }
  return root;
}

async function writeAtomic(file: string, content: string): Promise<void> {
  await fs.mkdir(path.dirname(file), { recursive: true });
  const temporary = `${file}.${randomBytes(8).toString('hex')}.tmp`;
  try {
    await fs.writeFile(temporary, content, { mode: 0o600, flag: 'wx' });
    await fs.rename(temporary, file);
  } finally { await fs.rm(temporary, { force: true }); }
}

async function main(): Promise<void> {
  assert.equal(process.platform, 'linux');
  const [service, binary] = process.argv.slice(2);
  assert(service && binary, 'Usage: install-linux.mts SERVICE EXECUTABLE');
  const output = process.env.WEBMUX_SERVICE_OUTPUT;
  const home = process.env.WEBMUX_HOME;
  assert(output && path.isAbsolute(output), 'WEBMUX_SERVICE_OUTPUT must be absolute');
  assert(home && path.isAbsolute(home), 'WEBMUX_HOME must be absolute');
  const root = await installRuntime(binary, process.env.SERVER_INSTALL_ROOT ?? path.join(os.homedir(), '.local/lib/webmux'));
  const executable = path.join(root, 'bin/webmux');
  const source = process.env.WEBMUX_ROOT ?? path.resolve(import.meta.dirname, '../webmux');
  const template = await fs.readFile(path.join(source, 'service/webmux.service.native.template'), 'utf8');
  // Build-tool directories are temporary and must not enter the installed PATH.
  const repository = path.resolve(import.meta.dirname, '..');
  const searchPath = process.env.WEBMUX_SERVICE_PATH ?? (process.env.PATH ?? '/usr/bin:/bin').split(path.delimiter)
    .filter(entry => path.isAbsolute(entry) && ![repository, source].some(build => entry === build || entry.startsWith(`${build}/`)))
    .join(path.delimiter);
  const values = { root, home, executable, searchPath };
  const rendered = renderService(template, 'linux', values);
  // Set the root at exec time so a legacy EnvironmentFile cannot replace it.
  const override = renderService(`[Service]
Environment="WEBMUX_ROOT=__WEBMUX_DIR__"
WorkingDirectory=__WEBMUX_DIR__
ExecStart=
ExecStart=:/usr/bin/env -- "WEBMUX_ROOT=__WEBMUX_DIR__" "__WEBMUX_EXECUTABLE__"
`, 'linux', values);
  await fs.mkdir(path.join(home, 'logs'), { recursive: true });
  await writeAtomic(output, rendered);
  // Sort after the historical release overrides, preserving their other policy.
  await writeAtomic(path.join(`${output}.d`, '~webmux-install.conf'), override);
  execFileSync(process.execPath, [path.join(import.meta.dirname, 'install-systemd.mts'), service, executable, root], { stdio: 'inherit' });
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  try { await main(); }
  catch (error) { console.error(error instanceof Error ? error.message : error); process.exitCode = 1; }
}
