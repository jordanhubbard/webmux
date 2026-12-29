import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { installRuntime } from './install-linux.mts';

test('runtime publication survives source removal and preserves earlier versions', { skip: process.platform === 'win32' }, async () => {
  const temporary = await fs.mkdtemp(path.join(os.tmpdir(), 'webmux-runtime %h-'));
  const binary = path.join(temporary, 'build/webmux');
  const prefix = path.join(temporary, 'installed');
  const artifact = (revision: string) => `#!/bin/sh\nprintf '%s\\n' '{"revision":"${revision}"}'\n`;
  try {
    await fs.mkdir(path.dirname(binary));
    await fs.writeFile(binary, artifact('first'), { mode: 0o755 });
    const first = await installRuntime(binary, prefix);
    assert.equal(await installRuntime(binary, prefix), first, 'repeat installs share immutable runtime');
    await fs.writeFile(binary, artifact('second'));
    const second = await installRuntime(binary, prefix);
    assert.notEqual(second, first);
    await fs.rm(path.dirname(binary), { recursive: true });
    assert.equal(await fs.readFile(path.join(first, 'bin/webmux'), 'utf8'), artifact('first'));
    assert.equal(await fs.readFile(path.join(second, 'bin/webmux'), 'utf8'), artifact('second'));
    assert((await fs.readdir(path.join(prefix, 'releases'))).every(entry => entry.startsWith('source-')));
  } finally { await fs.rm(temporary, { recursive: true, force: true }); }
});

test('invalid copied artifacts fail before publishing a runtime', { skip: process.platform === 'win32' }, async () => {
  const temporary = await fs.mkdtemp(path.join(os.tmpdir(), 'webmux-runtime-invalid-'));
  try {
    const binary = path.join(temporary, 'webmux');
    const prefix = path.join(temporary, 'installed');
    await fs.writeFile(binary, '#!/bin/sh\nexit 19\n', { mode: 0o755 });
    await assert.rejects(installRuntime(binary, prefix));
    assert.deepEqual(await fs.readdir(path.join(prefix, 'releases')), []);
  } finally { await fs.rm(temporary, { recursive: true, force: true }); }
});
