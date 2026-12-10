// Build-tool acquisition only: products/tests retain their caller's transport.
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

// The compiler build acquires its own locked dependencies as needed.
export const moduleDirectories = [
  'webmux/server',
  'webmux/server/internal/thirdparty/ultraviolet',
  'webmux/server/internal/thirdparty/vt',
] as const;
const DOWNLOAD_BUDGET_MS = 120_000;

type FetchOptions = { cwd: string; env: NodeJS.ProcessEnv; timeout: number; stdio: 'inherit' };
type FetchRunner = (command: string, args: string[], options: FetchOptions) => { status: number | null; error?: Error };

// Also used by the source-built compiler: go build may acquire lazy transitive
// modules. Return a child-only environment; never mutate global Go settings or
// the environment later inherited by the compiler, product or test process.
export function goModuleDownloadEnvironment(env: NodeJS.ProcessEnv): NodeJS.ProcessEnv {
  const debug = (env.GODEBUG ?? '').split(',').filter(value => value && value.split('=')[0] !== 'http2client');
  debug.push('http2client=0');
  return { ...env, GODEBUG: debug.join(',') };
}

export function prefetchGoModules(root: string, options: {
  run?: FetchRunner;
  env?: NodeJS.ProcessEnv;
  now?: () => number;
} = {}): void {
  const run: FetchRunner = options.run ?? ((command, args, settings) => spawnSync(command, args, settings));
  const env = options.env ?? process.env;
  const now = options.now ?? (() => performance.now());
  const started = now();
  // Scope the HTTP/1.1 choice to download children. Preserve proxy, SumDB, TLS,
  // credentials, toolchain and other GODEBUG settings; never use go env -w.
  for (const directory of moduleDirectories) {
    const cwd = join(root, directory);
    const manifests = ['go.mod', 'go.sum'].map(name => join(cwd, name));
    const before = manifests.map(file => readFileSync(file));
    const remaining = Math.floor(DOWNLOAD_BUDGET_MS - (now() - started));
    if (remaining <= 0) throw new Error('Go module acquisition exceeded its total budget');
    console.error(`Prefetching locked Go modules: ${directory}`);
    const result = run('go', ['mod', 'download'], {
      cwd, env: goModuleDownloadEnvironment(env), timeout: remaining, stdio: 'inherit',
    });
    for (let index = 0; index < manifests.length; index++) {
      if (!readFileSync(manifests[index]!).equals(before[index]!)) {
        throw new Error(`Go module acquisition changed a locked manifest in ${directory}`);
      }
    }
    if (result.error || result.status !== 0) {
      throw new Error(`Go module acquisition failed in ${directory}`, { cause: result.error });
    }
    if (now() - started > DOWNLOAD_BUDGET_MS) throw new Error('Go module acquisition exceeded its total budget');
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  prefetchGoModules(resolve(import.meta.dirname, '..'));
}
