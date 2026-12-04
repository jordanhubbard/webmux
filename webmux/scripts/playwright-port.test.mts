import { test } from 'node:test';
import assert from 'node:assert/strict';
import net, { type ListenOptions, type Server } from 'node:net';
import http from 'node:http';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { reserveFixturePort, selectPlaywrightPort } from './playwright-port.mts';

const close = (server: Server) => new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
const portOf = (server: Server) => { const address = server.address(); assert(address && typeof address !== 'string'); return address.port; };

test('default allocation releases its probes and independent endpoints leave an owned listener untouched', async t => {
  const sentinel = http.createServer((_request, response) => response.end('owned-sentinel'));
  await new Promise<void>(resolve => sentinel.listen(0, '127.0.0.1', resolve));
  t.after(() => close(sentinel));
  const occupied = portOf(sentinel);
  const env = { HTTP_PORT: 'operator-port', WEBMUX_E2E_PORT: '' };
  const selections = await Promise.all([selectPlaywrightPort(env), selectPlaywrightPort({})]);
  assert.deepEqual(env, { HTTP_PORT: 'operator-port', WEBMUX_E2E_PORT: '' });
  assert.equal(new Set(selections.map(value => value.port)).size, 2);
  for (const value of selections) {
    assert.equal(value.source, 'allocated');
    assert.notEqual(value.port, occupied);
    const owned = await reserveFixturePort({ host: '127.0.0.1', port: value.port, exclusive: true });
    await close(owned); // A leaked allocation probe makes this actual bind fail.
  }
  assert.equal(sentinel.listening, true);
  assert.equal(await (await fetch(`http://127.0.0.1:${occupied}`)).text(), 'owned-sentinel');
});

test('an explicit occupied port is preserved without a probe, fallback or mutation', async t => {
  const occupied = await reserveFixturePort({ host: '127.0.0.1', port: 0 });
  t.after(() => close(occupied));
  const env = { WEBMUX_E2E_PORT: String(portOf(occupied)) };
  const value = await selectPlaywrightPort(env, async () => { throw new Error('explicit selection allocated another listener'); });
  assert.deepEqual(value, { port: portOf(occupied), source: 'explicit' });
  assert.equal(env.WEBMUX_E2E_PORT, String(value.port));
  assert.equal(occupied.listening, true);
});

test('invalid explicit ports refuse before allocation without disclosing their value', async () => {
  for (const value of ['0', '-1', '65536', '1.5', 'PRIVATE_INVALID_PORT']) {
    await assert.rejects(selectPlaywrightPort({ WEBMUX_E2E_PORT: value }, async () => { throw new Error('must not allocate'); }), error => {
      assert(error instanceof Error);
      assert.match(error.message, /WEBMUX_E2E_PORT must select an integer/);
      assert(!error.message.includes('PRIVATE_INVALID_PORT'));
      return true;
    });
  }
});

test('only unavailable IPv6 capability permits a single native IPv4 allocation', async () => {
  for (const code of ['EAFNOSUPPORT', 'EPROTONOSUPPORT', 'EADDRNOTAVAIL']) {
    const calls: ListenOptions[] = [], servers: Server[] = [];
    const value = await selectPlaywrightPort({}, async options => {
      calls.push(options);
      if (options.host === '::') throw Object.assign(new Error('unavailable capability'), { code });
      const server = await reserveFixturePort(options); servers.push(server); return server;
    });
    assert(value.port > 0);
    assert.deepEqual(calls.map(options => options.host), ['::', '0.0.0.0']);
    assert.equal(servers[0].listening, false);
  }
});

test('other native allocation failures retain their original error without fallback or retry', async () => {
  for (const code of ['EACCES', 'EADDRINUSE', 'EMFILE']) {
    const error = Object.assign(new Error('controlled allocation refusal'), { code });
    let calls = 0;
    await assert.rejects(selectPlaywrightPort({}, async () => { calls++; throw error; }), value => value === error);
    assert.equal(calls, 1);
  }
});

test('an invalid native address refuses and still closes the real probe', async () => {
  const server = await reserveFixturePort({ host: '127.0.0.1', port: 0 });
  server.address = () => null;
  await assert.rejects(selectPlaywrightPort({}, async () => server), /did not allocate a TCP port/);
  assert.equal(server.listening, false);
});

test('native close failure is not published as a usable allocation', async () => {
  const server = await reserveFixturePort({ host: '127.0.0.1', port: 0 });
  const error = new Error('controlled close refusal');
  const facade = {
    address: () => server.address(),
    close(callback: (error?: Error) => void) { server.close(() => callback(error)); return this; },
  } as unknown as Server;
  await assert.rejects(selectPlaywrightPort({}, async () => facade), value => value === error);
  assert.equal(server.listening, false);
});

test('custom configuration and metadata commands do not parse or replace application port settings', t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'webmux-port-custom-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const webmux = path.resolve(import.meta.dirname, '..');
  const playwright = createRequire(import.meta.url).resolve('@playwright/test');
  const config = path.join(root, 'playwright.config.mts'), spec = path.join(root, 'case.spec.ts');
  fs.writeFileSync(config, `export default { testDir: ${JSON.stringify(root)}, outputDir: ${JSON.stringify(path.join(root, 'output'))}, workers: 1, reporter: [['list']] };`);
  fs.writeFileSync(spec, `import { test, expect } from ${JSON.stringify(playwright)}; test('custom owns its port contract', () => expect(process.env.WEBMUX_E2E_PORT).toBe('PRIVATE_INVALID_PORT'));`);
  for (const extra of [[], ['--list']]) {
    const result = spawnSync(process.execPath, [path.join(webmux, 'scripts/run-playwright.mts'), '--config', config, path.basename(spec), '--output', path.join(root, 'reports-' + extra.length), ...extra], {
      cwd: webmux, encoding: 'utf8', timeout: 20000, env: { ...process.env, WEBMUX_E2E_PORT: 'PRIVATE_INVALID_PORT' },
    });
    assert.ifError(result.error);
    assert.equal(result.status, 0, result.stderr || result.stdout);
    assert(!result.stderr.includes('Browser fixture port:'));
  }
});
