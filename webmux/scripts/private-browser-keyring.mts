import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { randomBytes } from 'node:crypto';
import { spawn, spawnSync, type ChildProcess } from 'node:child_process';
import { setTimeout as delay } from 'node:timers/promises';

// Anonymous Linux browser fixtures must not depend on the operator's desktop
// unlock prompt. Use a real encrypted Secret Service on a separate session bus;
// the production browser allocator and its key-storage/protection flags stay as-is.
export function privateKeyringEnvironment(env: NodeJS.ProcessEnv, directory: string): NodeJS.ProcessEnv {
  const result = { ...env };
  const originalCacheHome = env.XDG_CACHE_HOME || path.join(env.HOME || os.homedir(), '.cache');
  const originalConfigHome = env.XDG_CONFIG_HOME || path.join(env.HOME || os.homedir(), '.config');
  for (const name of Object.keys(result)) {
    if (name.startsWith('DBUS_') || name.startsWith('GNOME_KEYRING_')
      || ['SESSION_MANAGER', 'DESKTOP_STARTUP_ID', 'KDE_FULL_SESSION', 'KDE_SESSION_VERSION'].includes(name)) delete result[name];
  }
  return {
    ...result,
    // Playwright resolves its default browser registry from XDG_CACHE_HOME.
    // Keep the already installed engines when isolating OS credential state.
    // Explicit paths (including hermetic "0") retain their original meaning.
    PLAYWRIGHT_BROWSERS_PATH: env.PLAYWRIGHT_BROWSERS_PATH
      || path.join(originalCacheHome, 'ms-playwright'),
    // Each application file builds its server fixture. Moving Go's implicit
    // cache would discard those compiled packages after every private vault.
    GOCACHE: env.GOCACHE || path.join(originalCacheHome, 'go-build'),
    // Go may launch a telemetry sidecar after its command exits. Preserve its
    // original store and mode rather than redirecting it into this owned vault.
    TEST_TELEMETRY_DIR: env.TEST_TELEMETRY_DIR || path.join(originalConfigHome, 'go', 'telemetry'),
    XDG_DATA_HOME: path.join(directory, 'data'),
    XDG_CONFIG_HOME: path.join(directory, 'config'),
    XDG_CACHE_HOME: path.join(directory, 'cache'),
    XDG_RUNTIME_DIR: path.join(directory, 'runtime'),
    TMPDIR: path.join(directory, 'tmp'),
    GNOME_KEYRING_CONTROL: path.join(directory, 'control'),
    XDG_CURRENT_DESKTOP: 'GNOME',
  };
}

async function stopOwnedProcess(child: ChildProcess | undefined): Promise<void> {
  if (!child || child.exitCode !== null || child.signalCode !== null || !child.pid) return;
  const exited = new Promise<void>(resolve => child.once('exit', () => resolve()));
  child.kill('SIGTERM');
  let timer: NodeJS.Timeout | undefined;
  try {
    await Promise.race([exited, new Promise<void>(resolve => { timer = setTimeout(resolve, 5000); })]);
    if (child.exitCode === null && child.signalCode === null) {
      child.kill('SIGKILL');
      await exited;
    }
  } finally { clearTimeout(timer); }
}

export async function withPrivateBrowserKeyring<T>(
  env: NodeJS.ProcessEnv,
  run: (privateEnv: NodeJS.ProcessEnv) => Promise<T>,
): Promise<T> {
  // Allow room for Chromium's singleton socket beneath the private TMPDIR.
  // Linux reserves one of the 108 pathname bytes for the terminator.
  const prefix = path.join(path.resolve(os.tmpdir()), 'wm-keyring-');
  const browserSocket = path.join(prefix + 'XXXXXX', 'tmp', 'com.google.Chrome.XXXXXX', 'SingletonSocket');
  const directory = fs.mkdtempSync(Buffer.byteLength(browserSocket) < 108 ? prefix : '/tmp/wm-keyring-');
  fs.chmodSync(directory, 0o700);
  let bus: ChildProcess | undefined, keyring: ChildProcess | undefined;
  let admitted = false;
  let interrupted = false;
  const interrupt = () => { interrupted = true; };
  process.on('SIGINT', interrupt);
  process.on('SIGTERM', interrupt);
  try {
    for (const name of ['data', 'config', 'cache', 'runtime', 'tmp', 'control', 'services']) {
      fs.mkdirSync(path.join(directory, name), { mode: 0o700 });
    }
    const privateEnv = privateKeyringEnvironment(env, directory);
    const socket = path.join(directory, 'bus');
    const config = path.join(directory, 'session.conf');
    const xml = (value: string) => value.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
    fs.writeFileSync(config, '<busconfig><type>session</type><listen>unix:path=' + xml(socket)
      + '</listen><auth>EXTERNAL</auth><servicedir>' + xml(path.join(directory, 'services'))
      + '</servicedir><policy context="default"><allow own="*"/><allow send_destination="*"/>'
      + '<allow receive_sender="*"/></policy></busconfig>', { mode: 0o600 });
    bus = spawn('dbus-daemon', ['--nofork', '--config-file=' + config, '--print-address=1'], {
      env: privateEnv, stdio: ['ignore', 'pipe', 'ignore'],
    });
    const address = await new Promise<string>((resolve, reject) => {
      let output = '';
      const timer = setTimeout(() => reject(new Error('Private D-Bus startup timed out')), 5000);
      const finish = (error?: Error, value?: string) => {
        clearTimeout(timer);
        if (error) reject(error); else resolve(value!);
      };
      bus!.once('error', error => finish(error));
      bus!.once('exit', () => finish(new Error('Private D-Bus exited during startup')));
      bus!.stdout!.on('data', (chunk: Buffer) => {
        output += chunk.toString();
        if (output.includes('\n')) finish(undefined, output.split('\n')[0]!);
        else if (output.length > 4096) finish(new Error('Invalid private D-Bus address'));
      });
    });
    if (address.split(',')[0] !== 'unix:path=' + socket) throw new Error('Private D-Bus socket mismatch');
    privateEnv.DBUS_SESSION_BUS_ADDRESS = address;
    keyring = spawn('gnome-keyring-daemon', ['--foreground', '--unlock', '--components=secrets',
      '--control-directory=' + privateEnv.GNOME_KEYRING_CONTROL], {
      env: privateEnv, stdio: ['pipe', 'ignore', 'pipe'],
    });
    let keyringError: Error | undefined;
    const failureMarkers = new Set<string>();
    keyring.stderr!.on('data', (chunk: Buffer) => {
      // Classify only fixed public error markers. Never retain or print raw
      // daemon messages, which may contain credential-bearing information.
      const message = chunk.toString();
      for (const marker of ['assertion', 'gkd_secret_service_get_pkcs11_session', 'get_property']) {
        if (message.includes(marker)) failureMarkers.add(marker);
      }
    });
    keyring.once('error', error => { keyringError = error; });
    keyring.stdin!.on('error', error => { keyringError = error; });
    // Password exists only in memory and the owned child's stdin, never in argv,
    // environment, logs or a plaintext file. No personal keyring is accessed.
    const password = randomBytes(48).toString('base64url');
    keyring.stdin!.end(password);
    const deadline = Date.now() + 8000;
    let readiness = 'owner-unavailable';
    const startupTimeout = () => new Error(`Private Secret Service startup timed out (${readiness})`);
    const exhaustedStartupQuery = (error: Error, budget: number) =>
      budget < 2000 && 'code' in error && error.code === 'ETIMEDOUT';
    const serviceExit = () => {
      const child = keyring!;
      return new Error(`Private Secret Service exited (pid=${child.pid}; code=${child.exitCode}; signal=${child.signalCode}; last=${readiness}; markers=${[...failureMarkers].sort().join(',')})`);
    };
    for (;;) {
      if (interrupted) throw new Error('Private keyring startup interrupted');
      if (keyringError) throw keyringError;
      if (keyring.exitCode !== null || keyring.signalCode !== null) {
        throw serviceExit();
      }
      if (Date.now() >= deadline) throw startupTimeout();
      const ownerBudget = Math.max(1, Math.min(2000, deadline - Date.now()));
      const owner = spawnSync('busctl', ['--address', address, 'call', 'org.freedesktop.DBus',
        '/org/freedesktop/DBus', 'org.freedesktop.DBus', 'GetConnectionUnixProcessID', 's', 'org.freedesktop.secrets'], {
        env: privateEnv, encoding: 'utf8', timeout: ownerBudget, maxBuffer: 8192,
      });
      if (Date.now() >= deadline) throw startupTimeout();
      if (owner.error) throw exhaustedStartupQuery(owner.error, ownerBudget) ? startupTimeout() : owner.error;
      if (owner.status === 0) {
        if (owner.stdout.trim() !== `u ${keyring.pid}`) throw new Error('Private Secret Service owner mismatch');
        const remaining = Math.max(1, Math.min(2000, deadline - Date.now()));
        const locked = spawnSync('/usr/bin/python3', ['-I', path.join(import.meta.dirname, 'private-keyring-query.py'),
          address, String(keyring.pid), String(remaining)], {
          env: privateEnv, encoding: 'utf8', timeout: remaining, maxBuffer: 8192,
        });
        if (Date.now() >= deadline) throw startupTimeout();
        // A query truncated by the remaining startup budget can time out just
        // before Date.now reaches the deadline. Preserve the last readiness
        // observation instead of replacing it with a transport-only error.
        if (locked.error) throw exhaustedStartupQuery(locked.error, remaining) ? startupTimeout() : locked.error;
        if (locked.status === 70) throw new Error('Private keyring query requires system Python GIO (python3-gi)');
        if (locked.status === 77) throw new Error('Private Secret Service owner mismatch');
        // Owning the bus name alone does not establish collection readiness.
        // Admit only the owned, unlocked collection within the original budget.
        // Keep diagnostics value-free: never include D-Bus replies or stderr.
        readiness = locked.status === 78 ? 'collection-invalid' : locked.status !== 0 ? 'collection-unavailable'
          : locked.stdout.trim() === 'b true' ? 'collection-locked'
          : locked.stdout.trim() === 'b false' ? 'collection-unlocked' : 'collection-invalid';
        if (readiness === 'collection-unlocked' && Date.now() < deadline) break;
      }
      if (Date.now() >= deadline) throw startupTimeout();
      await delay(Math.min(50, deadline - Date.now()));
    }
    // Synchronous metadata queries can leave signal/child events queued. Handle
    // them before invoking the browser callback, within the same startup budget.
    await new Promise<void>(resolve => setImmediate(resolve));
    if (interrupted) throw new Error('Private keyring startup interrupted');
    if (keyringError) throw keyringError;
    if (keyring.exitCode !== null || keyring.signalCode !== null) throw serviceExit();
    if (bus.exitCode !== null || bus.signalCode !== null) throw new Error('Private D-Bus exited before browser admission');
    if (Date.now() >= deadline) throw startupTimeout();
    admitted = true;
    return await run(privateEnv);
  } catch (cause) {
    if (admitted) throw cause;
    throw new Error('Linux browser fixture failed. Install dbus-daemon, busctl (systemd), gnome-keyring and system Python GIO (python3-gi); '
      + 'the fixture requires its own encrypted Secret Service and never falls back to the desktop keyring or basic storage.', { cause });
  } finally {
    await stopOwnedProcess(keyring);
    await stopOwnedProcess(bus);
    fs.rmSync(directory, { recursive: true, force: true });
    process.off('SIGINT', interrupt);
    process.off('SIGTERM', interrupt);
  }
}
