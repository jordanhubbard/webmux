import assert from 'node:assert/strict';
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { moduleDirectories, prefetchGoModules } from './prefetch-go-modules.mts';

function fixture(t: { after: (fn: () => void) => void }): string {
  const root = mkdtempSync(join(tmpdir(), 'wm-go-prefetch-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  for (const directory of moduleDirectories) {
    for (const name of ['go.mod', 'go.sum']) {
      const file = join(root, directory, name);
      mkdirSync(dirname(file), { recursive: true });
      writeFileSync(file, `owned pinned ${name}\n`);
    }
  }
  return root;
}

test('downloads all owned module graphs once and scopes HTTP/1.1 to children', t => {
  const root = fixture(t);
  const env = { GODEBUG: 'panicnil=1,http2client=1,http2client=1', GOPROXY: 'https://proxy.golang.org', GOSUMDB: 'sum.golang.org', SSL_CERT_FILE: 'owned-cert.pem' };
  const original = { ...env };
  const calls: string[] = [];
  let time = 0;
  prefetchGoModules(root, { env, now: () => time, run: (command, args, options) => {
    assert.equal(command, 'go');
    assert.deepEqual(args, ['mod', 'download']);
    assert.equal(options.env.GODEBUG, 'panicnil=1,http2client=0');
    assert.equal(options.env.GOPROXY, env.GOPROXY);
    assert.equal(options.env.GOSUMDB, env.GOSUMDB);
    assert.equal(options.env.SSL_CERT_FILE, env.SSL_CERT_FILE);
    assert.equal(options.stdio, 'inherit');
    assert.equal(options.timeout, 120_000 - time);
    calls.push(options.cwd);
    time += 100;
    return { status: 0 };
  } });
  assert.deepEqual(calls, [
    'webmux/server',
    'webmux/server/internal/thirdparty/ultraviolet',
    'webmux/server/internal/thirdparty/vt',
  ].map(directory => join(root, directory)));
  assert.deepEqual(env, original);
});

for (const mode of ['checksum refusal', 'spawn failure', 'timeout'] as const) {
  test(`never retries or runs later modules after ${mode}`, t => {
    const root = fixture(t);
    let calls = 0;
    assert.throws(() => prefetchGoModules(root, { run: () => {
      calls++;
      return mode === 'checksum refusal' ? { status: 1 } : { status: null, error: new Error(mode) };
    } }), /Go module acquisition failed/);
    assert.equal(calls, 1);
    assert.equal(readFileSync(join(root, moduleDirectories[0], 'go.sum'), 'utf8'), 'owned pinned go.sum\n');
  });
}

for (const name of ['go.mod', 'go.sum']) {
  test(`refuses a changed ${name} even if the downloader exits zero`, t => {
    const root = fixture(t);
    let calls = 0;
    assert.throws(() => prefetchGoModules(root, { run: (_command, _args, options) => {
      calls++;
      writeFileSync(join(options.cwd, name), 'changed pin\n');
      return { status: 0 };
    } }), /changed a locked manifest/);
    assert.equal(calls, 1);
  });
}

test('uses one total acquisition budget without extending the native job', t => {
  const root = fixture(t);
  let time = 0;
  let calls = 0;
  assert.throws(() => prefetchGoModules(root, { now: () => time, run: () => {
    calls++;
    time = 120_001;
    return { status: 0 };
  } }), /total budget/);
  assert.equal(calls, 1);
});
