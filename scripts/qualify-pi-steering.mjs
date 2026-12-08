#!/usr/bin/env node
// Opt-in native qualification, not a production steering endpoint. Uses the
// installed, unmodified Pi binary and a loopback fake provider; no paid calls.
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { createServer, request } from 'node:http';
import { mkdtemp, mkdir, writeFile, readFile, chmod } from 'node:fs/promises';
import { randomUUID, randomBytes } from 'node:crypto';
import { join, resolve } from 'node:path';
import { once } from 'node:events';

const binary = process.env.WEBMUX_PI_BINARY || 'pi';
const appendOnly = process.argv.includes('--append-only');
const tui = process.argv.includes('--tui');
const version = execFileSync(binary, ['--version'], { encoding: 'utf8', timeout: 10000 }).trim();
assert.equal(version, '0.84.2', 'Qualify another official version explicitly before changing this guard');
const root = await mkdtemp('/tmp/wmpi-');
await chmod(root, 0o700);
const socket = join(root, 's');
const token = randomBytes(32).toString('hex');
const session = randomUUID();
const marker = `WebMux independent evaluator: qualification-${randomUUID()}`;
const messages = [];
let releaseFirst;
const firstGate = new Promise(r => { releaseFirst = r; });
let child;
let stderr = '';
const provider = createServer(async (req, res) => {
  try {
    assert.equal(req.url, '/v1/chat/completions');
    let raw = '';
    for await (const chunk of req) {
      raw += chunk;
      assert.ok(raw.length < 2 ** 20);
    }
    const body = JSON.parse(raw);
    messages.push(body.messages);
    if (messages.length === 1) await firstGate;
    assert.ok(messages.length <= 2, 'Unexpected automatic continuation');
    const content = messages.length === 1 ? 'Initial response.' : 'Steering received.';
    res.writeHead(200, { 'content-type': 'text/event-stream' });
    for (const delta of [{ role: 'assistant', content }, {}]) {
      res.write(`data: ${JSON.stringify({ id: 'fixture', object: 'chat.completion.chunk', created: 1, model: 'fixture', choices: [{ index: 0, delta, finish_reason: delta.content ? null : 'stop' }] })}\n\n`);
    }
    res.end('data: [DONE]\n\n');
  } catch (error) {
    stderr += String(error);
    res.writeHead(500).end();
  }
});

// This extension is intentionally fixture-local. A production implementation
// still needs WebMux mode/grant validation, peer identity and durable dispatch.
const extension = `
import { createServer } from 'node:http';
import { chmodSync } from 'node:fs';
export default function(pi) {
  let context, run = '', active = false, server;
  const seen = new Set();
  pi.on('agent_start', (_event, ctx) => { context = ctx; active = true; run = crypto.randomUUID(); });
  pi.on('agent_settled', (_event, ctx) => { context = ctx; active = false; });
  pi.on('session_start', async (_event, ctx) => {
    context = ctx;
    server = createServer(async (req, res) => {
      res.setHeader('content-type', 'application/json');
      const reply = (code, value) => { res.writeHead(code); res.end(JSON.stringify(value)); };
      if (req.headers.authorization !== 'Bearer ' + ${JSON.stringify(token)}) return reply(403, {});
      if (req.method === 'GET' && req.url === '/status') return reply(200, {
        session: context.sessionManager.getSessionId(), file: context.sessionManager.getSessionFile(),
        run, active, idle: context.isIdle(),
        entries: context.sessionManager.getEntries().filter(e => e.type === 'custom_message').map(e => ({id: e.id, customType: e.customType, details: e.details}))
      });
      if (req.method === 'POST' && req.url === '/exit') { reply(200, {}); setTimeout(() => context.shutdown(), 0); return; }
      if (req.method !== 'POST' || req.url !== '/steer') return reply(404, {});
      let raw = '';
      for await (const chunk of req) { raw += chunk; if (raw.length > 8192) return reply(413, {}); }
      let q; try { q = JSON.parse(raw); } catch { return reply(400, {}); }
      if (!active || context.isIdle() || q.run !== run || q.session !== context.sessionManager.getSessionId()) return reply(409, {});
      if (seen.has(q.id)) return reply(409, {});
      seen.add(q.id);
      pi.appendEntry('webmux-fixture-intent', { id: q.id, run });
      pi.sendMessage({ customType: 'webmux-evaluator', content: q.text, display: true, details: { id: q.id, run } }, ${appendOnly ? "{ deliverAs: 'steer', triggerTurn: false }" : "{ deliverAs: 'steer' }"});
      reply(202, { queued: true });
    });
    await new Promise((resolve, reject) => { server.once('error', reject); server.listen(${JSON.stringify(socket)}, resolve); });
    chmodSync(${JSON.stringify(socket)}, 0o600);
  });
  pi.on('session_shutdown', async () => { active = false; if (server) await new Promise(resolve => server.close(resolve)); });
}
`;

async function control(path, body, credential = token) {
  return await new Promise((resolve, reject) => {
    const req = request({ socketPath: socket, path, method: body ? 'POST' : 'GET', headers: { authorization: `Bearer ${credential}` }, timeout: 1500 }, res => {
      let raw = '';
      res.on('data', chunk => { raw += chunk; });
      res.on('end', () => resolve({ status: res.statusCode, body: JSON.parse(raw) }));
    });
    req.on('error', reject);
    req.on('timeout', () => req.destroy(new Error('control deadline')));
    req.end(body ? JSON.stringify(body) : undefined);
  });
}
async function until(check) {
  const deadline = Date.now() + 20000;
  while (Date.now() < deadline) {
    if (child?.exitCode !== null && child?.exitCode !== undefined) throw new Error(`Pi exited early: ${stderr}`);
    const value = await check();
    if (value) return value;
    await new Promise(r => setTimeout(r, 30));
  }
  throw new Error(`Qualification deadline: ${stderr}`);
}

try {
  provider.listen(0, '127.0.0.1');
  await once(provider, 'listening');
  const agentDir = join(root, 'agent');
  const cwd = join(root, 'project');
  await mkdir(agentDir); await mkdir(cwd);
  await writeFile(join(agentDir, 'models.json'), JSON.stringify({ providers: { 'webmux-fixture': {
    baseUrl: `http://127.0.0.1:${provider.address().port}/v1`, api: 'openai-completions', apiKey: 'fixture-only',
    models: [{ id: 'fixture', reasoning: false, input: ['text'], contextWindow: 32000, maxTokens: 1000,
      compat: { supportsDeveloperRole: false, supportsReasoningEffort: false } }]
  } } }));
  const extensionPath = join(root, 'extension.mjs');
  await writeFile(extensionPath, extension);
  // An allowlist prevents production credentials and provider environment from
  // entering the fixture. The home/project/config trees are all isolated.
  const args = ['--offline', '--no-extensions', '--no-context-files', '--no-skills', '--no-prompt-templates', '--no-themes',
    '-e', extensionPath, '--provider', 'webmux-fixture', '--model', 'fixture', '--session-id', session,
    '--session-dir', join(root, 'sessions'), '--no-tools', ...(tui ? [] : ['--print']), 'Preserve this original task. Reply briefly.'];
  // Python supplies an actual Unix PTY, not Pi's RPC mode or an emulated CLI.
  const program = tui ? 'python3' : binary;
  const broker = `import os,pty,signal,sys
fork = pty.fork
def tracked_fork():
    pid, fd = fork()
    if pid > 0:
        signal.signal(signal.SIGTERM, lambda *_: os.kill(pid, signal.SIGKILL))
    return pid, fd
pty.fork = tracked_fork
sys.exit(os.waitstatus_to_exitcode(pty.spawn(sys.argv[1:])))
`;
  const launchArgs = tui ? ['-u', '-c', broker, binary, ...args] : args;
  child = spawn(program, launchArgs, {
    cwd, env: { PATH: process.env.PATH, HOME: root, TMPDIR: root, PI_CODING_AGENT_DIR: agentDir, PI_OFFLINE: '1', TERM: tui ? 'xterm-256color' : 'dumb' },
    stdio: ['pipe', 'pipe', 'pipe']
  });
  const exited = once(child, 'exit');
  child.stdout.on('data', chunk => {
    if (tui && chunk.toString().includes('\x1b[6n')) child.stdin.write('\x1b[1;1R');
  });
  child.stderr.on('data', chunk => { stderr += chunk; });
  await until(async () => messages.length === 1);
  const state = await until(async () => {
    try { const s = await control('/status'); return s.body.active && !s.body.idle && s.body; } catch { return false; }
  });
  assert.equal(state.session, session);
  const advice = { session, run: state.run, id: randomUUID(), text: marker };
  assert.equal((await control('/steer', advice, 'wrong')).status, 403);
  assert.equal((await control('/steer', { ...advice, run: randomUUID() })).status, 409);
  assert.equal((await control('/steer', { ...advice, session: randomUUID() })).status, 409);
  assert.equal((await control('/steer', advice)).status, 202);
  assert.equal((await control('/steer', advice)).status, 409);
  assert.equal(messages.length, 1, 'Queuing must not release the active provider request');
  releaseFirst();
  if (tui) {
    await until(async () => {
      const s = await control('/status'); return !s.body.active && s.body.idle && s.body;
    });
    assert.equal((await control('/steer', { ...advice, id: randomUUID() })).status, 409, 'Idle Pi must refuse steering');
    await control('/exit', {});
  }
  const result = await Promise.race([exited, new Promise((_, reject) => { const t = setTimeout(() => reject(new Error('Pi shutdown deadline')), 20000); t.unref(); })]);
  assert.equal(result[0], 0, stderr);
  assert.equal(messages.length, appendOnly ? 1 : 2);
  if (!appendOnly) assert.ok(JSON.stringify(messages[1]).includes(marker), 'Advice absent from actual next model request');
  const journal = (await readFile(state.file, 'utf8')).trim().split('\n').map(line => JSON.parse(line));
  const receipts = journal.filter(e => e.type === 'custom_message' && e.customType === 'webmux-evaluator' && e.details?.id === advice.id);
  assert.equal(receipts.length, 1);
  assert.equal(receipts[0].details.run, state.run);
  assert.equal(receipts[0].content, marker);
  assert.equal(journal[0].id, session);
  const firstAssistant = journal.findIndex(e => e.type === 'message' && e.message?.role === 'assistant');
  const adviceEntry = journal.indexOf(receipts[0]);
  assert.ok(appendOnly ? adviceEntry < firstAssistant : adviceEntry > firstAssistant,
    'Native steering must be journaled after the current assistant turn');
  const receipt = { schema: 'webmux-pi-steering-qualification-v1', version, passed: true,
    mode: tui ? 'official-interactive-pty-with-extension' : 'official-print-with-extension', delivery: appendOnly ? 'append-only-negative-control' : 'native-steer', requests: messages.length, customJournalEntries: receipts.length,
    controls: ['bad-credential-refused', 'stale-run-refused', 'other-session-refused', 'duplicate-refused', 'active-request-remains-pending', appendOnly ? 'journal-does-not-prove-model-delivery' : 'next-model-request', 'native-journal', 'original-session-preserved'],
    limitations: ['not production integration', ...(tui ? [] : ['interactive TUI not exercised']), 'no mode or grant revocation qualification', 'no goal or stop authority'] };
  if (tui) receipt.controls.push('idle-refused');
  const destination = resolve(process.argv.slice(2).find(arg => !arg.startsWith('--')) || join(root, 'receipt.json'));
  await writeFile(destination, JSON.stringify(receipt, null, 2) + '\n');
  console.log(JSON.stringify({ root, receipt: destination, ...receipt }));
} finally {
  releaseFirst();
  if (child && child.exitCode === null) { child.kill('SIGTERM'); await once(child, 'exit'); }
  provider.closeAllConnections();
  await new Promise(r => provider.close(r));
  await writeFile(join(root, 'stderr.log'), stderr, { mode: 0o600 });
}
