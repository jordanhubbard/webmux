import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, writeFile, readFile, rm, truncate } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { createHash } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import { gitInventoryEnvironment, gitVersionWitness, inspectGitInstallation, nativeGitMachine } from './windows-git-inventory.mts';

const root = path.resolve(import.meta.dirname, '..');
function image(machine: number): Buffer {
  const bytes = Buffer.alloc(256);
  bytes.write('MZ'); bytes.writeUInt32LE(128, 60); bytes.write('PE\0\0', 128); bytes.writeUInt16LE(machine, 132);
  return bytes;
}

test('inventory drops inherited Git tracing/config selectors and accepts only fixed machine/version witnesses', () => {
  const original = { PATH: 'original-path', GIT_TRACE2_EVENT: 'private-trace', git_dir: 'private-repo',
    GiT_CONFIG_COUNT: '2', GIT_CONFIG_GLOBAL: 'private-config' };
  const env = gitInventoryEnvironment(original);
  assert.equal(original.GIT_CONFIG_GLOBAL, 'private-config');
  assert.equal(env.PATH, original.PATH);
  assert.equal(env.GIT_TRACE2_EVENT, undefined); assert.equal(env.git_dir, undefined); assert.equal(env.GiT_CONFIG_COUNT, undefined);
  assert.equal(env.GIT_CONFIG_NOSYSTEM, '1'); assert.equal(env.GIT_TERMINAL_PROMPT, '0'); assert.equal(env.GIT_OPTIONAL_LOCKS, '0');
  assert.equal(nativeGitMachine('X64'), 'amd64'); assert.equal(nativeGitMachine('Arm64'), 'arm64');
  assert.throws(() => nativeGitMachine('arbitrary-machine'));
  assert.equal(gitVersionWitness('git version 2.51.0.windows.1\r\n'), 'git version 2.51.0.windows.1');
  for (const value of ['git version private value', 'git version 1\nprivate', 'private-path']) assert.throws(() => gitVersionWitness(value));
});

test('post-target image inventory distinguishes launcher and payload, hashes real bytes and reports mismatch without claiming execution', async t => {
  const directory = await mkdtemp(path.join(tmpdir(), 'wm-git-private-'));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const launcher = path.join(directory, 'cmd', 'git.exe');
  const execDirectory = path.join(directory, 'mingw', 'libexec', 'git-core');
  await mkdir(path.dirname(launcher), { recursive: true }); await mkdir(execDirectory, { recursive: true });
  const arm = image(0xaa64), amd = image(0x8664);
  await writeFile(launcher, amd); await writeFile(path.join(execDirectory, 'git.exe'), arm);
  const result = await inspectGitInstallation(launcher, execDirectory, 'arm64');
  assert.deepEqual(result, [
    { role: 'path-launcher', machine: 'amd64', sha256: createHash('sha256').update(amd).digest('hex'), imageMachineMatchesNativeOS: false },
    { role: 'exec-directory-payload', machine: 'arm64', sha256: createHash('sha256').update(arm).digest('hex'), imageMachineMatchesNativeOS: true },
  ]);
  assert.equal(JSON.stringify(result).includes(directory), false);
  await rm(path.join(execDirectory, 'git.exe'));
  await assert.rejects(inspectGitInstallation(launcher, execDirectory, 'arm64'), /payload unavailable/);
  await writeFile(path.join(execDirectory, 'git.exe'), Buffer.from('not a PE image'));
  await assert.rejects(inspectGitInstallation(launcher, execDirectory, 'arm64'), /Truncated PE image/);
  await truncate(launcher, 64 * 1024 * 1024 + 1);
  await assert.rejects(inspectGitInstallation(launcher, execDirectory, 'arm64'), /outside inventory bound/);
});

test('CLI failure retains only a fixed phase, never raw paths, environment or child error text', async t => {
  const directory = await mkdtemp(path.join(tmpdir(), 'wm-git-secret-marker-'));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const output = path.join(directory, 'inventory.json');
  const result = spawnSync(process.execPath, [fileURLToPath(new URL('./windows-git-inventory.mts', import.meta.url)),
    '--output', output, '--native-machine', 'invalid-private-marker'], {
    env: { ...process.env, GIT_TRACE: 'private-trace-marker', GIT_DIR: 'private-directory-marker' }, encoding: 'utf8', timeout: 10000,
  });
  assert.equal(result.status, 1);
  const retained = await readFile(output, 'utf8');
  assert.equal(JSON.parse(retained).phase, 'environment');
  for (const value of [directory, 'invalid-private-marker', 'private-trace-marker', 'private-directory-marker']) {
    assert.equal((retained + result.stdout + result.stderr).includes(value), false);
  }
});

test('Windows inventory runs after its platform targets, on either target outcome, and retains its separate receipt', async () => {
  const yaml = createRequire(new URL('../webmux/package.json', import.meta.url))('js-yaml') as { load(source: string): unknown };
  type Step = { name?: string; id?: string; run?: string; if?: string; uses?: string; with?: { path?: string } };
  type Workflow = { jobs: Record<string, { steps: Step[] }> };
  for (const [file, targetName, commands] of [
    ['ci.yml', 'Run unit tests', [/^npm run test:ui$/]],
    ['windows-arm-native.yml', 'Test native ARM64 server', [
      /go list \.\/\.\.\./,
      /\$_ -cne \$httpapi -and \$_ -cne \$recovery/,
      /go test -json \$httpapi -timeout=8m \| Tee-Object -FilePath \$receipt\s*\n\s*\$httpapiExit = \$LASTEXITCODE/,
      /go test -json @serverPackages -timeout=8m \| Tee-Object -FilePath \$receipt -Append/,
      /go test -json \$recovery -timeout=8m \| Tee-Object -FilePath \$receipt -Append/,
      /\$httpapiExit -ne 0 -or \$serverExit -ne 0 -or \$recoveryExit -ne 0/,
      /go vet \.\/\.\.\./,
    ]],
  ] as const) {
    const workflow = yaml.load(await readFile(path.join(root, '.github/workflows', file), 'utf8')) as Workflow;
    const jobs = Object.values(workflow.jobs).filter(job => job.steps.some(step => step.name === targetName));
    assert.equal(jobs.length, 1);
    const steps = jobs[0].steps, target = steps.findIndex(step => step.name === targetName);
    const audit = steps.findIndex(step => step.name === 'Record post-target Windows Git image inventory');
    assert(audit > target);
    for (const command of commands) assert.match(steps[target].run!, command);
    assert.match(steps[audit].if!, /always\(\)/);
    assert(steps[audit].if!.includes(`steps.${steps[target].id}.outcome == 'success'`));
    assert(steps[audit].if!.includes(`steps.${steps[target].id}.outcome == 'failure'`));
    assert.match(steps[audit].run!, /RuntimeInformation\]::OSArchitecture/);
    assert.match(steps[audit].run!, /windows-git-inventory\.mts/);
    // A diagnostic failure must not skip any remaining original native test.
    assert(steps.slice(audit + 1).every(step => step.name === 'Preserve Windows Git image inventory'));
    assert(steps.slice(audit + 1).some(step => step.uses?.includes('upload-artifact@')
      && step.if === 'always()' && step.with?.path?.includes('git-inventory')));
  }
});
