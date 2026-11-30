#!/usr/bin/env node
// Source UI/tooling policy; installed Go-only runtimes do not run this check.
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export function inspectBuildNode(version = process.versions.node) {
  const parts = /^\d+\.\d+\.\d+$/.test(version) ? version.split('.').map(Number) : [];
  const [major, minor, patch] = parts;
  const sourceBuildSupported = parts.length === 3 && parts.every(Number.isSafeInteger)
    && major === 24 && minor >= 15;
  return { version, major, minor, patch, arch: process.arch, sourceBuildSupported };
}

export function requireBuildNode(version = process.versions.node): void {
  if (!inspectBuildNode(version).sourceBuildSupported) {
    throw new Error(`Source builds require Node.js 24.x (>= 24.15.0); found ${version}. Run make to provision its private toolchain.`);
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) requireBuildNode();
