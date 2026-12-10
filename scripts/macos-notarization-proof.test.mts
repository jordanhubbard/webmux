import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { macOSNotarizationProof, verifyMacOSNotarizationProof } from './macos-notarization-proof.mts';

test('macOS promotion uses the exact notarized archives from the admitted run', () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'webmux-notarization-proof-'));
  const version = '1.9.8';
  const head = 'a'.repeat(40);
  const packagingRun = '1234';
  const combined = `webmux-${version}-darwin-arm64-native.tar.gz`;
  const server = `webmux-server-${version}-darwin-arm64-native.tar.gz`;
  try {
    fs.writeFileSync(path.join(directory, combined), 'combined');
    fs.writeFileSync(path.join(directory, server), 'server');
    const proof = macOSNotarizationProof(directory, version, head, packagingRun);
    const check = (value: unknown, commit = head, run = packagingRun) =>
      verifyMacOSNotarizationProof(value, directory, version, commit, run);
    check(proof);
    assert.throws(() => check(proof, 'b'.repeat(40)), /notarization proof/);
    assert.throws(() => check(proof, head, '1235'), /notarization proof/);
    assert.throws(() => check({ ...proof, archives: { [combined]: proof.archives[combined] } }), /notarization proof/);
    for (const name of [combined, server]) {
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
