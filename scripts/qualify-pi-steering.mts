#!/usr/bin/env node
// Opt-in native qualification, not a production steering endpoint. Uses the
// installed, unmodified Pi binary and a loopback fake provider; no paid calls.
import assert from 'node:assert/strict';
import { spawn, execFileSync, type ChildProcessWithoutNullStreams } from 'node:child_process';
import { createServer } from 'node:http';
import { connect } from 'node:net';
import { mkdtemp, mkdir, writeFile, readFile, chmod } from 'node:fs/promises';
import { randomUUID, randomBytes } from 'node:crypto';
import { join, resolve } from 'node:path';
import { once } from 'node:events';
import { fileURLToPath } from 'node:url';

interface NativeState { session: string; generation: string; run: string; file: string; phase: string; active: boolean; idle: boolean }
interface Receipt { outcome: string }
interface ControlResult { status: number; body: Partial<NativeState> & { receipt?: Receipt } }
interface JournalEntry { type: string; customType?: string; id?: string; details?: { id?: string; run?: string }; content?: string; message?: {role?: string} }

const binary = process.env.WEBMUX_PI_BINARY || 'pi';
const appendOnly = process.argv.includes('--append-only');
const tui = process.argv.includes('--tui');
const laterRun = process.argv.includes('--later-run');
assert.ok(!laterRun || tui, '--later-run requires the interactive TUI');
const version = execFileSync(binary, ['--version'], { encoding: 'utf8', timeout: 10000 }).trim();
assert.equal(version, '0.84.2', 'Qualify another official version explicitly before changing this guard');
const root = await mkdtemp('/tmp/wmpi-');
await chmod(root, 0o700);
const socket = join(root, 's');
const token = randomBytes(32).toString('hex');
const session = randomUUID();
const marker = `WebMux independent evaluator: qualification-${randomUUID()} café 🧭`;
const messages: unknown[] = [];
let releaseFirst!: () => void;
const firstGate = new Promise<void>(r => { releaseFirst = r; });
let child: ChildProcessWithoutNullStreams | undefined;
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
    assert.ok(messages.length <= (laterRun ? 3 : 2), 'Unexpected automatic continuation');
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

// Exercise the production WebMux extension, with a fixture-only graceful exit
// hook. The negative control changes only our extension's send options; Pi's
// installed code is never changed.
const productionPath = fileURLToPath(new URL('../webmux/server/internal/recovery/pi_extension.mts', import.meta.url));
let production = await readFile(productionPath, 'utf8');
if (appendOnly) {
  const needle = "{ deliverAs: 'steer' }";
  assert.equal(production.split(needle).length, 2);
  production = production.replace(needle, "{ deliverAs: 'steer', triggerTurn: false }");
}
const productionCopy = join(root, 'pi_extension.mts');
await writeFile(productionCopy, production, { mode: 0o600 });
const extension = `
import { attachPiObserver } from ${JSON.stringify(productionCopy)};
export default function(pi) {
  attachPiObserver(pi, ${JSON.stringify({socket, token})});
  ${tui ? "pi.on('agent_settled', (_event, ctx) => { setTimeout(() => ctx.shutdown(), 2000); });" : ''}
}
`;

async function control(path: string, body: Record<string, unknown> = {}, credential = token): Promise<ControlResult> {
  return await new Promise<ControlResult>((resolve, reject) => {
    const connection = connect(socket);
    let raw = '';
    connection.setTimeout(1500, () => connection.destroy(new Error('control deadline')));
    connection.on('error', reject);
    connection.on('connect', () => {
      const raw = Buffer.from(JSON.stringify({ token: credential, nonce: randomBytes(16).toString('hex'),
        operation: path.slice(1), ...body }) + '\n');
      const split = raw.indexOf(Buffer.from('🧭'));
      if (split < 0) connection.write(raw);
      else {
        // Split a Unicode code point across writes; the native socket decoder
        // must preserve the exact advice rather than corrupting its identity.
        connection.write(raw.subarray(0, split + 1));
        setTimeout(() => { if (!connection.destroyed) connection.write(raw.subarray(split + 1)); }, 10);
      }
    });
    connection.on('data', chunk => { raw += chunk; });
    connection.on('end', () => {
      if (!raw) { resolve({status: 403, body: {}}); return; }
      try {
        const value = JSON.parse(raw);
        if (value.status) {
          const state = value.status;
          resolve({ status: 200, body: { ...state, active: state.phase === 'active', idle: state.phase === 'idle' } });
        } else resolve({status: value.refused ? 409 : value.receipt ? 202 : 500, body: value});
      } catch (error) { reject(error); }
    });
  });
}
async function malformed(payload: unknown): Promise<void> {
  const connection = connect(socket);
  connection.setTimeout(1500, () => connection.destroy(new Error('malformed-control deadline')));
  await once(connection, 'connect');
  const closed = once(connection, 'close');
  connection.end(JSON.stringify(payload) + '\n');
  await closed;
}
async function until<T>(check: () => Promise<T | false | undefined>): Promise<T> {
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
    baseUrl: `http://127.0.0.1:${(provider.address() as import('node:net').AddressInfo).port}/v1`, api: 'openai-completions', apiKey: 'fixture-only',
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
    if (tui && child && chunk.toString().includes('\x1b[6n')) child.stdin.write('\x1b[1;1R');
  });
  child.stderr.on('data', chunk => { stderr += chunk; });
  await until(async () => messages.length === 1);
  const state = await until(async () => {
    try { const s = await control('/status'); return s.body.active && !s.body.idle && s.body; } catch { return false; }
  });
  for (const payload of [null, [], "invalid-request"]) await malformed(payload);
  assert.equal((await control('/status')).status, 200, 'Malformed local input must not stop Pi');
  assert.equal(state.session, session);
  assert.ok(state.file);
  const advice = { session, generation: state.generation, run: state.run, id: randomUUID(), text: marker };
  assert.equal((await control('/steer', advice, 'wrong')).status, 403);
  assert.equal((await control('/steer', { ...advice, run: randomUUID() })).status, 409);
  assert.equal((await control('/steer', { ...advice, session: randomUUID() })).status, 409);
  const queued = await control('/steer', advice);
  assert.equal(queued.status, 202);
  assert.ok(queued.body.receipt);
  assert.equal(queued.body.receipt.outcome, appendOnly ? 'journaled' : 'queued');
  assert.deepEqual((await control('/steer', advice)).body.receipt, queued.body.receipt, 'Retry must return readback without replay');
  assert.equal(messages.length, 1, 'Queuing must not release the active provider request');
  releaseFirst();
  if (tui) {
    await until(async () => {
      const s = await control('/status'); return !s.body.active && s.body.idle && s.body;
    });
    assert.equal((await control('/steer', { ...advice, id: randomUUID() })).status, 409, 'Idle Pi must refuse steering');
    if (laterRun) {
      child.stdin.write('Additional qualification turn.\r');
      await until(async () => messages.length === (appendOnly ? 2 : 3));
      const later = await until(async () => {
        const s = await control('/status'); return !s.body.active && s.body.idle && s.body.run !== state.run && s.body;
      });
      assert.equal(later.generation, state.generation);
      assert.notEqual(later.run, state.run);
    }
    const receipt = await control('/receipt', {id: advice.id, session, generation: state.generation, run: state.run});
    assert.equal(receipt.body.receipt?.outcome, 'journaled');
  }
  const result = await Promise.race([exited, new Promise<never>((_, reject) => { const t = setTimeout(() => reject(new Error('Pi shutdown deadline')), 20000); t.unref(); })]);
  assert.equal(result[0], 0, stderr);
  assert.equal(messages.length, (appendOnly ? 1 : 2) + (laterRun ? 1 : 0));
  if (!appendOnly) assert.ok(JSON.stringify(messages[1]).includes(marker), 'Advice absent from actual next model request');
  const journal = (await readFile(state.file, 'utf8')).trim().split('\n').map(line => JSON.parse(line) as JournalEntry);
  const receipts = journal.filter(e => e.type === 'custom_message' && e.customType === 'webmux-evaluator' && e.details?.id === advice.id);
  assert.equal(receipts.length, 1);
  assert.equal(receipts[0].details?.run, state.run);
  assert.equal(receipts[0].content, marker);
  assert.equal(journal[0].id, session);
  const firstAssistant = journal.findIndex(e => e.type === 'message' && e.message?.role === 'assistant');
  const adviceEntry = journal.indexOf(receipts[0]);
  assert.ok(appendOnly ? adviceEntry < firstAssistant : adviceEntry > firstAssistant,
    'Native steering must be journaled after the current assistant turn');
  const receipt = { schema: 'webmux-pi-steering-qualification-v1', version, passed: true,
    mode: tui ? 'official-interactive-pty-with-extension' : 'official-print-with-extension', delivery: appendOnly ? 'append-only-negative-control' : 'native-steer', requests: messages.length, customJournalEntries: receipts.length,
    controls: ['malformed-protocol-refused', 'bad-credential-refused', 'stale-run-refused', 'other-session-refused', 'duplicate-readback-without-replay', 'active-request-remains-pending', appendOnly ? 'journal-does-not-prove-model-delivery' : 'next-model-request', 'native-journal', 'original-session-preserved'],
    limitations: ['not production integration', ...(tui ? [] : ['interactive TUI not exercised']), 'no mode or grant revocation qualification', 'no goal or stop authority'] };
  if (tui) receipt.controls.push('idle-refused');
  if (laterRun) receipt.controls.push('prior-run-native-journal-readback');
  const destination = resolve(process.argv.slice(2).find(arg => !arg.startsWith('--')) || join(root, 'receipt.json'));
  await writeFile(destination, JSON.stringify(receipt, null, 2) + '\n');
  console.log(JSON.stringify({ root, receipt: destination, ...receipt }));
} finally {
  releaseFirst();
  if (child && child.exitCode === null) { child.kill('SIGTERM'); await once(child, 'exit'); }
  provider.closeAllConnections();
  await new Promise<void>(r => provider.close(() => r()));
  await writeFile(join(root, 'stderr.log'), stderr, { mode: 0o600 });
}
