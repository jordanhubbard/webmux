// Loaded through the official Pi -e interface. The wrapper substitutes this
// invocation's private socket and credential; no user-wide Pi settings change.
import { createServer } from 'node:net';
import { chmodSync } from 'node:fs';
import { createHash, randomUUID, timingSafeEqual } from 'node:crypto';

export function attachPiObserver(pi, config) {
  if (!config || typeof config.socket !== 'string' || !config.socket.startsWith('/') ||
      typeof config.token !== 'string' || !/^[a-f0-9]{64}$/.test(config.token)) throw new Error('Invalid WebMux Pi observer configuration');
  let context, server, generation = '', run = '', phase = 'idle', closed = false;
  const intents = new Map();
  const sameSecret = value => typeof value === 'string' && /^[a-f0-9]{64}$/.test(value) &&
    timingSafeEqual(Buffer.from(value), Buffer.from(config.token));
  const snapshot = () => ({
    session: context.sessionManager.getSessionId(), file: context.sessionManager.getSessionFile() || '',
    directory: context.cwd, generation, run, phase: context.isIdle() ? 'idle' : phase,
  });
  const findIntent = id => {
    if (intents.has(id)) return intents.get(id);
    let found;
    for (const entry of context.sessionManager.getEntries()) {
      if (entry.type !== 'custom' || entry.customType !== 'webmux-evaluator-intent' ||
          entry.data?.id !== id || entry.data?.generation !== generation) continue;
      if (typeof entry.data.text !== 'string' || Buffer.byteLength(entry.data.text) > 4096 ||
          typeof entry.data.run !== 'string' || !/^[a-f0-9-]{36}$/.test(entry.data.run)) return { ambiguous: true };
      if (found) return { ambiguous: true };
      found = entry.data;
    }
    return found;
  };
  const receipt = id => {
    const intent = findIntent(id);
    if (!intent || intent.ambiguous) return undefined;
    // message_end runs before SessionManager persists the native custom entry.
    // Read the actual journal tree on demand, never ACK from that event alone.
    const entry = context.sessionManager.getEntries().find(e => e.type === 'custom_message' &&
      e.customType === 'webmux-evaluator' && e.details?.id === id && e.details?.generation === generation &&
      e.details?.run === intent.run && e.content === intent.text);
    return { id, outcome: entry ? 'journaled' : 'queued', entry: entry?.id || '', run: intent.run,
      generation, digest: createHash('sha256').update(intent.text).digest('hex') };
  };
  pi.on('agent_start', (_event, ctx) => {
    context = ctx;
    // Native journal readback remains available after cache eviction. An old
    // request ID cannot become a fresh input merely because another run began.
    for (const id of intents.keys()) if (receipt(id)?.outcome === 'journaled') intents.delete(id);
    run = randomUUID(); phase = 'active';
  });
  // Exclude retry/compaction gaps from write authority. A later native run
  // receives a new run ID; it cannot inherit an earlier run's advice permit.
  pi.on('agent_end', (_event, ctx) => { context = ctx; phase = 'waiting'; });
  pi.on('agent_settled', (_event, ctx) => { context = ctx; phase = 'idle'; });
  pi.on('session_start', async (_event, ctx) => {
    context = ctx; closed = false; generation = randomUUID(); run = ''; phase = 'idle'; intents.clear();
    server = createServer(connection => {
      connection.setEncoding('utf8');
      connection.setTimeout(1500, () => connection.destroy());
      let raw = '', handled = false;
      connection.on('error', () => {});
      connection.on('data', chunk => {
        if (handled) return;
        raw += chunk;
        if (Buffer.byteLength(raw) > 16384) { handled = true; connection.destroy(); return; }
        const newline = raw.indexOf('\n');
        if (newline < 0) return;
        handled = true;
        let q;
        try { q = JSON.parse(raw.slice(0, newline)); } catch { connection.destroy(); return; }
        if (!sameSecret(q.token) || typeof q.nonce !== 'string' || !/^[a-f0-9]{32}$/.test(q.nonce) || closed) {
          connection.destroy(); return;
        }
        const reply = value => connection.end(JSON.stringify({ nonce: q.nonce, ...value }) + '\n');
        if (q.operation === 'status') { reply({ status: snapshot() }); return; }
        if (q.operation === 'receipt') {
          const found = receipt(q.id);
          reply({ receipt: q.session === context.sessionManager.getSessionId() && q.generation === generation &&
            found?.run === q.run ? found : null }); return;
        }
        if (q.operation !== 'steer' || q.session !== context.sessionManager.getSessionId() ||
            q.generation !== generation || q.run !== run || phase !== 'active' || context.isIdle() ||
            typeof q.id !== 'string' || !/^[A-Za-z0-9_.:-]{1,128}$/.test(q.id) || typeof q.text !== 'string' ||
            !q.text.trim() || Buffer.byteLength(q.text) > 4096 || /[\x00-\x08\x0b-\x1f\x7f]/.test(q.text)) {
          reply({ refused: true }); return;
        }
        // One uncertain dispatch blocks further writes for this invocation.
        // Repeating an ID returns readback; it never resubmits native input.
        const old = findIntent(q.id);
        if (old) {
          reply(old.text === q.text && old.run === q.run ? { receipt: receipt(q.id) } : { refused: true }); return;
        }
        if ([...intents.keys()].some(id => receipt(id)?.outcome === 'queued') || intents.size >= 128) {
          reply({ refused: true }); return;
        }
        try {
          // Journal intent before enqueue. The controller also retains its own
          // durable intent; an uncertain response must be resolved by readback.
          pi.appendEntry('webmux-evaluator-intent', { id: q.id, generation, run, text: q.text });
          intents.set(q.id, { text: q.text, run });
          // In 0.84.2 triggerTurn:false bypasses native steering even while
          // streaming. Omit it, and keep this idle check synchronous with send.
          pi.sendMessage({ customType: 'webmux-evaluator', content: q.text, display: true,
            details: { id: q.id, generation, run } }, { deliverAs: 'steer' });
          reply({ receipt: receipt(q.id) });
        } catch { reply({ uncertain: true }); }
      });
    });
    server.maxConnections = 8;
    await new Promise((resolve, reject) => {
      server.once('error', reject); server.listen(config.socket, resolve);
    });
    chmodSync(config.socket, 0o600);
  });
  pi.on('session_shutdown', async () => {
    closed = true; phase = 'idle';
    if (server) await new Promise(resolve => server.close(resolve));
  });
}

export default function(pi) {
  attachPiObserver(pi, /* WEBMUX_PI_CONFIGURATION */ null);
}
