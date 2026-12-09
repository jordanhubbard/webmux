import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { goModuleDownloadEnvironment } from '../../scripts/prefetch-go-modules.mts';

const root = resolve(import.meta.dirname, '../..');
const moduleDirectory = join(root, 'tools/typescript');
export const nativeCompilerVersion = '7.0.2+webmux.1';

/** Publish a complete bundle without replacing read-only or in-use files. */
export function publishCompilerBundle(stage: string, output: string): string {
  const names = readdirSync(stage).sort();
  const files = names.map(name => ({ name, bytes: readFileSync(join(stage, name)) }));
  const hash = createHash('sha256');
  for (const { name, bytes } of files) {
    hash.update(JSON.stringify([name, bytes.length]) + '\n').update(bytes);
  }
  const destination = join(output, hash.digest('hex'));
  try {
    // One directory rename publishes the executable, libraries and notices
    // together. A second publisher never replaces individual Windows files.
    renameSync(stage, destination);
  } catch (error) {
    if (!existsSync(destination)) throw error;
    // Another publisher may have won. Reuse only a complete, exact bundle;
    // mismatches remain errors, including a damaged existing cache entry.
    assert.deepEqual(readdirSync(destination).sort(), names, 'Incomplete existing compiler bundle');
    for (const { name, bytes } of files) {
      assert(readFileSync(join(destination, name)).equals(bytes), `Existing compiler bundle differs: ${name}`);
    }
  }
  return destination;
}

/** Build the pinned upstream compiler, with authenticated source/library data. */
export function buildNativeCompiler(): string {
  const manifest = readFileSync(join(moduleDirectory, 'go.mod'), 'utf8');
  const goVersion = /^go (\d+\.\d+\.\d+)$/m.exec(manifest)?.[1];
  assert(goVersion, 'Native TypeScript requires an exact Go toolchain version');
  const executable = process.platform === 'win32' ? 'tsc.exe' : 'tsc';
  const targets: Record<string, string> = { x64: 'amd64', arm64: 'arm64', arm: 'arm', ia32: '386' };
  const target = targets[process.arch];
  assert(target, `Unsupported native compiler architecture: ${process.arch}`);
  // The Go launcher can select the exact compiler from PATH or acquire the
  // authenticated toolchain. Homebrew may supply a newer launcher.
  const options = { cwd: moduleDirectory, env: goModuleDownloadEnvironment({ ...process.env, CGO_ENABLED: '0', GOWORK: 'off',
    GOTOOLCHAIN: `go${goVersion}`, GOFLAGS: '', GOOS: process.platform === 'win32' ? 'windows' : process.platform,
    GOARCH: target }) };
  const actual = execFileSync('go', ['version'], { ...options, encoding: 'utf8' }).split(/\s+/)[2];
  assert.equal(actual, `go${goVersion}`, 'Native TypeScript requires the pinned Go toolchain');
  const output = join(root, '.build/typescript');
  mkdirSync(output, { recursive: true });
  const stage = mkdtempSync(join(output, 'stage-'));
  const before = ['go.mod', 'go.sum'].map(name => readFileSync(join(moduleDirectory, name)));
  try {
    // Source compilation is preparation, governed by the calling build/job's
    // existing deadline. The original timed compiler checks begin afterwards.
    execFileSync('go', ['build', '-mod=readonly', '-trimpath', '-buildvcs=false', '-tags=noembed',
      `-ldflags=-X=github.com/microsoft/typescript-go/internal/core.version=${nativeCompilerVersion}`,
      '-o', join(stage, executable), 'github.com/microsoft/typescript-go/cmd/tsgo'], { ...options, stdio: 'inherit' });
    const metadata = JSON.parse(execFileSync('go', ['list', '-mod=readonly', '-m', '-json', 'github.com/microsoft/typescript-go'],
      { ...options, timeout: 60_000, encoding: 'utf8' })) as { Dir: string; Version: string; Sum: string };
    assert(metadata.Dir && metadata.Sum && manifest.includes(metadata.Version), 'Compiler source must match the locked module');
    // noembed is upstream's npm build mode. Standard libraries come from the
    // same SumDB-verified module, alongside its complete license and notices.
    const libraries = join(metadata.Dir, 'internal/bundled/libs');
    for (const name of readdirSync(libraries).filter(name => name.endsWith('.d.ts'))) {
      copyFileSync(join(libraries, name), join(stage, name));
    }
    assert(readFileSync(join(stage, 'lib.d.ts')).length > 0);
    for (const name of ['LICENSE', 'NOTICE.txt']) copyFileSync(join(metadata.Dir, name), join(stage, name));
    return join(publishCompilerBundle(stage, output), executable);
  } finally {
    rmSync(stage, { recursive: true, force: true });
    for (const [index, name] of ['go.mod', 'go.sum'].entries()) {
      assert(readFileSync(join(moduleDirectory, name)).equals(before[index]!), `Compiler build changed locked ${name}`);
    }
  }
}
