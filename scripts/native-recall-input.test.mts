import test from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

test('native recall observes current draft readiness and never retries an uncertain paste', () => {
  const result = spawnSync('python3', ['-I', '-B', fileURLToPath(new URL('./test_native_recall_input.py', import.meta.url))], {
    encoding: 'utf8', timeout: 10_000, maxBuffer: 1 << 20,
  });
  assert.ifError(result.error);
  assert.equal(result.status, 0, result.stdout + result.stderr);
  assert.match(result.stderr, /Ran 8 tests/);
  assert.doesNotMatch(result.stderr, /skipped=/);
});
