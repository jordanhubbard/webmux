import { mkdtemp, mkdir, realpath, rmdir, stat, writeFile } from 'node:fs/promises';
import { execFileSync } from 'node:child_process';
import { devNull, tmpdir } from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { inspectPE, type Machine } from './windows-native-architecture.mts';

const scope = 'Post-target Git file/header/hash inventory only; not executed-image attestation, signature verification, historical attribution or native failure repair.';
const maximumImageBytes = 64 * 1024 * 1024;

export function nativeGitMachine(value: string): Machine {
  switch (value.toLowerCase()) {
    case 'arm64': return 'arm64';
    case 'amd64': case 'x64': return 'amd64';
    case 'ia32': case 'x86': return 'ia32';
    default: throw new Error('Unsupported native OS machine');
  }
}

export function gitInventoryEnvironment(source: NodeJS.ProcessEnv): NodeJS.ProcessEnv {
  return { ...Object.fromEntries(Object.entries(source).filter(([key]) => !key.toUpperCase().startsWith('GIT_'))),
    GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: process.platform === 'win32' ? 'NUL' : devNull,
    GIT_TERMINAL_PROMPT: '0', GIT_OPTIONAL_LOCKS: '0' };
}

export function gitVersionWitness(value: string): string {
  const trimmed = value.trim();
  if (!/^git version [0-9][0-9A-Za-z.+_-]{0,127}$/.test(trimmed)) throw new Error('Invalid Git version witness');
  return trimmed;
}

function absoluteWitness(value: string): string {
  if (!path.isAbsolute(value) || /[\r\n\0]/.test(value)) throw new Error('Invalid Git image location');
  return value;
}

export async function inspectGitInstallation(launcher: string, execDirectory: string, nativeOS: Machine) {
  absoluteWitness(launcher); absoluteWitness(execDirectory);
  const candidates = [
    { role: 'path-launcher', file: launcher },
    { role: 'exec-directory-payload', file: path.join(execDirectory, 'git.exe') },
    { role: 'installation-bin-payload', file: path.resolve(execDirectory, '..', '..', 'bin', 'git.exe') },
  ];
  const images: Array<{ role: string; machine: Machine; sha256: string; imageMachineMatchesNativeOS: boolean }> = [];
  const observed = new Map<string, Awaited<ReturnType<typeof inspectPE>>>();
  for (const candidate of candidates) {
    let file: string;
    try { file = await realpath(candidate.file); }
    catch (error) {
      if (candidate.role !== 'path-launcher' && (error as NodeJS.ErrnoException).code === 'ENOENT') continue;
      throw new Error('Git image location unavailable');
    }
    const key = process.platform === 'win32' ? file.toLowerCase() : file;
    let image = observed.get(key);
    if (!image) {
      const before = await stat(file);
      if (!before.isFile() || before.size > maximumImageBytes) throw new Error('Git image outside inventory bound');
      image = await inspectPE(file);
      const after = await stat(file);
      if (before.size !== after.size || before.mtimeMs !== after.mtimeMs || before.ino !== after.ino || before.dev !== after.dev) {
        throw new Error('Git image changed during inventory');
      }
      observed.set(key, image);
    }
    images.push({ role: candidate.role, ...image, imageMachineMatchesNativeOS: image.machine === nativeOS });
  }
  if (images.length < 2) throw new Error('Git execution payload unavailable');
  return images;
}

async function main(): Promise<void> {
  const args = process.argv.slice(2);
  if (args.length !== 4 || args[0] !== '--output' || args[2] !== '--native-machine'
      || !args[1] || !path.isAbsolute(args[1])) throw new Error('Expected --output ABSOLUTE_FILE --native-machine OS_MACHINE');
  const output = args[1];
  await mkdir(path.dirname(output), { recursive: true, mode: 0o700 });
  let phase = 'environment';
  let scratch: string | undefined;
  try {
    if (process.platform !== 'win32') throw new Error('Windows post-target inventory required');
    const nativeOS = nativeGitMachine(args[3]);
    const env = gitInventoryEnvironment(process.env);
    scratch = await mkdtemp(path.join(tmpdir(), 'webmux-git-inventory-'));
    const query = (program: string, argv: string[], cwd = scratch!) => execFileSync(program, argv,
      { cwd, env, encoding: 'utf8', timeout: 5000, maxBuffer: 16384, stdio: ['ignore', 'pipe', 'pipe'] }).trim();
    phase = 'launcher-discovery';
    const launcher = absoluteWitness(query('where.exe', ['git.exe']).split(/\r?\n/)[0].trim());
    phase = 'version';
    const version = gitVersionWitness(query(launcher, ['--version']));
    phase = 'source';
    const source = query(launcher, ['--no-optional-locks', '-c', 'core.fsmonitor=false', 'rev-parse', 'HEAD'], path.resolve(import.meta.dirname, '..'));
    if (!/^[0-9a-f]{40}$/.test(source)) throw new Error('Invalid source witness');
    phase = 'exec-path';
    const execDirectory = absoluteWitness(query(launcher, ['--exec-path']));
    phase = 'images';
    const images = await inspectGitInstallation(launcher, execDirectory, nativeOS);
    phase = 'retention';
    await writeFile(output, JSON.stringify({ schema: 1, outcome: 'observed', source, version, nativeOS,
      launcherDiscovery: 'post-target where.exe git.exe; not a process execution witness',
      observerNodeArchitecture: process.arch, images, scope }, null, 2) + '\n', { flag: 'wx', mode: 0o600 });
    console.log(JSON.stringify({ outcome: 'observed', source, nativeOS,
      images: images.map(({ role, machine, imageMachineMatchesNativeOS }) => ({ role, machine, imageMachineMatchesNativeOS })) }));
  } catch {
    if (phase !== 'retention') {
      await writeFile(output, JSON.stringify({ schema: 1, outcome: 'failed', phase, scope }, null, 2) + '\n', { flag: 'wx', mode: 0o600 });
    }
    throw new Error(`Git image inventory failed at ${phase}`);
  } finally {
    if (scratch) await rmdir(scratch);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  main().catch(() => { console.error('Windows Git inventory failed; only the fixed-phase receipt is retained.'); process.exitCode = 1; });
}
