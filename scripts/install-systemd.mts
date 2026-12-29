#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import { readFileSync, realpathSync, readlinkSync, statSync } from 'node:fs';
import { isAbsolute } from 'node:path';
import { performance } from 'node:perf_hooks';
import { setTimeout } from 'node:timers/promises';

function run(command: string, args: string[], timeout = 5000): string {
  try {
    return execFileSync(command, args, { encoding: 'utf8', timeout, stdio: ['ignore', 'pipe', 'pipe'] }).trim();
  } catch (error) {
    const result = error as Error & { stderr?: string };
    throw new Error(`${command} ${args.join(' ')}: ${result.stderr?.trim() || result.message}`);
  }
}

function systemctl(args: string[], timeout?: number): string {
  return run('systemctl', ['--user', ...args], timeout);
}

const manager = 'org.freedesktop.systemd1';
function bus(args: string[]): unknown[] {
  return JSON.parse(run('busctl', ['--user', '--json=short', ...args])).data;
}

function verifyExecStart(service: string, expected: string, rootSetting: string): void {
  const [unit] = bus(['call', manager, '/org/freedesktop/systemd1', `${manager}.Manager`, 'LoadUnit', 's', service]) as [string];
  // Read the structured property to preserve argv boundaries in paths with
  // spaces. `systemctl show` flattens argv into a single human-readable string.
  const commands = bus(['get-property', manager, unit, `${manager}.Service`, 'ExecStart']) as [string, string[]][];
  const [command, args] = commands[0] ?? [];
  const executable = command === '/usr/bin/env' && args?.[1] === '--' && args[2] === rootSetting ? args[3] : undefined;
  if (commands.length === 1 && executable && isAbsolute(executable)) {
    try { if (realpathSync(executable) === expected) return; } catch { /* Report stale or missing paths below. */ }
  }
  const sources = systemctl(['show', '-p', 'FragmentPath', '-p', 'DropInPaths', service]);
  throw new Error(`Cannot verify ${service}: effective ExecStart must launch ${JSON.stringify(expected)} with ${JSON.stringify(rootSetting)}.\n` +
    `${sources}\n` +
    `Inspect the unit and overrides with: systemctl --user cat ${service}\n` +
    'A later override is superseding the installer runtime drop-in; inspect its ordering before retrying.');
}

async function install(service: string, binary: string, root: string): Promise<void> {
  const expected = realpathSync(binary);
  const expectedDirectory = realpathSync(root);
  const rootSetting = `WEBMUX_ROOT=${root}`;
  const artifact = statSync(expected, { bigint: true });
  const build = JSON.parse(run(expected, ['--build-info'])) as { revision: string | null; modified: boolean | null };
  systemctl(['daemon-reload'], 0);
  verifyExecStart(service, expected, rootSetting);
  systemctl(['stop', service], 0);
  systemctl(['enable', '--now', service], 0);
  verifyExecStart(service, expected, rootSetting);

  const deadline = performance.now() + 10000;
  let observed = 'no active main process';
  let previousPID = '';
  let since = 0;
  while (performance.now() < deadline) {
    const state = systemctl(['show', '-p', 'ActiveState', '-p', 'MainPID', service]);
    const pid = /^MainPID=([1-9][0-9]*)$/m.exec(state)?.[1] ?? '';
    let matches = false;
    observed = state.replaceAll('\n', ', ');
    if (pid && /^ActiveState=active$/m.test(state)) {
      const proc = `/proc/${pid}`;
      const exe = `${proc}/exe`;
      try {
        const running = statSync(exe, { bigint: true });
        // The path alone can look right when the old inode is still running
        // after an atomic binary replacement. Match the file Linux executed.
        matches = running.dev === artifact.dev && running.ino === artifact.ino;
        if (!matches) observed += `, executable=${JSON.stringify(readlinkSync(exe))}`;
        else {
          const directory = readlinkSync(`${proc}/cwd`);
          const hasRoot = readFileSync(`${proc}/environ`, 'utf8').split('\0').includes(rootSetting);
          matches = directory === expectedDirectory && hasRoot;
          if (!matches) observed += `, working directory=${JSON.stringify(directory)}, installed WEBMUX_ROOT=${hasRoot}`;
        }
      } catch (error) {
        matches = false;
        observed += `, ${error instanceof Error ? error.message : error}`;
      }
    }
    if (!matches) previousPID = '';
    else if (pid !== previousPID) {
      previousPID = pid;
      since = performance.now();
    } else if (performance.now() - since >= 1000) {
      const revision = build.revision ?? 'unavailable';
      console.log(`Verified ${service} (PID ${pid}) runs ${JSON.stringify(expected)} [source revision: ${revision}${build.modified ? ', modified' : ''}].`);
      return;
    }
    await setTimeout(200);
  }
  throw new Error(`Could not verify ${service} is running ${JSON.stringify(expected)} from ${JSON.stringify(expectedDirectory)} with ${JSON.stringify(rootSetting)} (${observed}).\n` +
    `Inspect the loaded unit with: systemctl --user cat ${service}\n` +
    `Check the service state with: systemctl --user status ${service}`);
}

const [service, binary, root] = process.argv.slice(2);
try {
  if (!service || !binary || !root) throw new Error('Usage: install-systemd.mts SERVICE EXECUTABLE RUNTIME_ROOT');
  await install(service, binary, root);
} catch (error) {
  console.error(error instanceof Error ? error.message : error);
  process.exitCode = 1;
}
