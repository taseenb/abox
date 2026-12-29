// agentd for the e2e rigs (e2e-harness.ts, e2e-contracts-rig.ts): bundled once per run, run with plain node.
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, readdirSync, renameSync, statSync } from "node:fs";
import { dirname, join } from "node:path";

export const runnerDir = join(import.meta.dirname, "..");
export const repoRoot = join(runnerDir, "..");
export const tsxBin = join(runnerDir, "node_modules", ".bin", "tsx");
export const agentdSrc = join(runnerDir, "src", "agentd.ts");
export const agentdBuild = join(runnerDir, "test", ".build", "agentd.mjs");

/**
 * agentd bundled once per run into test/.build/agentd.mjs and run with plain node (tsx costs two processes and a
 * transform per start); again when runner/src or the contracts' types (contracts/) changed. Files that start together
 * build to a temp file and rename it over the bundle.
 */
export function buildAgentd(): void {
  const newest = Math.max(newestMtime(join(runnerDir, "src")), newestMtime(join(repoRoot, "contracts")));
  if (existsSync(agentdBuild) && statSync(agentdBuild).mtimeMs > newest) return;
  mkdirSync(dirname(agentdBuild), { recursive: true });
  const tmp = `${agentdBuild}.${process.pid}.tmp`;
  execFileSync(join(runnerDir, "node_modules", ".bin", "esbuild"), [
    agentdSrc,
    "--bundle",
    "--platform=node",
    "--format=esm",
    "--target=node22",
    "--packages=external",
    `--outfile=${tmp}`,
    "--log-level=warning",
  ]);
  renameSync(tmp, agentdBuild);
}

function newestMtime(dir: string): number {
  let newest = 0;
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    newest = Math.max(newest, entry.isDirectory() ? newestMtime(path) : statSync(path).mtimeMs);
  }
  return newest;
}
