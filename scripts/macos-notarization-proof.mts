import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export function macOSNotarizationProof(directory: string, version: string, head: string, packagingRun: string) {
  assert(/^\d+\.\d+\.\d+(?:-[\w.-]+)?$/.test(version), 'Invalid macOS artifact version');
  assert(/^[a-f0-9]{40}$/.test(head), 'Invalid signed source revision');
  assert(/^[1-9]\d*$/.test(packagingRun), 'Invalid signing Packaging run');
  const archives = Object.fromEntries(['webmux', 'webmux-server'].map(prefix => {
    const name = `${prefix}-${version}-darwin-arm64-native.tar.gz`;
    const file = path.join(directory, name);
    const info = fs.lstatSync(file);
    assert(info.isFile() && info.size > 0, `Invalid notarized archive: ${name}`);
    return [name, createHash('sha256').update(fs.readFileSync(file)).digest('hex')];
  }));
  return { version, head, packagingRun, archives };
}

export function verifyMacOSNotarizationProof(proof: unknown, directory: string, version: string, head: string, packagingRun: string): void {
  const expected = macOSNotarizationProof(directory, version, head, packagingRun);
  assert.deepEqual(proof, expected, 'macOS release archives differ from the notarization proof for this Packaging run');
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [action, directory, proofFile, head, packagingRun, ...extra] = process.argv.slice(2);
  assert((action === 'write' || action === 'verify') && directory && proofFile && head && packagingRun && !extra.length,
    'Usage: macos-notarization-proof.mts <write|verify> <archive directory> <proof.json> <head SHA> <Packaging run ID>');
  const { version } = JSON.parse(fs.readFileSync(new URL('../webmux/package.json', import.meta.url), 'utf8'));
  assert(typeof version === 'string', 'Missing macOS release version');
  if (action === 'write') {
    const proof = macOSNotarizationProof(directory, version, head, packagingRun);
    fs.writeFileSync(proofFile, JSON.stringify(proof, null, 2) + '\n', { flag: 'wx' });
  } else {
    verifyMacOSNotarizationProof(JSON.parse(fs.readFileSync(proofFile, 'utf8')), directory, version, head, packagingRun);
  }
}
