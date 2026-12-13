import { spawn } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { normalizeBackendTarget } from '../frontend/src/utils/proxyTarget.ts';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const frontendDir = path.resolve(__dirname, '../frontend');
const viteBin = path.resolve(__dirname, '../node_modules/.bin/vite');

const rawArgs = process.argv.slice(2);
const viteArgs: string[] = [];
let backendArg: string | undefined = process.env.WEBMUX_BACKEND;
let secure = process.env.WEBMUX_BACKEND_SECURE === '1';

for (let i = 0; i < rawArgs.length; i++) {
  const arg = rawArgs[i];
  if (arg === '--backend' || arg === '--proxy' || arg === '-b') {
    const next = rawArgs[++i];
    if (!next) {
      console.error(`Missing URL value after ${arg}`);
      process.exit(2);
    }
    backendArg = next;
  } else if (arg.startsWith('--backend=')) {
    backendArg = arg.slice('--backend='.length);
  } else if (arg.startsWith('--proxy=')) {
    backendArg = arg.slice('--proxy='.length);
  } else if (arg === '--secure') {
    secure = true;
  } else if (arg === '--insecure') {
    secure = false;
  } else if (!arg.startsWith('-') && !backendArg && (/^https?:\/\//i.test(arg) || /^[^/]+:\d+$/.test(arg))) {
    backendArg = arg;
  } else {
    viteArgs.push(arg);
  }
}

let target: string;
try {
  target = normalizeBackendTarget(backendArg);
} catch (err) {
  console.error(err instanceof Error ? err.message : String(err));
  process.exit(2);
}

const isHelp = viteArgs.includes('--help') || viteArgs.includes('-h');
if (!isHelp) {
  console.log(`[webmux frontend] Proxying /api (HTTP + WS) -> ${target}${secure ? ' (strict TLS)' : ''}`);
}

const child = spawn(viteBin, viteArgs, {
  cwd: frontendDir,
  stdio: 'inherit',
  env: {
    ...process.env,
    WEBMUX_BACKEND: target,
    WEBMUX_BACKEND_SECURE: secure ? '1' : '0',
  },
});

child.on('exit', (code, signal) => {
  if (signal) process.kill(process.pid, signal);
  process.exit(code ?? 0);
});
