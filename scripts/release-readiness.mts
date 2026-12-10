#!/usr/bin/env node
// Admission for publication; this does not replace roadmap or release review.
import assert from 'node:assert/strict';
import { appendFileSync, readFileSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

export const releaseWorkflows = [
  { file: 'ci.yml', name: 'CI' },
  { file: 'packaging.yml', name: 'Packaging' },
  { file: 'windows-arm-native.yml', name: 'Windows ARM64 native qualification' },
] as const;

export function requiresMacOSNotarization(): boolean {
  const policy = JSON.parse(readFileSync(new URL('../packaging/macos/release-policy.json', import.meta.url), 'utf8'));
  assert(typeof policy?.requireNotarization === 'boolean', 'Invalid macOS notarization policy');
  return policy.requireNotarization;
}

export const macOSNotarizationStep = 'Verify notarized macOS release archives';

export function requireMacOSNotarizationSuccess(data: unknown, head: string, run: number): void {
  const details = data as { headSha?: string; jobs?: Array<{ name: string; status: string; conclusion: string;
    steps?: Array<{ name: string; status: string; conclusion: string }> }> } | null;
  assert(details?.headSha === head && Array.isArray(details.jobs), `Packaging run ${run}: missing exact-main job evidence`);
  const mac = details.jobs.filter(job => job?.name === 'Native bundle (macos-arm64)');
  assert(mac.length === 1 && mac[0].status === 'completed' && mac[0].conclusion === 'success' && Array.isArray(mac[0].steps),
    `Packaging run ${run}: missing successful macOS native bundle job`);
  const steps = mac[0].steps.filter(step => step?.name === macOSNotarizationStep);
  assert(steps.length === 1 && steps[0].status === 'completed' && steps[0].conclusion === 'success',
    `Packaging run ${run}: notarized macOS archive verification must pass`);
}

export function requireWorkflowSuccess(data: unknown, head: string, workflow: string): number {
  assert(Array.isArray(data) && data.length > 0 && data.length <= 100, `${workflow}: missing or invalid exact-main workflow runs`);
  const ids = new Set<number>();
  const runs = data.map((value: unknown) => {
    assert(value && typeof value === 'object' && !Array.isArray(value), `${workflow}: invalid workflow run`);
    const run = value as Record<string, unknown>;
    assert(run.workflowName === workflow && run.headSha === head && run.headBranch === 'main'
      && (run.event === 'push' || run.event === 'workflow_dispatch' || run.event === 'release'), `${workflow}: run does not qualify this exact main revision`);
    assert(typeof run.databaseId === 'number' && Number.isSafeInteger(run.databaseId) && run.databaseId > 0
      && !ids.has(run.databaseId), `${workflow}: invalid or duplicated workflow run identity`);
    ids.add(run.databaseId);
    assert(typeof run.createdAt === 'string' && Number.isFinite(Date.parse(run.createdAt)), `${workflow}: missing workflow ordering evidence`);
    assert(typeof run.status === 'string' && (run.conclusion === null || typeof run.conclusion === 'string'), `${workflow}: invalid workflow state`);
    return { event: run.event, id: run.databaseId, created: Date.parse(run.createdAt), status: run.status, conclusion: run.conclusion };
  }).filter(run => run.event !== 'release');
  // Artifact promotion must not wait on, or admit itself as, validation.
  assert(runs.length > 0, `${workflow}: no exact-main validation runs`);
  runs.sort((a, b) => b.created - a.created || b.id - a.id);
  const latest = runs[0];
  assert(latest.status === 'completed' && latest.conclusion === 'success',
    `${workflow}: latest exact-main run ${latest.id} is ${latest.status}/${latest.conclusion ?? 'no conclusion'}; successful completion is required`);
  return latest.id;
}

function main(): void {
  const [head, outputFlag, ...extra] = process.argv.slice(2);
  assert(head && /^[0-9a-f]{40}$/.test(head) && !extra.length && (!outputFlag || outputFlag === '--github-output'), 'Usage: release-readiness.mts <exact main SHA> [--github-output]');
  const output = outputFlag ? process.env.GITHUB_OUTPUT : undefined;
  assert(!outputFlag || output, '--github-output requires GITHUB_OUTPUT');
  let packagingRun = 0;
  for (const workflow of releaseWorkflows) {
    const result = spawnSync('gh', ['run', 'list', '--workflow', workflow.file, '--branch', 'main', '--commit', head,
      '--limit', '100', '--json', 'databaseId,workflowName,headSha,headBranch,event,createdAt,status,conclusion'], {
      encoding: 'utf8', timeout: 20000, maxBuffer: 4 << 20,
    });
    if (result.error) throw new Error(`${workflow.name}: cannot inspect release readiness: ${result.error.message}`);
    assert(result.status === 0, `${workflow.name}: workflow query failed: ${result.stderr.trim().slice(0, 1000)}`);
    const run = requireWorkflowSuccess(JSON.parse(result.stdout), head, workflow.name);
    if (workflow.file === 'packaging.yml') packagingRun = run;
    console.log(`${workflow.name}: latest exact-main run succeeded at ${head}`);
  }
  const notarizationRequired = requiresMacOSNotarization();
  if (notarizationRequired) {
    const result = spawnSync('gh', ['run', 'view', String(packagingRun), '--json', 'headSha,jobs'], {
      encoding: 'utf8', timeout: 20000, maxBuffer: 4 << 20,
    });
    if (result.error) throw new Error(`Cannot inspect notarization for Packaging run ${packagingRun}: ${result.error.message}`);
    assert(result.status === 0, `Packaging run ${packagingRun}: job query failed: ${result.stderr.trim().slice(0, 1000)}`);
    requireMacOSNotarizationSuccess(JSON.parse(result.stdout), head, packagingRun);
  }
  if (output) {
    appendFileSync(output, `packaging_run_id=${packagingRun}\n`);
    if (notarizationRequired) appendFileSync(output, 'macos_notarization_required=true\n');
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) main();
