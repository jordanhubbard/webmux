import assert from 'node:assert/strict';
import { test } from 'node:test';
import { spawnSync } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { closingHelperCompatibility, closingProbeTestSource, orderingCase, verifyNegativeResult, verifyPositiveResult } from './qualify-terminal-close-native.mts';

const reason = "transport closed before reading the peer's close handshake";
const jsonl = (rows: object[]): string => rows.map(row => JSON.stringify(row)).join('\n') + '\n';
const failed = (): object[] => [
  { Action: 'run', Test: orderingCase },
  { Action: 'output', Test: orderingCase, Output: 'policy-close-native-peer-error: *net.OpError observed transport result\n' },
  { Action: 'output', Test: orderingCase, Output: reason + '\n' },
  { Action: 'fail', Test: orderingCase }, { Action: 'fail' },
];

test('frozen control requires the precise ordering failure and an actual peer observation', () => {
  assert.equal(verifyNegativeResult(jsonl(failed()), 1).length, 1);
  for (const code of [0, 2, null]) assert.throws(() => verifyNegativeResult(jsonl(failed()), code));
  assert.throws(() => verifyNegativeResult('compiler failure\n', 1));
  const cases = [
    failed().filter((_row, i) => i !== 1), // No actual peer read.
    failed().filter((_row, i) => i !== 2), // A different failure is insufficient.
    [...failed(), { Action: 'fail', Test: 'TestUnrelatedFailure' }],
    [...failed(), { Action: 'skip', Test: orderingCase }],
    [...failed(), { Action: 'run', Test: 'TestUnrelatedCase' }],
  ];
  for (const rows of cases) assert.throws(() => verifyNegativeResult(jsonl(rows), 1));
});

test('positive admission requires every inventoried root once without failures or skips', () => {
  const expected = [orderingCase, 'TestOriginalRoleGrantRefusal'];
  const rows = [
    ...expected.flatMap(Test => [{ Action: 'run', Test }, { Action: 'pass', Test }]),
    { Action: 'run', Test: orderingCase + '/child' }, { Action: 'pass', Test: orderingCase + '/child' },
    { Action: 'pass' },
  ];
  assert.doesNotThrow(() => verifyPositiveResult(jsonl(rows), 0, expected));
  for (const altered of [rows.slice(1), rows.slice(0, -1),
    [...rows, { Action: 'pass', Test: expected[0] }], [...rows, { Action: 'skip', Test: 'platform-control' }],
    [...rows, { Action: 'fail', Test: 'subcase' }]]) {
    assert.throws(() => verifyPositiveResult(jsonl(altered), 0, expected));
  }
  assert.throws(() => verifyPositiveResult(jsonl(rows), 1, expected));
  assert.throws(() => verifyPositiveResult(jsonl(rows), 0, []));
});

test('both binaries get identical failure-path diagnostics while the fatal assertion stays', () => {
  const source = `func control() {\n\tselect {\n\tcase <-observed.closed:\n\t\tt.Fatal("${reason}")\n\t}\n}\n`;
  const result = closingProbeTestSource(source.replaceAll('\n', '\r\n'));
  assert(result.includes(`t.Fatal("${reason}")`));
  assert(result.includes('ws.ReadMessage()'));
  assert(!result.includes('Sleep') && !result.includes('SetReadDeadline'));
  assert.throws(() => closingProbeTestSource('different control'));
  assert.throws(() => closingProbeTestSource(source + source));
});

test('compatibility adds only the extracted writer needed by the unused current helper', () => {
  const writer = '\nfunc writeSocketClose() { currentWrite() }\n';
  const socket = 'package httpapi\n' + writer + '\nfunc closeSocket() { currentClose() }\n';
  const helper = 'package httpapi\nimport (\n\t"time"\n)\n';
  const result = closingHelperCompatibility(socket, helper);
  assert(result.includes('"unicode/utf8"'));
  assert(result.endsWith('\n' + writer + '\n'));
  assert(!result.includes('currentClose'));
  for (const changed of ['different', socket.replace('writeSocketClose', 'renamedWriter'), socket + writer]) {
    assert.throws(() => closingHelperCompatibility(changed, helper));
  }
  assert.throws(() => closingHelperCompatibility(socket, helper + '"unicode/utf8"'));
});

test('the actual CLI refuses a non-native runtime before any qualification command', async () => {
  const root = await mkdtemp(path.join(tmpdir(), 'wm-close-refusal-'));
  try {
    const output = path.join(root, 'receipts');
    const script = fileURLToPath(new URL('./qualify-terminal-close-native.mts', import.meta.url));
    const wrongArch = process.arch === 'x64' ? 'arm64' : 'amd64';
    const r = spawnSync(process.execPath, [script, '--arch', wrongArch, '--output', output, '--expected-head', '0'.repeat(40)], { encoding: 'utf8', timeout: 10_000 });
    assert.equal(r.status, 1, r.stderr);
    const receipt = JSON.parse(await readFile(path.join(output, 'receipt.json'), 'utf8')) as { status: string; error: string; steps: unknown[] };
    assert.equal(receipt.status, 'failed');
    assert.match(receipt.error, /Native Windows|Emulated Node/);
    assert.deepEqual(receipt.steps, []);
  } finally { await rm(root, { recursive: true, force: true }); }
});
