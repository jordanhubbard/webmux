import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import vm from 'node:vm';
import { test } from 'node:test';
import { transformWithOxc } from 'vite';

test('parallel screen replay setup preserves each worker capture and native execution log', async () => {
  // Execute the actual beforeAll I/O, including its supplied-input and native
  // execution assertions. Force the competing writer's truncation window at
  // the read boundary instead of depending on scheduler timing.
  const source = fs.readFileSync(path.resolve(import.meta.dirname, '../../tests/e2e/screen-replay.spec.ts'), 'utf8');
  const start = source.indexOf('    const target = path.join(test.info().project.outputDir,');
  const end = source.indexOf('    expect(captures.map(c => c.name))', start);
  assert.ok(start > 0 && end > start);
  const snippet = source.slice(start, end);
  const code = (await transformWithOxc(`function load() {\n${snippet}\nreturn captures;\n}\nload();`, 'screen-fixture.ts')).code;
  const declaration = snippet.slice(0, snippet.indexOf('\n'));
  const targetCode = (await transformWithOxc(`${declaration}\ntarget;`, 'screen-target.ts')).code;
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'webmux-screen-workers-'));
  try {
    const outputDir = path.join(root, 'outputs');
    const testFor = (workerIndex: number) => ({ info: () => ({ workerIndex, project: { outputDir } }) });
    const targets = [0, 1].map(worker => vm.runInNewContext(targetCode, { path, test: testFor(worker) }) as string);
    const captures = [0, 1].map(worker => [{ name: `native-worker-${worker}`, starts: 1 }]);
    const logs = [0, 1].map(worker => `${JSON.stringify({ Action: 'output', Output: `worker-${worker}` })}\n${JSON.stringify({ Action: 'pass', Test: 'TestNativeProviderSavedCursorCaptures' })}\n`);
    const writtenLogs: string[][] = [[], []];
    let overlapped = false;
    for (const worker of [0, 1]) {
      const suppliedCaptures = path.join(root, `supplied-${worker}.json`);
      const suppliedLog = path.join(root, `supplied-${worker}.jsonl`);
      fs.writeFileSync(suppliedCaptures, JSON.stringify(captures[worker]));
      fs.writeFileSync(suppliedLog, logs[worker]!);
      const result = vm.runInNewContext(code, {
        root, path, test: testFor(worker),
        process: { env: { WEBMUX_NATIVE_SCREEN_CAPTURES: suppliedCaptures, WEBMUX_NATIVE_SCREEN_TEST_LOG: suppliedLog } },
        mkdirSync: fs.mkdirSync,
        writeFileSync(file: string, ...args: Parameters<typeof fs.writeFileSync> extends [unknown, ...infer Rest] ? Rest : never) {
          if (file.endsWith('.jsonl')) writtenLogs[worker]!.push(file);
          fs.writeFileSync(file, ...args);
        },
        readFileSync(file: string, ...args: Parameters<typeof fs.readFileSync> extends [unknown, ...infer Rest] ? Rest : never) {
          if (worker === 0 && file === targets[0] && !overlapped) {
            overlapped = true;
            fs.writeFileSync(targets[1]!, '');
          }
          return fs.readFileSync(file, ...args);
        },
        execFileSync() { throw new Error('Supplied native captures must not launch another provider'); },
        expect(actual: unknown) {
          return {
            toBe(expected: unknown) { assert.equal(actual, expected); },
            toEqual(expected: unknown) { assert.equal(JSON.stringify(actual), JSON.stringify(expected)); },
          };
        },
      });
      assert.deepEqual(JSON.parse(JSON.stringify(result)), captures[worker]);
    }
    assert.equal(overlapped, true);
    assert.notEqual(targets[0], targets[1]);
    assert.equal(writtenLogs[0]!.length, 1);
    assert.equal(writtenLogs[1]!.length, 1);
    assert.notEqual(writtenLogs[0]![0], writtenLogs[1]![0]);
    for (const worker of [0, 1]) {
      assert.deepEqual(JSON.parse(fs.readFileSync(targets[worker]!, 'utf8')), captures[worker]);
      assert.equal(fs.readFileSync(writtenLogs[worker]![0]!, 'utf8'), logs[worker]);
    }
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});
