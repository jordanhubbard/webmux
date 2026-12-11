#!/usr/bin/env node
// Assemble a stable app identity around the same embedded native server.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';

const bundleID = 'com.webmux.server';
const developerIDRequirement = 'anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] exists';
const releaseTeamID = 'ULQA4V44V5';
export const developerIDApplicationRequirement = `identifier "${bundleID}" and ${developerIDRequirement}`;
export type MacReleaseArtifact = 'app' | 'server' | 'client';

export function officialReleaseRequirement(artifact: MacReleaseArtifact): string {
  const identifier = artifact === 'app' ? bundleID : `com.webmux.cli.${artifact}`;
  const ticket = artifact === 'app' ? '' : ' and notarized';
  return `identifier "${identifier}" and ${developerIDRequirement} and certificate leaf[subject.OU] = "${releaseTeamID}"${ticket}`;
}

export const entitlementsPath = path.join(import.meta.dirname, '..', 'packaging', 'macos', 'WebMux.entitlements');
export const missingStableSignatureCredential = [
  `Missing credential: a Developer ID Application certificate for team ${releaseTeamID},`,
  'passed as WEBMUX_MACOS_SIGN_IDENTITY. Notarization also needs the notarytool',
  'keychain profile "webmux" as WEBMUX_MACOS_NOTARY_PROFILE. That private key and',
  'profile are not in this repository. An SSH session keeps the login keychain',
  'locked, so it cannot use the key. An ad-hoc signature (codesign identity "-")',
  'is a new TCC identity on every rebuild and does not keep grants.',
].join(' ');

export type MacSignatureKind = 'unsigned' | 'adhoc' | 'stable';

export function classifyMacSignature(display: string): MacSignatureKind {
  const text = display.trim();
  if (!text || /not signed at all/i.test(text) || /code object is not signed/i.test(text)) return 'unsigned';
  if (/Signature=adhoc\b/.test(text) || /linker-signed/.test(text) || /flags=[^\n]*\badhoc\b/.test(text)) return 'adhoc';
  if (/^Authority=/m.test(text)) return 'stable';
  if (/^TeamIdentifier=(?!not set\b)\S+/m.test(text)) return 'stable';
  return 'unsigned';
}

export function cdhashes(display: string): string[] {
  return [...display.matchAll(/^CDHash=(\S+)/gm)].map((match) => match[1]).sort();
}

export function assertCDHashUnchanged(first: string, second: string): void {
  const before = cdhashes(first);
  const after = cdhashes(second);
  if (before.length === 0 || after.length === 0) {
    throw new Error('codesign did not report a CDHash. The app is not a signed release artifact.');
  }
  if (before.join(',') !== after.join(',')) {
    throw new Error('CDHash changed between read-only checks. Launch and verification must not re-sign the app.');
  }
}

export function assertReleaseSignature(display: string): void {
  const kind = classifyMacSignature(display);
  if (kind !== 'stable') throw new Error(`WebMux.app signature is ${kind}. ${missingStableSignatureCredential}`);
}

export function assertDistributionSignature(display: string): void {
  assertReleaseSignature(display);
  if (!/^Authority=Developer ID Application: /m.test(display)) {
    throw new Error('macOS distribution requires a Developer ID Application signature.');
  }
  const flags = display.match(/^CodeDirectory .*\bflags=0x[\da-f]+\(([^)]*)\)/mi)?.[1];
  if (!flags?.split(',').includes('runtime')) {
    throw new Error('macOS distribution requires the hardened runtime.');
  }
  if (!/^Timestamp=\S/m.test(display)) {
    throw new Error('macOS distribution requires a secure timestamp.');
  }
}

// Blank means the development identity "-". Never downgrade a certificate-backed app to it.
export function replacementIdentity(existingDisplay: string | null, requested: string | undefined): string {
  const identity = (requested ?? '').trim() || '-';
  if (existingDisplay && classifyMacSignature(existingDisplay) === 'stable' && identity === '-') {
    throw new Error(`Refusing to replace a stable WebMux.app signature with an ad-hoc signature. ${missingStableSignatureCredential}`);
  }
  return identity;
}

export function signatureDisplayArgs(target: string): string[] {
  return ['--display', '--verbose=4', target];
}

export function assertDisplayArgsAreReadOnly(args: string[]): void {
  const forbidden = new Set(['--sign', '--force', '-s', '-f', '--entitlements', '--remove-signature']);
  if (args.some((arg) => forbidden.has(arg))) throw new Error('A signature check must only display the existing signature.');
}

export function codesignSignArgs(target: string, identity: string, entitlements: string): string[] {
  const stable = identity !== '-';
  return ['--force', '--options', 'runtime', stable ? '--timestamp' : '--timestamp=none', '--entitlements', entitlements, '--sign', identity, target];
}

export function macOSSigningConfig(env: NodeJS.ProcessEnv = process.env) {
  const identity = replacementIdentity(null, env.WEBMUX_MACOS_SIGN_IDENTITY);
  const notaryProfile = env.WEBMUX_MACOS_NOTARY_PROFILE?.trim() || undefined;
  const distribution = Boolean(notaryProfile) || env.WEBMUX_MACOS_REQUIRE_STABLE_SIGN === '1';
  if (distribution && identity === '-') throw new Error(missingStableSignatureCredential);
  return { identity, notaryProfile, distribution };
}

export function codesignExecutableArgs(target: string, identity: string, role: 'server' | 'client'): string[] {
  return ['--force', '--options', 'runtime', '--timestamp', '--identifier', `com.webmux.cli.${role}`, '--sign', identity, target];
}

export function signMacOSExecutable(target: string, role: 'server' | 'client', signing: ReturnType<typeof macOSSigningConfig>): void {
  if (signing.identity === '-') return; // Preserve the Go linker signature in development builds.
  execFileSync('/usr/bin/codesign', codesignExecutableArgs(target, signing.identity, role), { stdio: 'inherit', timeout: 60000 });
  const verify = ['--verify', '--strict'];
  if (signing.distribution) {
    assertDistributionSignature(signatureDisplay(target));
    verify.push(`-R=identifier "com.webmux.cli.${role}" and ${developerIDRequirement}`);
  }
  execFileSync('/usr/bin/codesign', [...verify, target], { stdio: 'inherit' });
}

export function notarizeMacOSDistribution(input: string, archive: string, profile: string, app?: string): void {
  execFileSync('/usr/bin/ditto', ['-c', '-k', '--keepParent', input, archive]);
  const submission = JSON.parse(execFileSync('/usr/bin/xcrun', [
    'notarytool', 'submit', archive, '--keychain-profile', profile, '--output-format', 'json',
  ], { encoding: 'utf8', timeout: 660000 }));
  if (typeof submission.id !== 'string' || !/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(submission.id)) {
    throw new Error('Apple notarization did not return a valid submission ID.');
  }
  console.log(`Apple notarization submission ${submission.id}.`);
  const receipt = JSON.parse(execFileSync('/usr/bin/xcrun', [
    'notarytool', 'wait', submission.id, '--keychain-profile', profile, '--timeout', '10m', '--output-format', 'json',
  ], { encoding: 'utf8', timeout: 660000 }));
  if (receipt.status !== 'Accepted') {
    throw new Error(`Apple notarization failed with status ${receipt.status} (submission ${submission.id}).`);
  }
  console.log(`Apple notarization accepted submission ${submission.id}.`);
  if (app) {
    execFileSync('/usr/bin/xcrun', ['stapler', 'staple', app], { stdio: 'inherit', timeout: 60000 });
    execFileSync('/usr/sbin/spctl', ['--assess', '--type', 'execute', app], { stdio: 'inherit' });
  }
}

export function infoPlist(version: string): string {
  if (!/^\d+\.\d+\.\d+(?:-[\w.-]+)?$/.test(version)) throw new Error('Invalid app version');
  return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>${bundleID}</string>
<key>CFBundleName</key><string>WebMux</string>
<key>CFBundleDisplayName</key><string>WebMux</string>
<key>CFBundleExecutable</key><string>webmux</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>${version}</string>
<key>CFBundleVersion</key><string>${version.split('-')[0]}</string>
<key>LSUIElement</key><true/>
<key>NSLocalNetworkUsageDescription</key><string>WebMux uses the local network to find other WebMux servers and MAC, and to advertise this WebMux server.</string>
<key>NSBonjourServices</key>
<array>
  <string>_webmux-node._tcp</string>
  <string>_webmux._tcp</string>
  <string>_webmuxs._tcp</string>
  <string>_mac._tcp</string>
</array>
<key>NSDesktopFolderUsageDescription</key><string>WebMux terminal sessions need access to files you work with on your Desktop.</string>
<key>NSDocumentsFolderUsageDescription</key><string>WebMux terminal sessions need access to your Documents.</string>
<key>NSDownloadsFolderUsageDescription</key><string>WebMux terminal sessions need access to files in Downloads.</string>
</dict></plist>
`;
}

function signatureDisplay(target: string): string {
  const args = signatureDisplayArgs(target);
  assertDisplayArgsAreReadOnly(args);
  const result = spawnSync('/usr/bin/codesign', args, { encoding: 'utf8' });
  return `${result.stdout ?? ''}\n${result.stderr ?? ''}`;
}

function designatedRequirement(target: string): string {
  const result = spawnSync('/usr/bin/codesign', ['--display', '--requirements', '-', target], { encoding: 'utf8' });
  const requirement = `${result.stdout ?? ''}\n${result.stderr ?? ''}`.match(/^designated => (.+)$/m)?.[1];
  if (result.status !== 0 || !requirement) throw new Error(`Could not read the designated requirement of ${target}.`);
  return requirement;
}

export function verifyCompatibleUpgrade(previous: string, next: string): void {
  try {
    for (const [target, reference] of [[next, previous], [previous, next]]) {
      execFileSync('/usr/bin/codesign', ['--verify', '--strict', `-R=${designatedRequirement(reference)}`, target], { stdio: 'pipe' });
    }
  } catch {
    throw new Error('The apps do not satisfy each other’s designated requirements. Use the original signing identity to retain macOS privacy grants.');
  }
}

export function assembleApp(binary: string, destination: string, version: string, signing = macOSSigningConfig()): void {
  if (process.platform !== 'darwin') throw new Error('App assembly requires macOS');
  if (path.basename(destination) !== 'WebMux.app') throw new Error('Destination must be named WebMux.app');
  if (!fs.existsSync(entitlementsPath)) throw new Error(`Missing entitlements file: ${entitlementsPath}`);
  const plist = infoPlist(version);
  const parent = path.dirname(destination);
  fs.mkdirSync(parent, { recursive: true });
  let existingDisplay: string | null = null;
  if (fs.existsSync(destination)) {
    if (fs.lstatSync(destination).isSymbolicLink()) throw new Error('Refusing to replace a linked app');
    const existing = execFileSync('/usr/bin/plutil', ['-extract', 'CFBundleIdentifier', 'raw', path.join(destination, 'Contents/Info.plist')], { encoding: 'utf8' }).trim();
    if (existing !== bundleID) throw new Error('Refusing to replace an unrelated app');
    existingDisplay = signatureDisplay(destination);
  }
  const identity = replacementIdentity(existingDisplay, signing.identity);
  const temporary = fs.mkdtempSync(path.join(parent, '.webmux-app-'));
  const staged = path.join(temporary, 'WebMux.app');
  const old = path.join(temporary, 'previous.app');
  let retainBackup = false;
  try {
    fs.mkdirSync(path.join(staged, 'Contents/MacOS'), { recursive: true });
    fs.copyFileSync(binary, path.join(staged, 'Contents/MacOS/webmux'));
    fs.chmodSync(path.join(staged, 'Contents/MacOS/webmux'), 0o755);
    fs.writeFileSync(path.join(staged, 'Contents/Info.plist'), plist);
    execFileSync('/usr/bin/codesign', codesignSignArgs(staged, identity, entitlementsPath), { stdio: 'inherit', timeout: 60000 });
    const signed = signatureDisplay(staged);
    const verify = ['--verify', '--deep', '--strict'];
    if (signing.distribution) {
      assertDistributionSignature(signed);
      verify.push(`-R=${developerIDApplicationRequirement}`);
    }
    execFileSync('/usr/bin/codesign', [...verify, staged], { stdio: 'inherit' });
    if (existingDisplay && classifyMacSignature(existingDisplay) === 'stable') verifyCompatibleUpgrade(destination, staged);
    if (signing.notaryProfile) notarizeMacOSDistribution(staged, path.join(temporary, 'WebMux.zip'), signing.notaryProfile, staged);
    // Packaging signs once. A second display must see the same CDHash.
    assertCDHashUnchanged(signed, signatureDisplay(staged));
    if (fs.existsSync(destination)) fs.renameSync(destination, old);
    try { fs.renameSync(staged, destination); }
    catch (err) {
      if (fs.existsSync(old)) {
        try { fs.renameSync(old, destination); }
        catch { retainBackup = true; throw new Error(`App replacement failed; previous app retained at ${old}`); }
      }
      throw err;
    }
    if (identity === '-') console.log('WebMux.app uses an ad-hoc development signature. Privacy grants do not stick across rebuilds. Set WEBMUX_MACOS_SIGN_IDENTITY and run make check-macos-signature. The server does not sign again at launch.');
    else console.log('WebMux.app signed with a stable identity. Starting the service does not re-sign. Local PTYs inherit this app\'s TCC responsibility; SSH sessions do not.');
    console.log(`Installed ${destination}`);
  } finally { if (!retainBackup) fs.rmSync(temporary, { recursive: true, force: true }); }
}
if (import.meta.main) {
  const repo = path.resolve(import.meta.dirname, '..');
  const { version } = JSON.parse(fs.readFileSync(path.join(repo, 'webmux/package.json'), 'utf8')) as { version: string };
  assembleApp(path.resolve(process.argv[2] ?? path.join(repo, 'webmux/bin/webmux')),
    path.resolve(process.argv[3] ?? path.join(os.homedir(), 'Applications/WebMux.app')), version);
}
