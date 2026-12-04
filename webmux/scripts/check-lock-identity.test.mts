import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';

test('lock guard rejects release-version corruption and unexpected package identity', () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'webmux-lock-test-'));
  try {
    fs.mkdirSync(path.join(root, 'node_modules/fixture'), { recursive: true });
    const manifest = path.join(root, 'node_modules/fixture/package.json');
    const lock = path.join(root, 'package-lock.json');
    fs.writeFileSync(manifest, JSON.stringify({ name: 'fixture', version: '9.0.0' }));
    const check = () => spawnSync(process.execPath, [path.join(import.meta.dirname, 'check-lock-identity.mts'), root], { encoding: 'utf8' });
    fs.writeFileSync(lock, JSON.stringify({ packages: { 'node_modules/fixture': { version: '1.1.2' } } }));
    assert.notEqual(check().status, 0);
    fs.writeFileSync(lock, JSON.stringify({ packages: { 'node_modules/fixture': { version: '9.0.0' }, 'node_modules/platform-only': { version: '1.0.0', optional: true } } }));
    assert.equal(check().status, 0);
    fs.writeFileSync(manifest, JSON.stringify({ name: 'wrong-package', version: '9.0.0' }));
    assert.notEqual(check().status, 0);
  } finally { fs.rmSync(root, { recursive: true, force: true }); }
});

test('lock guard binds hoisted npm aliases to their declarations, canonical names and locked versions', () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'webmux-lock-alias-'));
  const write = (file: string, value: unknown) => {
    const target = path.join(root, file);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, JSON.stringify(value));
  };
  const declarations: Record<string, string> = { '@typescript/native': 'npm:typescript@^7.0.2' };
  const frontendDeclarations: Record<string, string> = { typescript: 'npm:@typescript/typescript6@~6.0.2' };
  const native = { name: 'typescript', version: '7.0.2' };
  const compatibility = { name: '@typescript/typescript6', version: '6.0.2', dependencies: { '@typescript/old': 'npm:typescript@^6' } };
  const packages: Record<string, unknown> = {
    '': { devDependencies: declarations },
    frontend: { devDependencies: frontendDeclarations },
    'node_modules/@typescript/native': native,
    'node_modules/typescript': compatibility,
    'node_modules/@typescript/old': { name: 'typescript', version: '6.0.3' },
    'node_modules/consumer': { version: '1.0.0', dependencies: { '@typescript/native': 'npm:@vendor/other-compiler@^2' } },
    'node_modules/consumer/node_modules/@typescript/native': { name: '@vendor/other-compiler', version: '2.0.0' },
  };
  const check = () => {
    write('package-lock.json', { packages });
    return spawnSync(process.execPath, [path.join(import.meta.dirname, 'check-lock-identity.mts'), root], { encoding: 'utf8' });
  };
  const refuse = (reason: RegExp) => {
    const result = check();
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, reason);
  };
  try {
    write('node_modules/@typescript/native/package.json', native);
    write('node_modules/typescript/package.json', compatibility);
    write('node_modules/@typescript/old/package.json', { name: 'typescript', version: '6.0.3' });
    write('node_modules/consumer/package.json', { name: 'consumer', version: '1.0.0' });
    write('node_modules/consumer/node_modules/@typescript/native/package.json', { name: '@vendor/other-compiler', version: '2.0.0' });
    const admitted = check();
    assert.equal(admitted.status, 0, `Explicit aliases must retain canonical identities: ${admitted.stderr}`);

    write('node_modules/@typescript/native/package.json', { ...native, name: 'foreign-package' });
    refuse(/Package identity mismatch/);
    write('node_modules/@typescript/native/package.json', { ...native, version: '7.0.3' });
    refuse(/Lock version mismatch/);
    write('node_modules/@typescript/native/package.json', native);

    delete declarations['@typescript/native'];
    refuse(/identity mismatch/); // Lock-entry name alone cannot authorize a rename.
    declarations['@typescript/native'] = 'npm:typescript@^7.0.2';
    native.name = 'foreign-package';
    refuse(/Lock package identity mismatch/);
    native.name = 'typescript';

    declarations['@typescript/native'] = 'npm:';
    refuse(/Invalid npm alias declaration/);
    declarations['@typescript/native'] = 'npm:typescript@^7.0.2';
    frontendDeclarations['@typescript/native'] = 'npm:foreign-package@1';
    refuse(/Conflicting alias identities/);
    delete frontendDeclarations['@typescript/native'];

    packages['node_modules/unrelated'] = { name: 'typescript', version: '7.0.2' };
    write('node_modules/unrelated/package.json', { name: 'typescript', version: '7.0.2' });
    refuse(/identity mismatch/); // An alias in another slot grants no exemption.
  } finally { fs.rmSync(root, { recursive: true, force: true }); }
});
