import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import { spawnSync } from 'node:child_process';
import path from 'node:path';
import { test } from 'node:test';
import {
  assertCDHashUnchanged,
  assertDisplayArgsAreReadOnly,
  assertDistributionSignature,
  assertReleaseSignature,
  classifyMacSignature,
  codesignExecutableArgs,
  codesignSignArgs,
  entitlementsPath,
  infoPlist,
  missingStableSignatureCredential,
  macOSSigningConfig,
  officialReleaseRequirement,
  replacementIdentity,
  signatureDisplayArgs,
} from './macos-app.mts';

const stable = [
  'CodeDirectory v=20500 size=485266 flags=0x10000(runtime) hashes=15157+7 location=embedded',
  'Authority=Developer ID Application: Example (ULQA4V44V5)',
  'Authority=Developer ID Certification Authority',
  'Authority=Apple Root CA',
  'TeamIdentifier=ULQA4V44V5',
  'Timestamp=Oct 23, 2026 at 1:23:45 PM',
  'CDHash=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
  'CDHash=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',
].join('\n');
const adhoc = [
  'Signature=adhoc',
  'flags=0x10002(adhoc,runtime)',
  'TeamIdentifier=not set',
  'CDHash=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
].join('\n');
const linker = 'flags=0x20002(adhoc,linker-signed)\nSignature=adhoc\n';
const unsigned = '/Applications/WebMux.app: code object is not signed at all\n';

test('app identity is stable across upgrades and explains protected folder access', () => {
  for (const version of ['1.3.20', '1.3.21']) {
    const plist = infoPlist(version);
    assert(plist.includes('<string>com.webmux.server</string>'));
    assert(plist.includes('<key>CFBundleExecutable</key><string>webmux</string>'));
    for (const folder of ['Desktop', 'Documents', 'Downloads']) assert(plist.includes(`NS${folder}FolderUsageDescription`));
  }
  assert.throws(() => infoPlist('1.0.0</string>'), /Invalid/);
});

test('the macOS app explains local network access and declares its Bonjour services', () => {
  const plist = infoPlist('1.9.7');
  assert.match(plist, /<key>NSLocalNetworkUsageDescription<\/key><string>[^<]+<\/string>/);
  const services = plist.match(/<key>NSBonjourServices<\/key>\s*<array>([^]*?)<\/array>/)?.[1];
  assert(services, 'missing Bonjour services array');
  assert.deepEqual(
    [...services.matchAll(/<string>([^<]+)<\/string>/g)].map((entry) => entry[1]),
    ['_webmux-node._tcp', '_webmux._tcp', '_webmuxs._tcp', '_mac._tcp'],
  );
});

test('release signature rejects unsigned and ad-hoc identities', () => {
  assert.equal(classifyMacSignature(stable), 'stable');
  assert.equal(classifyMacSignature(adhoc), 'adhoc');
  assert.equal(classifyMacSignature(linker), 'adhoc');
  assert.equal(classifyMacSignature(unsigned), 'unsigned');
  assert.equal(classifyMacSignature(''), 'unsigned');
  assert.equal(classifyMacSignature('Authority=WebMux Local\nTeamIdentifier=not set\nCDHash=abc\n'), 'stable');
  assert.doesNotThrow(() => assertReleaseSignature(stable));
  assert.throws(() => assertReleaseSignature(adhoc), /signature is adhoc/);
  assert.throws(() => assertReleaseSignature(unsigned), /signature is unsigned/);
  assert.match(missingStableSignatureCredential, /ULQA4V44V5/);
  assert.match(missingStableSignatureCredential, /WEBMUX_MACOS_NOTARY_PROFILE/);
});

test('a stable app is not replaced by an ad-hoc signature', () => {
  assert.throws(() => replacementIdentity(stable, undefined), /ad-hoc/);
  assert.throws(() => replacementIdentity(stable, '  '), /ad-hoc/);
  assert.equal(replacementIdentity(adhoc, undefined), '-');
  assert.equal(replacementIdentity(unsigned, ''), '-');
  assert.equal(replacementIdentity(null, 'Developer ID Application: Example (ULQA4V44V5)'), 'Developer ID Application: Example (ULQA4V44V5)');
});

test('distribution requires Developer ID, hardened runtime and a secure timestamp', () => {
  assert.doesNotThrow(() => assertDistributionSignature(stable));
  const development = stable.replace('Developer ID Application: Example', 'Apple Development: Example');
  assert.doesNotThrow(() => assertReleaseSignature(development));
  assert.throws(() => assertDistributionSignature(development), /Developer ID Application/);
  assert.throws(() => assertDistributionSignature(stable.replace('flags=0x10000(runtime)', 'flags=0x0(none)')), /hardened runtime/);
  assert.throws(() => assertDistributionSignature(stable.replace('Timestamp=', 'Signed Time=')), /secure timestamp/);
});

test('signature checks are read-only and notice a re-sign', () => {
  const display = signatureDisplayArgs('/Applications/WebMux.app');
  assert.deepEqual(display, ['--display', '--verbose=4', '/Applications/WebMux.app']);
  assert.doesNotThrow(() => assertDisplayArgsAreReadOnly(display));
  assert.throws(() => assertDisplayArgsAreReadOnly(['--force', '--sign', '-', '/Applications/WebMux.app']), /display/);
  assert.doesNotThrow(() => assertCDHashUnchanged(stable, stable));
  assert.throws(() => assertCDHashUnchanged(stable, stable.replaceAll('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', 'cccccccccccccccccccccccccccccccccccccccc')), /CDHash changed/);
  assert.throws(() => assertCDHashUnchanged('no hash', 'no hash'), /CDHash/);
  assert.deepEqual(codesignSignArgs('/tmp/WebMux.app', '-', entitlementsPath), [
    '--force', '--options', 'runtime', '--timestamp=none', '--entitlements', entitlementsPath, '--sign', '-', '/tmp/WebMux.app',
  ]);
  const identity = 'Developer ID Application: Example (ULQA4V44V5)';
  assert.deepEqual(codesignSignArgs('/tmp/WebMux.app', identity, entitlementsPath), [
    '--force', '--options', 'runtime', '--timestamp', '--entitlements', entitlementsPath, '--sign', identity, '/tmp/WebMux.app',
  ]);
});

test('entitlements do not weaken the hardened runtime', () => {
  const plist = fs.readFileSync(entitlementsPath, 'utf8');
  assert.match(plist, /<plist version="1.0">/);
  assert.doesNotMatch(plist, /get-task-allow|disable-library-validation|keychain-access-groups/);
});

test('standalone macOS release roles have stable identifiers and require credentials', () => {
  assert.equal(macOSSigningConfig({}).identity, '-');
  assert.throws(() => macOSSigningConfig({ WEBMUX_MACOS_REQUIRE_STABLE_SIGN: '1' }), /Missing credential/);
  assert.throws(() => macOSSigningConfig({ WEBMUX_MACOS_NOTARY_PROFILE: 'webmux' }), /Missing credential/);
  for (const role of ['server', 'client'] as const) {
    const filename = role === 'client' ? 'webmux-client' : 'webmux';
    assert.deepEqual(codesignExecutableArgs(filename, 'Developer ID Application: Example', role), [
      '--force', '--options', 'runtime', '--timestamp', '--identifier', `com.webmux.cli.${role}`,
      '--sign', 'Developer ID Application: Example', filename,
    ]);
  }
});

test('official signing requirements bind the original release team and artifact role', () => {
  const team = 'certificate leaf[subject.OU] = "ULQA4V44V5"';
  const developerID = 'anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] exists';
  assert.equal(officialReleaseRequirement('app'), `identifier "com.webmux.server" and ${developerID} and ${team}`);
  assert.equal(officialReleaseRequirement('server'), `identifier "com.webmux.cli.server" and ${developerID} and ${team} and notarized`);
  assert.equal(officialReleaseRequirement('client'), `identifier "com.webmux.cli.client" and ${developerID} and ${team} and notarized`);
});

test('client-only macOS distribution fails before building without credentials', { skip: process.platform !== 'darwin' }, () => {
  const script = path.join(import.meta.dirname, 'package-native.mts');
  const result = spawnSync(process.execPath, [script], {
    env: { ...process.env, WEBMUX_NATIVE_COMPONENT: 'client', WEBMUX_MACOS_REQUIRE_STABLE_SIGN: '1',
      WEBMUX_MACOS_SIGN_IDENTITY: '', WEBMUX_MACOS_NOTARY_PROFILE: '' },
    encoding: 'utf8', timeout: 10_000,
  });
  assert.ifError(result.error);
  assert.equal(result.status, 1);
  assert.match(result.stderr, /Missing credential/);
});

test('the launch path and signature check do not sign', () => {
  const checker = fs.readFileSync(new URL('./check-macos-signature.mts', import.meta.url), 'utf8');
  assert.doesNotMatch(checker, /--sign\b|--force\b|assembleApp/);
  const repo = path.resolve(import.meta.dirname, '..');
  const roots = [
    path.join(repo, 'webmux/server/cmd'),
    path.join(repo, 'webmux/server/internal/macsetup'),
    path.join(repo, 'webmux/server/internal/terminal'),
  ];
  const hits: string[] = [];
  const walk = (dir: string): void => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (entry.isFile() && entry.name.endsWith('.go') && fs.readFileSync(full, 'utf8').includes('codesign')) hits.push(full);
    }
  };
  for (const root of roots) walk(root);
  assert.deepEqual(hits, []);
  const formula = fs.readFileSync(path.join(repo, 'Formula/webmux.rb'), 'utf8');
  assert.match(formula, /run macos: \[opt_libexec\/"WebMux\.app\/Contents\/MacOS\/webmux"\]/);
  assert.match(formula, /linux: \[opt_bin\/"webmux"\]/);
});

test('macOS signing commands run when invoked through a directory symlink', { skip: process.platform === 'win32' }, () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'webmux-signature-cli-'));
  try {
    const scripts = path.join(root, 'scripts');
    fs.symlinkSync(import.meta.dirname, scripts, 'dir');
    const missingApp = path.join(root, 'Missing.app');
    for (const script of ['check-macos-signature.mts', 'macos-app.mts']) {
      const result = spawnSync(process.execPath, [path.join(scripts, script), missingApp, missingApp], {
        encoding: 'utf8', timeout: 10_000,
      });
      assert.equal(result.error, undefined);
      assert.equal(result.status, 1, `${script} must refuse the missing input: ${result.stderr}`);
    }
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});
