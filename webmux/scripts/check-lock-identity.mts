import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';

const root = path.resolve(process.argv[2] || path.join(import.meta.dirname, '..'));
type LockEntry = {
  name?: string; version?: string; optional?: boolean; link?: boolean;
  dependencies?: Record<string, string>; devDependencies?: Record<string, string>;
  optionalDependencies?: Record<string, string>;
};
const lock = JSON.parse(fs.readFileSync(path.join(root, 'package-lock.json'), 'utf8')) as {
  packages: Record<string, LockEntry>;
};

// An alias may be hoisted away from its declaring workspace/package. Resolve
// its installed slot with Node's upward node_modules lookup, using lock paths
// (which are POSIX paths even on Windows).
function dependencyLocation(owner: string, name: string): string | undefined {
  for (let directory = owner; ; directory = path.posix.dirname(directory)) {
    if (path.posix.basename(directory) !== 'node_modules') {
      const candidate = path.posix.join(directory, 'node_modules', name);
      if (Object.hasOwn(lock.packages, candidate)) return candidate;
    }
    if (!directory || directory === '.') return undefined;
  }
}

const aliases = new Map<string, string>();
for (const [owner, entry] of Object.entries(lock.packages)) {
  const declarations = {
    ...entry.dependencies, ...entry.optionalDependencies,
    ...(!owner.includes('node_modules/') ? entry.devDependencies : {}),
  };
  for (const [name, spec] of Object.entries(declarations)) {
    if (!spec.startsWith('npm:')) continue;
    const match = /^npm:((?:@[^/@\s]+\/)?[^/@\s]+)(?:@.+)?$/.exec(spec);
    assert(match, `Invalid npm alias declaration: ${owner}:${name}`);
    const location = dependencyLocation(owner, name);
    assert(location, `Missing lock entry for npm alias: ${owner}:${name}`);
    const target = match[1]!;
    assert(!aliases.has(location) || aliases.get(location) === target, `Conflicting alias identities: ${location}`);
    aliases.set(location, target);
  }
}

let checked = 0;
for (const [location, entry] of Object.entries(lock.packages)) {
  if (!location.includes('node_modules/') || entry.link) continue;
  const manifest = path.join(root, location, 'package.json');
  if (!fs.existsSync(manifest) && entry.optional) continue;
  assert(fs.existsSync(manifest), `Missing package: ${location}; run npm ci`);
  const actual = JSON.parse(fs.readFileSync(manifest, 'utf8')) as { name: string; version: string };
  const expectedName = aliases.get(location) ?? location.slice(location.lastIndexOf('node_modules/') + 13);
  if (entry.name !== undefined) assert.equal(entry.name, expectedName, `Lock package identity mismatch: ${location}`);
  assert.equal(actual.name, expectedName, `Package identity mismatch: ${location}`);
  assert.equal(actual.version, entry.version, `Lock version mismatch: ${location}`);
  checked++;
}
assert(!fs.existsSync(path.join(root, 'frontend/package-lock.json')), 'Use the workspace lockfile only');
console.log(`Verified ${checked} installed package identities against the workspace lockfile.`);
