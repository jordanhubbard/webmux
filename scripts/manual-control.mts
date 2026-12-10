#!/usr/bin/env node
// Source Make control. A PID file supplies no authority to signal a process.
import fs from 'node:fs';
import path from 'node:path';
import { createConnection } from 'node:net';
import { createHmac, randomBytes, timingSafeEqual } from 'node:crypto';
import { pathToFileURL } from 'node:url';

const contract = 'webmux-manual/v1';
const recordName = '.webmux-manual.json';
const maxFrame = 8192;
const refused = () => new Error('Manual WebMux ownership could not be verified; no process was signalled.');
type Snapshot = { name: string; raw: Buffer; info: fs.BigIntStats };
type Record = { pid: number; home: string; instance: string; endpoint: string; key: Buffer; snapshot: Snapshot };

function same(a: fs.BigIntStats, b: fs.BigIntStats): boolean {
  return a.dev === b.dev && a.ino === b.ino && a.size === b.size && a.mtimeNs === b.mtimeNs && a.ctimeNs === b.ctimeNs;
}

function read(home: string, name: string, limit: number, secret: boolean): Snapshot | null {
  const filename = path.join(home, name);
  let before: fs.BigIntStats;
  try { before = fs.lstatSync(filename, { bigint: true }); }
  catch (error) { if ((error as NodeJS.ErrnoException).code === 'ENOENT') return null; throw refused(); }
  if (!process.getuid || !before.isFile() || before.uid !== BigInt(process.getuid()) || before.size > BigInt(limit)
    || (before.mode & (secret ? 0o077n : 0o022n)) !== 0n) throw refused();
  const fd = fs.openSync(filename, fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW);
  try {
    const opened = fs.fstatSync(fd, { bigint: true });
    if (!same(before, opened)) throw refused();
    const buffer = Buffer.alloc(limit + 1);
    const size = fs.readSync(fd, buffer, 0, buffer.length, 0);
    const after = fs.lstatSync(filename, { bigint: true });
    if (size > limit || !same(opened, after)) throw refused();
    return { name, raw: buffer.subarray(0, size), info: after };
  } finally { fs.closeSync(fd); }
}

function pid(value: Snapshot | null): number | null {
  if (!value) return null;
  const text = new TextDecoder('utf-8', { fatal: true }).decode(value.raw);
  if (!/^[1-9][0-9]{0,9}\n?$/.test(text)) throw refused();
  const number = Number(text);
  if (!Number.isSafeInteger(number) || number <= 1 || number > 2147483647) throw refused();
  return number;
}

function decode(raw: Buffer): unknown {
  try { return JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(raw)); }
  catch { throw refused(); }
}

function record(home: string, snapshot: Snapshot | null): Record | null {
  if (!snapshot) return null;
  const value = decode(snapshot.raw);
  if (!Array.isArray(value) || value.length !== 6 || value[0] !== contract
    || !Number.isSafeInteger(value[1]) || value[1] <= 1 || value[1] > 2147483647
    || typeof value[2] !== 'string' || !path.isAbsolute(value[2]) || value[2].includes('\0')
    || typeof value[3] !== 'string' || !/^[a-f0-9]{32}$/.test(value[3])
    || typeof value[4] !== 'string' || typeof value[5] !== 'string' || !/^[a-f0-9]{64}$/.test(value[5])) throw refused();
  const selected = fs.statSync(home, { bigint: true });
  const saved = fs.statSync(value[2], { bigint: true });
  if (selected.dev !== saved.dev || selected.ino !== saved.ino) throw refused();
  if (value[4] !== '') {
    const url = new URL(value[4]);
    if (url.protocol !== 'http:' || (url.hostname !== '127.0.0.1' && url.hostname !== '[::1]') || !/^[1-9][0-9]{0,4}$/.test(url.port)
      || Number(url.port) > 65535 || url.username || url.password || url.pathname !== '/' || url.search || url.hash) throw refused();
  }
  return { pid: value[1], home: value[2], instance: value[3], endpoint: value[4], key: Buffer.from(value[5], 'hex'), snapshot };
}

function exists(number: number): boolean {
  try { process.kill(number, 0); return true; }
  catch (error) { if ((error as NodeJS.ErrnoException).code === 'ESRCH') return false; throw refused(); }
}

function removeUnchanged(home: string, value: Snapshot | null, secret: boolean): void {
  if (!value) return;
  const current = read(home, value.name, secret ? maxFrame : 32, secret);
  if (!current || !same(value.info, current.info) || !value.raw.equals(current.raw)) throw refused();
  fs.unlinkSync(path.join(home, value.name));
}

function mac(owner: Record, kind: string, challenge: string): string {
  return createHmac('sha256', owner.key).update([contract, kind, owner.instance, String(owner.pid), owner.home, challenge].join('\0')).digest('hex');
}

function authentic(value: unknown, expected: string): boolean {
  return typeof value === 'string' && /^[a-f0-9]{64}$/.test(value)
    && timingSafeEqual(Buffer.from(value, 'hex'), Buffer.from(expected, 'hex'));
}

async function exchange(owner: Record, stop: boolean): Promise<void> {
  if (!owner.endpoint) throw refused();
  const endpoint = new URL(owner.endpoint);
  const host = endpoint.hostname === '[::1]' ? '::1' : '127.0.0.1';
  const socket = createConnection({ host, port: Number(endpoint.port) });
  let buffer = Buffer.alloc(0), failure: Error | undefined, ended = false, acknowledged = false;
  let pending: { header: boolean; resolve: (raw: Buffer) => void; reject: (error: Error) => void } | undefined;
  const drain = () => {
    if (!pending) return;
    const separator = pending.header ? '\r\n\r\n' : '\n';
    const index = buffer.indexOf(separator);
    if (index >= 0) {
      const waiting = pending; pending = undefined;
      if (index > maxFrame) { waiting.reject(refused()); socket.destroy(); return; }
      const raw = buffer.subarray(0, index);
      buffer = buffer.subarray(index + separator.length);
      waiting.resolve(raw);
    } else if (failure || ended) {
      const waiting = pending; pending = undefined; waiting.reject(failure ?? new Error('owner connection ended'));
    } else if (buffer.length > maxFrame) {
      failure = refused(); socket.destroy(); drain();
    }
  };
  const fail = (error: Error) => { failure = error; drain(); socket.destroy(); };
  socket.on('data', chunk => {
    if (typeof chunk === 'string') { fail(refused()); return; }
    if (buffer.length + chunk.length > 2 * maxFrame) { fail(refused()); return; }
    buffer = Buffer.concat([buffer, chunk]); drain();
  });
  socket.on('error', () => fail(refused()));
  socket.on('end', () => { ended = true; drain(); });
  socket.once('connect', () => {
    if (!failure) socket.write(`GET /.webmux-manual/v1 HTTP/1.1\r\nHost: ${endpoint.host}\r\nConnection: Upgrade\r\nUpgrade: ${contract}\r\n\r\n`);
  });
  const read = (header = false) => new Promise<Buffer>((resolve, reject) => {
    if (pending) { reject(refused()); return; }
    pending = { header, resolve, reject }; drain();
  });
  const frame = async () => {
    const value = decode(await read());
    if (!Array.isArray(value)) throw refused();
    return value as unknown[];
  };
  // Preserve the old five-second grace plus half-second forced-exit allowance.
  const timeout = setTimeout(() => fail(refused()), stop ? 5500 : 500);
  try {
    const header = (await read(true)).toString('ascii').split('\r\n');
    if (header[0] !== 'HTTP/1.1 101 Switching Protocols'
      || !header.some(line => line.toLowerCase() === 'upgrade: ' + contract)) throw refused();
    const challenge = randomBytes(32).toString('hex');
    socket.write(JSON.stringify(['probe', owner.instance, challenge]) + '\n');
    let value = await frame();
    if (value.length !== 6 || value[0] !== 'proof' || value[1] !== owner.instance || value[2] !== owner.pid
      || value[3] !== owner.home || value[4] !== challenge || !authentic(value[5], mac(owner, 'proof', challenge))) throw refused();
    if (!stop) return;
    socket.write(JSON.stringify(['stop', owner.instance, challenge, mac(owner, 'stop', challenge)]) + '\n');
    value = await frame();
    if (value.length !== 4 || value[0] !== 'stopping' || value[1] !== owner.instance || value[2] !== challenge
      || !authentic(value[3], mac(owner, 'stopping', challenge))) throw refused();
    acknowledged = true;
    try {
      value = await frame();
      if (value.length !== 4 || value[0] !== 'stopped' || value[1] !== owner.instance || value[2] !== challenge
        || !authentic(value[3], mac(owner, 'stopped', challenge))) throw refused();
    } catch (error) {
      // An authenticated owner may exit itself at its grace boundary. An
      // error/timeout is uncertainty; it never authorizes a PID-based fallback.
      if (!ended || failure || !acknowledged) throw error;
    }
  } finally { clearTimeout(timeout); socket.destroy(); }
}

export async function manualControl(action: string, expectedStartPID?: string): Promise<void> {
  if (!['preflight', 'ready', 'status', 'stop'].includes(action) || !process.env.WEBMUX_HOME || !process.getuid) throw refused();
  let home: string;
  try { home = fs.realpathSync(path.resolve(process.env.WEBMUX_HOME)); }
  catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw refused();
    if (action === 'ready') throw refused();
    if (action !== 'preflight') console.log('webmux is not running');
    return;
  }
  const info = fs.statSync(home, { bigint: true });
  if (!info.isDirectory() || info.uid !== BigInt(process.getuid()) || (info.mode & 0o022n) !== 0n) throw refused();
  const savedPID = read(home, '.webmux.pid', 32, false);
  const number = pid(savedPID);
  const savedRecord = read(home, recordName, maxFrame, true);
  const owner = record(home, savedRecord);
  if (owner && number !== null && owner.pid !== number) throw refused();
  const selectedPID = owner?.pid ?? number;
  if (selectedPID === null || !exists(selectedPID)) {
    if (action !== 'status') {
      removeUnchanged(home, savedPID, false);
      removeUnchanged(home, savedRecord, true);
    }
    if (action === 'ready') throw refused();
    if (action !== 'preflight') console.log('webmux is not running');
    return;
  }
  if (!owner) throw refused();
  if (action === 'ready' && expectedStartPID !== undefined && String(owner.pid) !== expectedStartPID) throw refused();
  if (action === 'preflight') { await exchange(owner, false); throw new Error('WebMux is already running.'); }
  await exchange(owner, action === 'stop');
  if (action === 'stop') {
    // Normal shutdown removes these before its final frame. A forced owned
    // exit may leave its unchanged ephemeral files; never delete a successor.
    const current = read(home, recordName, maxFrame, true);
    if (current && same(current.info, owner.snapshot.info) && current.raw.equals(owner.snapshot.raw)) {
      removeUnchanged(home, savedPID, false);
      removeUnchanged(home, savedRecord, true);
    }
    console.log(`webmux stopped (pid ${owner.pid})`);
  } else console.log(`webmux is running (pid ${owner.pid})`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(fs.realpathSync(process.argv[1])).href) {
  try { await manualControl(process.argv[2] ?? '', process.argv[3]); }
  catch { console.error(refused().message); process.exitCode = 1; }
}
