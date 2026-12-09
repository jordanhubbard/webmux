import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn, spawnSync } from 'node:child_process';
import { test } from 'node:test';
import { createServer } from 'node:net';
import { createHmac, randomBytes } from 'node:crypto';

test('public manual stop preserves foreign processes and malformed PID records', { skip: process.platform === 'win32' }, async () => {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'wm955-'));
  const root = path.resolve(import.meta.dirname, '..');
  const child = spawn(process.execPath, ['-e', 'setInterval(() => {}, 1000)'], { stdio: 'ignore' });
  const exited = new Promise<void>(resolve => child.once('exit', () => resolve()));
  const filename = path.join(home, '.webmux.pid');
  const run = () => spawnSync('make', ['--no-print-directory', 'stop', 'SVC_INSTALLED=false', `WEBMUX_HOME=${home}`, `NODE=${process.execPath}`], {
    cwd: root, encoding: 'utf8', timeout: 10000,
  });
  try {
    assert(child.pid && child.pid > 1);
    for (const value of [`${child.pid}\n`, '0\n', '1\n', '-1\n', `-${child.pid}\n`, `${child.pid}\n${child.pid}\n`, 'invalid\n']) {
      fs.writeFileSync(filename, value, { mode: 0o600 });
      const result = run();
      assert.ifError(result.error);
      assert.notEqual(result.status, 0, `accepted ${JSON.stringify(value)}`);
      assert.match(result.stderr, /ownership could not be verified/);
      assert.equal(fs.readFileSync(filename, 'utf8'), value, 'unverified record changed');
      assert.equal(child.exitCode, null);
      assert.doesNotThrow(() => process.kill(child.pid!, 0), 'foreign child was stopped');
    }
    fs.unlinkSync(filename);
    const target = path.join(home, 'preserved');
    fs.writeFileSync(target, `${child.pid}\n`);
    fs.symlinkSync(target, filename);
    assert.notEqual(run().status, 0);
    assert(fs.lstatSync(filename).isSymbolicLink());
    assert.equal(fs.readFileSync(target, 'utf8'), `${child.pid}\n`);
  } finally {
    // Only this ChildProcess handle is used for cleanup; no PID-file authority.
    child.kill();
    await exited;
    fs.rmSync(home, { recursive: true, force: true });
  }
});

test('manual readiness refuses an absent owner while stop remains idempotent', { skip: process.platform === 'win32' }, () => {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'wm955-'));
  const run = (action: string) => spawnSync(process.execPath, [path.join(import.meta.dirname, 'manual-control.mts'), action], {
    env: { ...process.env, WEBMUX_HOME: home }, encoding: 'utf8', timeout: 10000,
  });
  try {
    assert.notEqual(run('ready').status, 0, 'absent server reported ready');
    const alias = path.join(home, 'control.mts');
    fs.symlinkSync(path.join(import.meta.dirname, 'manual-control.mts'), alias);
    const aliased = spawnSync(process.execPath, [alias, 'ready'], {
      env: { ...process.env, WEBMUX_HOME: home }, encoding: 'utf8', timeout: 10000,
    });
    assert.notEqual(aliased.status, 0, 'symlink invocation skipped the control command');
    assert.equal(run('preflight').status, 0);
    assert.equal(run('stop').status, 0);
    assert.equal(run('stop').status, 0);
  } finally { fs.rmSync(home, { recursive: true, force: true }); }
});

test('client sends no stop after wrong instance, PID, home, challenge or proof', { skip: process.platform === 'win32' }, async () => {
  const home = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'wm955-')));
  const contract = 'webmux-manual/v1', instance = randomBytes(16).toString('hex'), key = randomBytes(32);
  let fault = 0, stopSeen = false;
  const server = createServer(socket => {
    let buffer = '', upgraded = false;
    socket.on('error', () => {});
    socket.on('data', chunk => {
      buffer += chunk.toString();
      if (!upgraded) {
        const index = buffer.indexOf('\r\n\r\n');
        if (index < 0) return;
        buffer = buffer.slice(index + 4); upgraded = true;
        socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: ${contract}\r\n\r\n`);
      }
      while (buffer.includes('\n')) {
        const index = buffer.indexOf('\n');
        const value = JSON.parse(buffer.slice(0, index)) as string[];
        buffer = buffer.slice(index + 1);
        if (value[0] === 'stop') { stopSeen = true; socket.destroy(); return; }
        const challenge = value[2]!;
        const proof: unknown[] = ['proof', instance, process.pid, home, challenge,
          createHmac('sha256', key).update([contract, 'proof', instance, String(process.pid), home, challenge].join('\0')).digest('hex')];
        if (fault < proof.length) proof[fault] = 'incorrect';
        socket.write(JSON.stringify(proof) + '\n');
      }
    });
  });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    const address = server.address();
    assert(address && typeof address !== 'string');
    const raw = JSON.stringify([contract, process.pid, home, instance, `http://127.0.0.1:${address.port}`, key.toString('hex')]);
    const record = path.join(home, '.webmux-manual.json');
    fs.writeFileSync(record, raw, { mode: 0o600 });
    fault = 6;
    for (const selectedPID of [process.pid + 1, process.pid]) {
      const child = spawn(process.execPath, [path.join(import.meta.dirname, 'manual-control.mts'), 'ready', String(selectedPID)], {
        env: { ...process.env, WEBMUX_HOME: home }, stdio: 'ignore',
      });
      const status = await new Promise<number | null>((resolve, reject) => { child.once('error', reject); child.once('exit', resolve); });
      assert.equal(status, selectedPID === process.pid ? 0 : 1, 'readiness did not bind to the specified startup PID');
    }
    for (fault = 0; fault < 6; fault++) {
      const child = spawn(process.execPath, [path.join(import.meta.dirname, 'manual-control.mts'), 'stop'], {
        env: { ...process.env, WEBMUX_HOME: home }, stdio: 'ignore',
      });
      const status = await new Promise<number | null>((resolve, reject) => { child.once('error', reject); child.once('exit', resolve); });
      assert.notEqual(status, 0, `accepted corrupt proof field ${fault}`);
      assert.equal(stopSeen, false, 'stop sent to an unverified peer');
      assert.equal(fs.readFileSync(record, 'utf8'), raw);
    }
  } finally {
    await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
    fs.rmSync(home, { recursive: true, force: true });
  }
});

test('failed default executable preparation prevents manual launch', { skip: process.platform === 'win32' }, () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'wm955-'));
  const source = path.resolve(import.meta.dirname, '..');
  const home = path.join(root, 'state'), log = path.join(root, 'calls');
  try {
    fs.mkdirSync(path.join(root, 'webmux/bin'), { recursive: true });
    fs.mkdirSync(path.join(root, 'scripts'));
    fs.copyFileSync(path.join(source, 'Makefile'), path.join(root, 'Makefile'));
    fs.copyFileSync(path.join(source, 'scripts/manual-control.mts'), path.join(root, 'scripts/manual-control.mts'));
    fs.writeFileSync(path.join(root, 'webmux/bin/webmux'), '#!/bin/sh\nprintf "%s\\n" "$*" >> "$WEBMUX_PREPARE_LOG"\nexit 9\n', { mode: 0o700 });
    const result = spawnSync('/bin/sh', ['-c', 'umask 000; exec make "$@"', 'manual-preparation', '--no-print-directory', '-o', 'check-tmux', '_start_manual', `WEBMUX_HOME=${home}`, `NODE=${process.execPath}`], {
      cwd: root, env: { ...process.env, WEBMUX_PREPARE_LOG: log }, encoding: 'utf8', timeout: 10000,
    });
    assert.ifError(result.error);
    assert.notEqual(result.status, 0);
    assert.equal(fs.readFileSync(log, 'utf8'), '--manual-control-prepare\n', 'application launched after preparation failure');
    assert.equal(fs.statSync(home).mode & 0o777, 0o700, 'new manual home inherited writable permissions');
    assert(!fs.existsSync(path.join(home, '.webmux.pid')));
    assert(!fs.existsSync(path.join(home, '.webmux-manual.json')));
  } finally { fs.rmSync(root, { recursive: true, force: true }); }
});
