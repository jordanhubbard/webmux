import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { inspectPE } from './windows-native-architecture.mts';

export const frozenSource = '861fc4ac7be1b69f421fe025e01e444e65cf68b9';
export const orderingCase = 'TestCommonTerminalRevocationDrainsClosingHandshake';
export const terminalPattern = '^(TestCommonTerminal|TestNativeBridgeTerminal|TestTerminalPolicyClose)';
const orderingFailure = "transport closed before reading the peer's close handshake";
const peerDiagnostic = 'policy-close-native-peer-error:';
const socketFile = 'webmux/server/internal/httpapi/websocket.go';
const helperFile = 'webmux/server/internal/httpapi/terminal_close.go';
const testFile = 'webmux/server/internal/httpapi/terminal_close_handshake_test.go';
const sha256 = (bytes: string | Buffer): string => createHash('sha256').update(bytes).digest('hex');

// Only the newly added ordering test gets failure-path diagnostics, identically
// in both binaries. Its fatal assertion and original three-second deadline stay.
export function closingProbeTestSource(source: string): string {
  const normalized = source.replaceAll('\r\n', '\n');
  const needle = `\tcase <-observed.closed:\n\t\tt.Fatal("${orderingFailure}")`;
  assert.equal(normalized.split(needle).length, 2, 'Ordering control must have one known failure branch');
  const diagnostic = `\tcase <-observed.closed:
\t\tfor {
\t\t\tif _, _, peerErr := ws.ReadMessage(); peerErr != nil {
\t\t\t\tt.Logf("${peerDiagnostic} %T %v", peerErr, peerErr)
\t\t\t\tbreak
\t\t\t}
\t\t}
\t\tt.Fatal("${orderingFailure}")`;
  return normalized.replace(needle, diagnostic);
}

// The frozen socket file is used verbatim. The current helper needs the newly
// extracted write function to compile, but the frozen handler does not call it.
export function closingHelperCompatibility(currentSocket: string, helper: string): string {
  const start = currentSocket.indexOf('\nfunc writeSocketClose(');
  const end = currentSocket.indexOf('\nfunc closeSocket(', start + 1);
  assert(start >= 0 && end > start, 'Current close-write extraction changed; review the overlay');
  assert.equal(currentSocket.split('\nfunc writeSocketClose(').length, 2);
  assert.equal(helper.match(/^[ \t]*"time"\r?$/gm)?.length, 1);
  assert(!helper.includes('"unicode/utf8"'));
  return helper.replace(/^([ \t]*)"time"(\r?\n)/m, '$1"time"$2$1"unicode/utf8"$2')
    + '\n' + currentSocket.slice(start, end) + '\n';
}

type TestEvent = { Action?: string; Test?: string; Output?: string };
function events(raw: string): TestEvent[] {
  return raw.split(/\r?\n/).filter(line => line.trim()).map(line => {
    const value: unknown = JSON.parse(line);
    assert(value && typeof value === 'object' && !Array.isArray(value), 'Invalid test event');
    return value as TestEvent;
  });
}

export function verifyNegativeResult(raw: string, code: number | null): string[] {
  assert.equal(code, 1, 'Frozen handler must fail the ordering assertion, not compilation or process startup');
  const rows = events(raw);
  assert.deepEqual(rows.filter(e => e.Action === 'run' && e.Test && !e.Test.includes('/')).map(e => e.Test), [orderingCase]);
  assert.deepEqual(rows.filter(e => e.Action === 'fail' && e.Test).map(e => e.Test), [orderingCase]);
  assert.equal(rows.filter(e => e.Action === 'fail' && !e.Test).length, 1);
  assert(!rows.some(e => e.Action === 'skip'), 'A skipped control is not a counterexample');
  const output = rows.filter(e => e.Test === orderingCase).map(e => e.Output ?? '').join('');
  assert(output.includes(orderingFailure), 'Frozen failure has a different cause');
  const observations = output.split('\n').filter(line => line.includes(peerDiagnostic));
  assert.equal(observations.length, 1, 'Missing actual peer transport observation');
  return observations;
}

export function verifyPositiveResult(raw: string, code: number | null, expected: string[]): void {
  assert.equal(code, 0, 'Current terminal controls failed');
  assert(expected.length > 0 && new Set(expected).size === expected.length);
  const rows = events(raw);
  assert(!rows.some(e => e.Action === 'fail' || e.Action === 'skip'), 'A terminal control failed or skipped');
  assert.equal(rows.filter(e => e.Action === 'pass' && !e.Test).length, 1);
  assert.deepEqual(rows.filter(e => e.Action === 'run' && e.Test && !e.Test.includes('/')).map(e => e.Test).sort(), [...expected].sort());
  assert.deepEqual(rows.filter(e => e.Action === 'pass' && e.Test && !e.Test.includes('/')).map(e => e.Test).sort(), [...expected].sort());
}

async function main(): Promise<void> {
  const values = new Map<string, string>();
  const args = process.argv.slice(2);
  for (let i = 0; i < args.length; i += 2) {
    assert(['--arch', '--output', '--expected-head'].includes(args[i]) && args[i + 1] && !values.has(args[i]), 'Expected --arch amd64|arm64 --output DIR --expected-head SHA');
    values.set(args[i], args[i + 1]);
  }
  const arch = values.get('--arch'), output = values.get('--output'), expectedHead = values.get('--expected-head');
  assert((arch === 'amd64' || arch === 'arm64') && output && path.isAbsolute(output) && expectedHead && /^[a-f0-9]{40}$/.test(expectedHead));
  mkdirSync(output, { mode: 0o700 }); // Refuse mixed evidence or an existing installation.
  const repo = process.cwd(), module = path.join(repo, 'webmux/server');
  const receipt: Record<string, unknown> = { schema: 'webmux.terminal-close.native.v1', status: 'running', expectedHead, frozenSource, arch,
    scope: 'Native old-handler/current-handler closing controls; not whole historical-source execution, automatic reset attribution, or complete release acceptance.' };
  const steps: Record<string, unknown>[] = [];
  receipt.steps = steps;
  const save = (): void => writeFileSync(path.join(output, 'receipt.json'), JSON.stringify(receipt, null, 2) + '\n');
  function run(name: string, tool: string, argv: string[], cwd = repo): { code: number | null; stdout: Buffer } {
    const started = performance.now();
    const r = spawnSync(tool, argv, { cwd, timeout: 10 * 60_000, maxBuffer: 32 << 20, windowsHide: true });
    const stdout = r.stdout ?? Buffer.alloc(0), stderr = r.stderr ?? Buffer.alloc(0);
    writeFileSync(path.join(output!, `${name}.stdout`), stdout);
    writeFileSync(path.join(output!, `${name}.stderr`), stderr);
    steps.push({ name, tool, argv, code: r.status, signal: r.signal, error: r.error?.message, elapsedMs: performance.now() - started,
      stdoutSHA256: sha256(stdout), stderrSHA256: sha256(stderr) });
    save();
    assert(!r.error && !r.signal, `${name}: command could not complete`);
    return { code: r.status, stdout };
  }
  function ok(name: string, tool: string, argv: string[], cwd = repo): Buffer {
    const r = run(name, tool, argv, cwd); assert.equal(r.code, 0, `${name} failed`); return r.stdout;
  }
  try {
    assert.equal(process.platform, 'win32', 'Native Windows is required');
    assert.equal(process.arch, arch === 'amd64' ? 'x64' : 'arm64', 'Emulated Node is not native admission');
    assert(!process.env.GOFLAGS, 'Ambient GOFLAGS would change the qualification');
    const osArch = ok('native-os', 'pwsh', ['-NoProfile', '-NonInteractive', '-Command', '[Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()']).toString().trim().toLowerCase();
    assert.equal(osArch, arch === 'amd64' ? 'x64' : 'arm64');
    const goEnv: Record<string, string> = JSON.parse(ok('go-environment', 'go', ['env', '-json', 'GOOS', 'GOARCH', 'GOHOSTOS', 'GOHOSTARCH', 'GOROOT', 'GOVERSION', 'CGO_ENABLED']).toString());
    assert(goEnv.GOOS === 'windows' && goEnv.GOHOSTOS === 'windows' && goEnv.GOARCH === arch && goEnv.GOHOSTARCH === arch, 'Cross targets are not native admission');
    const go = path.join(goEnv.GOROOT, 'bin/go.exe');
    const images: Record<string, Awaited<ReturnType<typeof inspectPE>>> = { node: await inspectPE(process.execPath), go: await inspectPE(go) };
    assert(images.node.machine === arch && images.go.machine === arch, 'Tool image architecture mismatch');
    receipt.images = images;
    assert.equal(ok('source', 'git', ['rev-parse', 'HEAD']).toString().trim(), expectedHead);
    assert.equal(ok('clean-before', 'git', ['status', '--porcelain']).toString().trim(), '');
    const original = ok('frozen-handler', 'git', ['show', `${frozenSource}:${socketFile}`]);
    const oldSocket = path.join(output, 'frozen-websocket.go'); writeFileSync(oldSocket, original);
    const frozenBlob = ok('frozen-blob', 'git', ['rev-parse', `${frozenSource}:${socketFile}`]).toString().trim();
    assert.equal(ok('verify-frozen-bytes', 'git', ['hash-object', '--no-filters', oldSocket]).toString().trim(), frozenBlob);
    const currentSocket = readFileSync(path.join(repo, socketFile));
    const currentHelper = readFileSync(path.join(repo, helperFile));
    const currentTests = readFileSync(path.join(repo, testFile));
    const compatibility = closingHelperCompatibility(currentSocket.toString(), currentHelper.toString());
    const probeTests = closingProbeTestSource(currentTests.toString());
    const compatibleHelper = path.join(output, 'compatible-helper.go'), probe = path.join(output, 'probe-tests.go');
    writeFileSync(compatibleHelper, compatibility); writeFileSync(probe, probeTests);
    const probeReplace = { [path.join(repo, testFile)]: probe };
    const negativeOverlay = path.join(output, 'negative-overlay.json'), positiveOverlay = path.join(output, 'positive-overlay.json');
    writeFileSync(negativeOverlay, JSON.stringify({ Replace: { ...probeReplace, [path.join(repo, socketFile)]: oldSocket, [path.join(repo, helperFile)]: compatibleHelper } }));
    writeFileSync(positiveOverlay, JSON.stringify({ Replace: probeReplace }));
    receipt.source = { head: expectedHead, goTree: ok('go-tree', 'git', ['rev-parse', 'HEAD:webmux/server']).toString().trim(), frozenBlob,
      frozenHandlerSHA256: sha256(original), currentHandlerSHA256: sha256(currentSocket), currentHelperSHA256: sha256(currentHelper),
      originalControlSHA256: sha256(currentTests), identicalProbeInBothBinariesSHA256: sha256(probeTests), compatibilitySHA256: sha256(compatibility) };
    receipt.runtime = { platform: process.platform, osArch, nodeArch: process.arch, nodeVersion: process.version, go: goEnv };
    const negative = path.join(output, 'negative.test.exe'), positive = path.join(output, 'positive.test.exe');
    ok('compile-negative', go, ['test', '-c', '-overlay', negativeOverlay, '-o', negative, './internal/httpapi'], module);
    images.negative = await inspectPE(negative); assert.equal(images.negative.machine, arch);
    const before = run('negative-tests', go, ['tool', 'test2json', '-t', '-p', 'httpapi', negative, '-test.v', '-test.count=1', '-test.timeout=1m', `-test.run=^${orderingCase}$`], module);
    receipt.observedFrozenPeerError = verifyNegativeResult(before.stdout.toString(), before.code);
    ok('compile-positive', go, ['test', '-c', '-overlay', positiveOverlay, '-o', positive, './internal/httpapi'], module);
    images.positive = await inspectPE(positive); assert.equal(images.positive.machine, arch);
    const listed = ok('positive-inventory', positive, [`-test.list=${terminalPattern}`], module).toString().split(/\r?\n/).filter(name => /^Test\w+$/.test(name));
    for (const required of [orderingCase, 'TestCommonTerminalStreamRechecksRoleAndGrantAfterAttach', 'TestCommonTerminalRevocationFencesInputAndPreservesOtherGrant', 'TestTerminalPolicyCloseBoundsUnresponsivePeer']) assert(listed.includes(required), `Missing required control: ${required}`);
    assert(listed.some(name => name.startsWith('TestNativeBridgeTerminal')), 'Missing original native bridge controls');
    const after = run('positive-tests', go, ['tool', 'test2json', '-t', '-p', 'httpapi', positive, '-test.v', '-test.count=1', '-test.timeout=1m', `-test.run=${terminalPattern}`], module);
    verifyPositiveResult(after.stdout.toString(), after.code, listed);
    assert.equal(ok('clean-after', 'git', ['status', '--porcelain']).toString().trim(), '');
    assert.equal(ok('source-after', 'git', ['rev-parse', 'HEAD']).toString().trim(), expectedHead);
    receipt.images = images; receipt.positiveRootCases = listed; receipt.status = 'verified';
  } catch (error) {
    receipt.status = 'failed'; receipt.error = error instanceof Error ? error.message : String(error); throw error;
  } finally { save(); }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  main().catch(error => { console.error(error instanceof Error ? error.message : String(error)); process.exitCode = 1; });
}
