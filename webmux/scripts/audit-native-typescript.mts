import { execFileSync, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { buildNativeCompiler, nativeCompilerVersion } from './native-typescript.mts';

const executable = buildNativeCompiler();
const bytes = readFileSync(executable);
console.log(JSON.stringify({ compiler: nativeCompilerVersion, platform: process.platform, arch: process.arch,
  bytes: bytes.length, sha256: createHash('sha256').update(bytes).digest('hex') }));
execFileSync('go', ['version', '-m', executable], { stdio: 'inherit' });
const result = spawnSync('go', ['run', 'golang.org/x/vuln/cmd/govulncheck@v1.9.0', '-mode=binary', executable],
  { stdio: 'inherit' });
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
