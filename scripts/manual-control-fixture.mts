// Test-only peer for the Make environment boundary; never opens application ports.
import fs from 'node:fs';
import path from 'node:path';
import http from 'node:http';
import { Socket } from 'node:net';
import { createHmac, randomBytes, timingSafeEqual } from 'node:crypto';

export async function fixtureOwner(): Promise<void> {
  const home = fs.realpathSync(process.env.WEBMUX_HOME!);
  const instance = randomBytes(16).toString('hex');
  const key = randomBytes(32);
  const contract = 'webmux-manual/v1';
  const record = path.join(home, '.webmux-manual.json');
  const mac = (kind: string, challenge: string) => createHmac('sha256', key)
    .update([contract, kind, instance, String(process.pid), home, challenge].join('\0')).digest('hex');
  const server = http.createServer();
  server.on('upgrade', (request, socket) => {
    if (!(socket instanceof Socket)) { socket.destroy(); return; }
    if (request.url !== '/.webmux-manual/v1' || request.headers.upgrade !== contract) { socket.destroy(); return; }
    socket.write(`HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: ${contract}\r\n\r\n`);
    socket.setTimeout(1000, () => socket.destroy());
    let buffer = '', challenge = '';
    socket.on('error', () => {});
    socket.on('data', chunk => {
      buffer += chunk.toString();
      if (buffer.length > 8192) { socket.destroy(); return; }
      while (buffer.includes('\n')) {
        const index = buffer.indexOf('\n');
        let value: unknown;
        try { value = JSON.parse(buffer.slice(0, index)); } catch { socket.destroy(); return; }
        buffer = buffer.slice(index + 1);
        if (!Array.isArray(value) || value[1] !== instance) { socket.destroy(); return; }
        if (!challenge && value.length === 3 && value[0] === 'probe' && typeof value[2] === 'string' && /^[a-f0-9]{64}$/.test(value[2])) {
          challenge = value[2];
          socket.write(JSON.stringify(['proof', instance, process.pid, home, challenge, mac('proof', challenge)]) + '\n');
        } else if (challenge && value.length === 4 && value[0] === 'stop' && value[2] === challenge
          && typeof value[3] === 'string' && /^[a-f0-9]{64}$/.test(value[3])
          && timingSafeEqual(Buffer.from(value[3], 'hex'), Buffer.from(mac('stop', challenge), 'hex'))) {
          socket.write(JSON.stringify(['stopping', instance, challenge, mac('stopping', challenge)]) + '\n');
          fs.unlinkSync(path.join(home, '.webmux.pid'));
          fs.unlinkSync(record);
          socket.end(JSON.stringify(['stopped', instance, challenge, mac('stopped', challenge)]) + '\n', () => process.exit(0));
        } else { socket.destroy(); return; }
      }
    });
  });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('fixture listener unavailable');
  fs.writeFileSync(record, JSON.stringify([contract, process.pid, home, instance, `http://127.0.0.1:${address.port}`, key.toString('hex')]), { mode: 0o600, flag: 'wx' });
  fs.writeFileSync(path.join(home, '.webmux.pid'), `${process.pid}\n`, { mode: 0o600, flag: 'wx' });
}
