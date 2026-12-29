import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { performance } from 'node:perf_hooks';

assert.equal(process.platform, 'win32');
const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^GIT_/i.test(key)));
Object.assign(env, {
  GIT_CONFIG_NOSYSTEM: '1',
  GIT_CONFIG_GLOBAL: 'NUL',
  GIT_TERMINAL_PROMPT: '0',
  GIT_OPTIONAL_LOCKS: '0',
});
const capture = (file: string, args: string[]) =>
  execFileSync(file, args, { env, encoding: 'utf8', timeout: 10_000 }).trim();
const wrapper = capture('where.exe', ['git.exe']).split(/\r?\n/)[0];
const installation = path.dirname(path.dirname(wrapper));
const execPath = capture(wrapper, ['--exec-path']);
const direct = path.join(path.dirname(path.dirname(execPath)), 'bin', 'git.exe');
const relative = path.relative(installation, direct);
assert(relative && !path.isAbsolute(relative) && !relative.startsWith('..'));
const provenance = (file: string) => {
  const binary = fs.readFileSync(file);
  const header = binary.readUInt32LE(0x3c);
  assert.equal(binary.readUInt32LE(header), 0x4550, 'Expected a Windows PE executable');
  return {
    machine: binary.readUInt16LE(header + 4).toString(16),
    sha256: createHash('sha256').update(binary).digest('hex'),
  };
};
const version = capture(wrapper, ['--version']);
assert.equal(version, capture(direct, ['--version']));
const launchers = { wrapper: provenance(wrapper), direct: provenance(direct) };
assert.notEqual(launchers.wrapper.sha256, launchers.direct.sha256, 'Both paths resolve to the same Git binary');

const commands = [
  ['rev-parse', '--is-shallow-repository', '--show-toplevel', '--abbrev-ref', 'HEAD'],
  ['config', '--local', '--null', '--get-regexp', '^(remote\\.origin\\.url|core\\.ignorecase)$'],
  ['rev-list', '--max-parents=0', '--max-count=33', 'HEAD'],
];
async function observe(binary: string, repo: string, deadline = 2_000) {
  const signal = AbortSignal.timeout(deadline);
  const start = performance.now();
  const rows: { code: number | null; output: string; waitAfterExit: number | null }[] = [];
  for (const command of commands) {
    const child = spawn(binary, ['--no-optional-locks', '-c', 'core.fsmonitor=false', '-C', repo, ...command],
      { env, stdio: ['ignore', 'pipe', 'ignore'], signal, windowsHide: true });
    const chunks: Buffer[] = [];
    child.stdout.on('data', (chunk: Buffer) => chunks.push(chunk));
    let exited: number | undefined;
    child.once('exit', () => { exited = performance.now(); });
    const code = await new Promise<number | null>((resolve, reject) => {
      let failure: Error | undefined;
      child.once('error', (error) => { failure = error; });
      child.once('close', (status) => failure ? reject(failure) : resolve(status));
    });
    rows.push({ code, output: Buffer.concat(chunks).toString('base64'),
      waitAfterExit: exited === undefined ? null : performance.now() - exited });
  }
  return { rows, total: performance.now() - start };
}

function percentiles(values: number[]) {
  if (!values.length) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const at = (q: number) => Number(sorted[Math.floor((sorted.length - 1) * q)].toFixed(2));
  return { p50: at(.5), p95: at(.95), max: at(1) };
}

const root = fs.mkdtempSync(path.join(env.TEMP!, 'webmux-git-launcher-'));
const [ordinary, linked, detached, noOrigin] = ['ordinary', 'linked', 'detached', 'no-origin']
  .map(name => path.join(root, name));
const fixtures = [ordinary, linked, detached, noOrigin];
const setup = (repo: string, args: string[]) => capture(wrapper, ['-C', repo, ...args]);
try {
  for (const repo of [ordinary, detached, noOrigin]) {
    fs.mkdirSync(repo);
    setup(repo, ['init', '-q']);
    setup(repo, ['-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.test',
      'commit', '--allow-empty', '-qm', 'root']);
    if (repo !== noOrigin) setup(repo, ['remote', 'add', 'origin', 'https://example.test/webmux-probe.git']);
  }
  setup(ordinary, ['worktree', 'add', '-qb', 'linked-test', linked, 'HEAD']);
  setup(detached, ['checkout', '--detach', '-q']);
  const witness = (value: Awaited<ReturnType<typeof observe>>) => value.rows.map(({ code, output }) => ({ code, output }));
  const controls = [];
  for (const repo of fixtures) {
    const control = witness(await observe(wrapper, repo, 10_000));
    assert.equal(control[0].code, 0, 'Expected a valid repository layout');
    assert.equal(control[2].code, 0, 'Expected a committed repository root');
    const config = Buffer.from(control[1].output, 'base64').toString('utf8');
    assert.equal(config.includes('remote.origin.url\n'), repo !== noOrigin);
    assert.deepEqual(witness(await observe(direct, repo, 10_000)), control, 'Launcher changed repository witness output');
    controls.push(control);
  }
  const modes = { wrapper, direct };
  const results = [];
  for (const concurrency of [1, 4]) {
    type Sample = PromiseSettledResult<Awaited<ReturnType<typeof observe>>>;
    const samples: Record<keyof typeof modes, Sample[]> = { wrapper: [], direct: [] };
    for (let index = 0; index < 12; index++) {
      const positions = concurrency === 1 ? [index % fixtures.length] : [0, 1, 2, 3];
      const order = index % 2 === 0 ? ['wrapper', 'direct'] as const : ['direct', 'wrapper'] as const;
      for (const mode of order) {
        const batch = await Promise.allSettled(positions.map(position => observe(modes[mode], fixtures[position])));
        for (let i = 0; i < batch.length; i++) {
          const result = batch[i];
          if (result.status === 'fulfilled') assert.deepEqual(witness(result.value), controls[positions[i]]);
          else if (result.reason?.name !== 'AbortError') throw result.reason;
        }
        samples[mode].push(...batch);
      }
    }
    for (const [mode, observations] of Object.entries(samples)) {
      const completed = observations.flatMap(result => result.status === 'fulfilled' ? [result.value] : []);
      const postExit = completed.flatMap(result => result.rows.flatMap(row => row.waitAfterExit ?? []));
      results.push({ concurrency, mode, observations: observations.length, deadlines: observations.length - completed.length,
        totalMs: percentiles(completed.map(result => result.total)), postExitMs: percentiles(postExit) });
    }
  }
  console.log(JSON.stringify({ version, nativeNodeArchitecture: process.arch, launchers,
    byteIdenticalFixtures: ['ordinary', 'linked', 'detached', 'no-origin'], results }, null, 2));
} finally {
  fs.rmSync(root, { recursive: true, force: true, maxRetries: 2 });
}
