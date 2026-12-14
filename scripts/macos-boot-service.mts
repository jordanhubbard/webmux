#!/usr/bin/env node
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, lstatSync, mkdtempSync, renameSync, rmSync } from 'node:fs';
import { homedir, tmpdir, userInfo } from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { checkService, removeJob, state } from './check-launchd.mts';

function exec(command: string, args: string[]): string {
  return execFileSync(command, args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 15000 }).trim();
}
function admin(command: string, ...args: string[]): string {
  return exec('/usr/bin/sudo', ['-n', command, ...args]);
}
function readValue(file: string, key: string): string {
  return exec('/usr/bin/plutil', ['-extract', key, 'raw', '-o', '-', file]);
}
function ownedFile(file: string, uid: number): void {
  const stat = lstatSync(file);
  assert(stat.isFile() && stat.uid === uid && (stat.mode & 0o022) === 0, `Unexpected service definition ownership: ${file}`);
}

export interface MacOSServicePaths {
  label: string;
  agent: string;
  daemon: string;
  app: string;
  log: string;
}

export async function switchMacOSService(mode: 'boot' | 'login' | 'remove', p: MacOSServicePaths): Promise<void> {
  const account = userInfo();
  assert(account.uid !== 0, 'Run as the account that owns WebMux. The system operations use sudo.');
  const guiDomain = `gui/${account.uid}`, login = `${guiDomain}/${p.label}`, boot = `system/${p.label}`;
  const preserved = `${p.agent}.login-backup`;
  const temporary = mkdtempSync(path.join(tmpdir(), 'webmux-service-'));
  const bootBackup = path.join(path.dirname(p.daemon), `.${p.label}.${path.basename(temporary)}`);
  try {
    if (mode === 'boot') {
      ownedFile(p.agent, account.uid);
      assert(!existsSync(preserved) && !existsSync(p.daemon) && !state(boot), 'A boot service or saved login definition already exists');
      assert.equal(readValue(p.agent, 'Label'), p.label);
      assert.equal(readValue(p.agent, 'ProgramArguments.0'), path.join(p.app, 'Contents/MacOS/webmux'));
      exec('/usr/bin/codesign', ['--verify', '--deep', '--strict', p.app]);
      const staged = path.join(temporary, 'boot.plist');
      exec('/usr/bin/plutil', ['-convert', 'xml1', '-o', staged, p.agent]);
      const edit = (...args: string[]) => exec('/usr/bin/plutil', [...args, staged]);
      edit('-insert', 'UserName', '-string', account.username);
      edit('-replace', 'EnvironmentVariables.HOME', '-string', account.homedir);
      edit('-insert', 'EnvironmentVariables.WEBMUX_LOG_TO_HOME', '-string', '1');
      // Open the log in WebMux after launchd has switched to the service account.
      edit('-remove', 'StandardOutPath');
      edit('-remove', 'StandardErrorPath');
      edit('-lint');
      assert.equal(readValue(staged, 'UserName'), account.username);
      const wasLoaded = Boolean(state(login));
      admin('/usr/bin/true');
      renameSync(p.agent, preserved);
      let installed = false;
      try {
        await removeJob(login);
        admin('/usr/bin/install', '-o', 'root', '-g', 'wheel', '-m', '0644', staged, bootBackup);
        admin('/bin/ln', bootBackup, p.daemon);
        installed = true;
        await checkService(boot, p.log, p.daemon);
      } catch (error) {
        if (installed) {
          await removeJob(boot);
          admin('/bin/rm', '-f', p.daemon);
        }
        renameSync(preserved, p.agent);
        if (wasLoaded) await checkService(login, p.log, p.agent);
        throw error;
      } finally {
        admin('/bin/rm', '-f', bootBackup);
      }
      return;
    }

    ownedFile(p.daemon, 0);
    ownedFile(preserved, account.uid);
    assert(!existsSync(p.agent) && !state(login), 'A login controller already exists');
    assert.equal(readValue(p.daemon, 'UserName'), account.username, 'The boot service belongs to another account');
    assert.equal(readValue(p.daemon, 'Label'), p.label);
    const wasLoaded = Boolean(state(boot));
    admin('/usr/bin/true');
    await removeJob(boot);
    try {
      admin('/bin/mv', p.daemon, bootBackup);
    } catch (error) {
      if (wasLoaded) await checkService(boot, p.log, p.daemon);
      throw error;
    }
    let restored = false;
    try {
      renameSync(preserved, p.agent);
      restored = true;
      if (mode === 'login') await checkService(login, p.log, p.agent);
    } catch (error) {
      if (restored) {
        await removeJob(login);
        renameSync(p.agent, preserved);
      }
      admin('/bin/mv', bootBackup, p.daemon);
      if (wasLoaded) await checkService(boot, p.log, p.daemon);
      throw error;
    }
    admin('/bin/rm', '-f', bootBackup);
  } finally {
    rmSync(temporary, { recursive: true, force: true });
  }
}

async function main(): Promise<void> {
  const [action, app, log] = process.argv.slice(2);
  assert(process.platform === 'darwin' && (action === 'boot' || action === 'login' || action === 'remove') &&
    app && log, 'Usage: macos-boot-service.mts boot|login|remove APP LOGFILE');
  const label = 'com.webmux.server';
  if (userInfo().uid === 0) throw new Error('Run as the WebMux service owner');
  execFileSync('/usr/bin/sudo', ['-v'], { stdio: 'inherit' });
  await switchMacOSService(action, { label, app, log,
    agent: path.join(homedir(), 'Library', 'LaunchAgents', `${label}.plist`),
    daemon: path.join('/Library', 'LaunchDaemons', `${label}.plist`) });
  if (action === 'boot') console.log('WebMux will start when macOS boots after the volume is unlocked.');
  if (action === 'login') console.log('WebMux will start when the service owner logs in.');
}
if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  try { await main(); }
  catch (error) {
    console.error(error instanceof Error ? error.message : error);
    process.exitCode = 1;
  }
}
