import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { inspectBuildNode, requireBuildNode } from './node-build-runtime.mts';

const repo = path.resolve(import.meta.dirname, '..');

test('the jsdom31 floor and later qualified Node24 minors are admitted', () => {
  for (const version of ['24.15.0', '24.15.1', '24.22.3']) {
    assert.equal(inspectBuildNode(version).sourceBuildSupported, true, version);
    assert.doesNotThrow(() => requireBuildNode(version));
  }
});

test('old Node24 minors, other majors and malformed versions are refused', () => {
  for (const version of ['24.0.0', '24.14.99', '22.22.2', '25.0.0', '26.8.1', '24.15.0-rc.1', '24.15', '']) {
    assert.equal(inspectBuildNode(version).sourceBuildSupported, false, version);
    assert.throws(() => requireBuildNode(version), /Node\.js 24\.x \(>= 24\.15\.0\)/);
  }
});

test('the install CLI applies the guard before doing any build work', () => {
  // Simulate only the version read in a private child, not execution on an old
  // runtime. No installer, download, account or host configuration is involved.
  for (const version of ['24.14.99', '24.15.0', '26.8.1']) {
    const preload = `Object.defineProperty(process.versions, 'node', { value: ${JSON.stringify(version)} });`;
    const result = spawnSync(process.execPath, ['--import', `data:text/javascript,${encodeURIComponent(preload)}`,
      path.join(repo, 'scripts/node-build-runtime.mts')], { encoding: 'utf8', timeout: 10_000 });
    assert.ifError(result.error);
    assert.equal(result.status === 0, version === '24.15.0', result.stderr);
    if (version !== '24.15.0') assert.match(result.stderr, /Source builds require Node\.js 24\.x/);
  }
});

test('npm metadata and its locked root agree with the qualified build policy', () => {
  const metadata = JSON.parse(fs.readFileSync(path.join(repo, 'webmux/package.json'), 'utf8'));
  const lock = JSON.parse(fs.readFileSync(path.join(repo, 'webmux/package-lock.json'), 'utf8'));
  assert.equal(metadata.engines.node, '^24.15.0');
  assert.equal(lock.packages[''].engines.node, metadata.engines.node);
  assert.equal(metadata.scripts.preinstall, 'node ../scripts/node-build-runtime.mts');
});
