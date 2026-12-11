// Owned loopback fault server for the verbatim shipped PowerShell downloader.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';

const [ready] = process.argv.slice(2);
assert(ready);
const payload = Buffer.from('verified-winsw-fixture\n');
const requests: Record<string, { kind: string; fresh: boolean; retained: boolean; noCache: boolean }[]> = {};
const secret = 'DO_NOT_LOG_RELEASE_AUTHORIZATION';
const token = (expired: boolean) => ['fixture', Buffer.from(JSON.stringify({
  nbf: expired ? 100 : Math.floor(Date.now() / 1000) - 5,
  exp: expired ? 101 : Math.floor(Date.now() / 1000) + 300,
  opaque: secret,
})).toString('base64url'), secret].join('.');
const server = http.createServer((req, res) => {
  const url = new URL(req.url!, 'http://127.0.0.1');
  if (url.pathname === '/stats') {
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify(requests));
    return;
  }
  const [, name, kind] = url.pathname.split('/');
  assert(name && (kind === 'release' || kind === 'asset'));
  const fresh = /^[a-f0-9]{32}$/.test(url.searchParams.get('webmux_download') ?? '');
  (requests[name] ??= []).push({ kind, fresh, retained: url.searchParams.get('retained') === 'baseline',
    noCache: req.headers['cache-control'] === 'no-cache' && req.headers.pragma === 'no-cache' });
  if (kind === 'release') {
    if (name === 'redirect-host') { res.writeHead(302, { Location: `http://localhost:${(server.address() as { port: number }).port}/${name}/asset` }); res.end(); return; }
    if (name === 'redirect-scheme') { res.writeHead(302, { Location: `ftp://127.0.0.1/${name}/asset` }); res.end(); return; }
    if (name === 'redirect-loop') { res.writeHead(302, { Location: req.url! }); res.end(); return; }
    if (name === 'not-found') { res.writeHead(404); res.end(secret); return; }
    const expired = name === 'persistent-expiry' || (name === 'expiry' && !fresh);
    const gatewayFailure = /^(persistent-)?gateway-(502|503|504)$/.exec(name);
    const gatewayStatus = gatewayFailure && (gatewayFailure[1] || !fresh) ? gatewayFailure[2] : '0';
    res.writeHead(302, { Location: `/${name}/asset?jwt=${token(expired)}&expired=${expired ? '1' : '0'}&gateway=${gatewayStatus}` });
    res.end();
    return;
  }
  if (url.searchParams.get('expired') === '1') { res.writeHead(618); res.end(`jwt:expired ${secret}`); return; }
  const gatewayStatus = Number(url.searchParams.get('gateway'));
  if ([502, 503, 504].includes(gatewayStatus)) { res.writeHead(gatewayStatus); res.end(secret); return; }
  if (name === 'slow-body') {
    res.writeHead(200, { 'Content-Length': 100000 });
    res.flushHeaders();
    res.write('x');
    const interval = setInterval(() => res.write('x'), 100);
    res.on('close', () => clearInterval(interval));
    return;
  }
  if (name === 'oversize') { res.end(Buffer.alloc(5 * 1024 * 1024)); return; }
  res.end(name === 'checksum' ? Buffer.from('wrong bytes') : payload);
});
server.listen(0, '127.0.0.1', () => {
  const address = server.address();
  assert(address && typeof address !== 'string');
  fs.writeFileSync(ready, JSON.stringify({ port: address.port,
    hash: createHash('sha256').update(payload).digest('hex').toUpperCase(), secret }));
});
