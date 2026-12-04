import { spawnSync } from 'node:child_process';
import { nativeCompilerCLI } from './typescript-project.mts';

// Use the same native compiler for emitted helpers, UI builds and strict checks,
// independently of npm's bin links for the separate ESLint compatibility API.
const result = spawnSync(process.execPath, [nativeCompilerCLI(), ...process.argv.slice(2)], { stdio: 'inherit' });
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
