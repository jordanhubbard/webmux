import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { spawnSync } from 'node:child_process';
import { macOSNotarizationProof, verifyMacOSNotarizationProof } from './macos-notarization-proof.mts';

test('macOS promotion uses the exact notarized archives from the admitted run', () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'webmux-notarization-proof-'));
  const version = '1.9.8';
  const head = 'a'.repeat(40);
  const packagingRun = '1234';
  const combined = `webmux-${version}-darwin-arm64-native.tar.gz`;
  const server = `webmux-server-${version}-darwin-arm64-native.tar.gz`;
  const client = `webmux-client-${version}-darwin-arm64-native.tar.gz`;
  try {
    fs.writeFileSync(path.join(directory, combined), 'combined');
    fs.writeFileSync(path.join(directory, server), 'server');
    assert.throws(() => macOSNotarizationProof(directory, version, head, packagingRun), /webmux-client/);
    fs.writeFileSync(path.join(directory, client), 'client');
    const proof = macOSNotarizationProof(directory, version, head, packagingRun);
    const check = (value: unknown, commit = head, run = packagingRun) =>
      verifyMacOSNotarizationProof(value, directory, version, commit, run);
    check(proof);
    assert.throws(() => check(proof, 'b'.repeat(40)), /notarization proof/);
    assert.throws(() => check(proof, head, '1235'), /notarization proof/);
    assert.throws(() => check({ ...proof, archives: { [combined]: proof.archives[combined] } }), /notarization proof/);
    for (const name of [combined, server, client]) {
      const file = path.join(directory, name);
      const original = fs.readFileSync(file);
      fs.writeFileSync(file, 'swapped archive');
      assert.throws(() => check(proof), /notarization proof/);
      fs.writeFileSync(file, original);
    }
  } finally {
    fs.rmSync(directory, { recursive: true, force: true });
  }
});

test('notarization CLI validates arguments through a filesystem alias', { skip: process.platform === 'win32' }, () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'webmux-notarization-cli-'));
  try {
    const executable = path.join(directory, 'proof.mts');
    fs.symlinkSync(path.join(import.meta.dirname, 'macos-notarization-proof.mts'), executable);
    const result = spawnSync(process.execPath, [executable, 'verify'], { encoding: 'utf8', timeout: 10_000 });
    assert.ifError(result.error);
    assert.equal(result.status, 1);
    assert.match(result.stderr, /Usage: macos-notarization-proof/);
  } finally {
    fs.rmSync(directory, { recursive: true, force: true });
  }
});
