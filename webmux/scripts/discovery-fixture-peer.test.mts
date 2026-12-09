import test from 'node:test';
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import readline from 'node:readline';
import { discoveryPeerTarget, ownedPeerAuditPython } from './discovery-fixture-peer.mts';

test('peer platform preserves the Linux default and requires explicit supported native targets', () => {
  assert.deepEqual(discoveryPeerTarget(undefined), discoveryPeerTarget('linux-arm64'));
  assert.equal(discoveryPeerTarget('darwin-arm64').kernel, 'Darwin');
  assert.equal(discoveryPeerTarget('darwin-arm64').machine, 'arm64');
  for (const value of ['', 'darwin', 'windows-arm64', 'linux-amd64']) assert.throws(() => discoveryPeerTarget(value));
});

test('native socket audit detects an owned UDP socket, its closure, and refuses a different executable', { timeout: 20_000 }, async t => {
  const python = process.platform === 'win32' ? 'python' : 'python3';
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'wm-peer-audit-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const child = spawn(process.execPath, ['--input-type=module', '-e', `
import dgram from 'node:dgram';
const socket = dgram.createSocket('udp4');
socket.bind(0, '127.0.0.1', () => {
  console.log(JSON.stringify({pid:process.pid,exe:process.execPath,port:socket.address().port}));
  process.stdin.once('data', () => socket.close(() => {
    console.log('closed');
    process.stdin.once('data', () => process.exit(0));
  }));
});`], { stdio: ['pipe', 'pipe', 'inherit'] });
  t.after(() => { child.kill(); });
  const lines = readline.createInterface({ input: child.stdout })[Symbol.asyncIterator]();
  const info = JSON.parse((await lines.next()).value!) as { pid: number; exe: string; port: number };
  fs.writeFileSync(path.join(root, 'pid'), String(info.pid));
  // A symlink resolves to the actual child executable, without copying it.
  if (process.platform === 'win32') fs.writeFileSync(path.join(root, 'webmux'), 'unsupported platform fixture');
  else fs.symlinkSync(info.exe, path.join(root, 'webmux'));
  const audit = () => spawnSync(python, ['-c', `${ownedPeerAuditPython}\nr=pathlib.Path(json.load(sys.stdin)['root'])\nprint(json.dumps(owned_peer_udp(r)))`], { input: JSON.stringify({ root }), encoding: 'utf8', timeout: 12_000 });
  const opened = audit();
  if (process.platform === 'win32') {
    assert.notEqual(opened.status, 0);
    assert.match(opened.stderr, /unsupported native process audit platform/);
    return;
  }
  assert.equal(opened.status, 0, opened.stderr);
  const sockets = JSON.parse(opened.stdout) as Array<{ port?: number; endpoint?: string }>;
  assert(sockets.some(s => s.port === info.port || s.endpoint?.endsWith(':' + info.port)));
  child.stdin.write('close\n');
  assert.equal((await lines.next()).value, 'closed');
  const closed = audit();
  assert.equal(closed.status, 0, closed.stderr);
  assert.deepEqual(JSON.parse(closed.stdout), []);
  fs.unlinkSync(path.join(root, 'webmux'));
  fs.writeFileSync(path.join(root, 'webmux'), 'different owned executable');
  const mismatched = audit();
  assert.notEqual(mismatched.status, 0);
  assert.match(mismatched.stderr, /owned executable mismatch/);
});
