#!/usr/bin/env node
// Verify the installed app and optionally compare it with a previous version.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';
import {
  assertCDHashUnchanged,
  assertDisplayArgsAreReadOnly,
  assertDistributionSignature,
  developerIDApplicationRequirement,
  missingStableSignatureCredential,
  officialReleaseRequirement,
  signatureDisplayArgs,
  verifyCompatibleUpgrade,
} from './macos-app.mts';
import type { MacReleaseArtifact } from './macos-app.mts';

function display(target: string): string {
  const args = signatureDisplayArgs(target);
  assertDisplayArgsAreReadOnly(args);
  const result = spawnSync('/usr/bin/codesign', args, { encoding: 'utf8' });
  return `${result.stdout ?? ''}\n${result.stderr ?? ''}`;
}

function fail(message: string): never {
  console.error(message);
  if (!message.includes('Missing credential:')) console.error(missingStableSignatureCredential);
  process.exit(1);
}

function main(): void {
  if (process.platform !== 'darwin') {
    fail(`macOS signature check cannot succeed on ${process.platform}. Run it on macOS against WebMux.app.`);
  }
  const [first, second, third, ...extra] = process.argv.slice(2);
  let releaseArtifact: MacReleaseArtifact | undefined;
  if (first === '--official-release') {
    if ((second !== 'app' && second !== 'server' && second !== 'client') || !third || extra.length) {
      fail('Usage: check-macos-signature.mts --official-release <app|server|client> <path>');
    }
    releaseArtifact = second;
  }
  const target = path.resolve((releaseArtifact ? third : first) ?? path.join(os.homedir(), 'Applications', 'WebMux.app'));
  const previous = releaseArtifact ? undefined : second;
  if (!fs.existsSync(target)) fail(`No signed artifact at ${target}.`);
  try {
    const signed = display(target);
    assertDistributionSignature(signed);
    const requirement = releaseArtifact ? officialReleaseRequirement(releaseArtifact) : developerIDApplicationRequirement;
    const verification = !releaseArtifact || releaseArtifact === 'app' ? '--deep' : '--check-notarization';
    execFileSync('/usr/bin/codesign', ['--verify', '--strict', verification, `-R=${requirement}`, target], { stdio: 'pipe' });
    if (previous) verifyCompatibleUpgrade(path.resolve(previous), target);
    assertCDHashUnchanged(signed, display(target));
  } catch (error) {
    fail(error instanceof Error ? error.message : String(error));
  }
  console.log(`Verified Developer ID signature at ${target}. CDHash unchanged across two read-only checks.`);
  if (previous) console.log('Both apps satisfy the same macOS code identity checks.');
}

main();
