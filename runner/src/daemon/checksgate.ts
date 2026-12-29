/**
 * The checks gate between two lead sessions: each member's `setup` and `test` commands, run by the workspace helper's
 * `validate` in the slot's tree (as delivery runs them), bound by 10 minutes or `timeout_min` if lower. A failure does
 * not stop the rotation: the next session reads it first.
 */
import type { ActiveRun } from "../state.js";
import { unitOfRun } from "../units.js";
import { errorMessage, redact } from "../util.js";
import { accessFor, repoEnv, secrets } from "./context.js";
import type { Deps } from "./deps.js";

/** The gate's bound when the repository's `timeout_min` is longer. */
const CHECKS_MAX_MS = 10 * 60_000;
/** The failed command's output the next session reads. */
const CHECKS_TAIL_LINES = 40;

const NO_CHECKS = "This repository has no setup or test commands.";

interface ChecksResult {
  pass: boolean;
  /** What the next prompt says (masked). */
  text: string;
}

/** The last `count` lines of `output`. */
function tailLines(output: string, count = CHECKS_TAIL_LINES): string {
  const lines = output.replace(/\s+$/, "").split("\n");
  return lines.slice(-count).join("\n");
}

export async function runChecksGate(d: Deps, active: ActiveRun): Promise<ChecksResult> {
  const unit = unitOfRun(d.config, active);
  const nested = unit.layout === "nested";
  const values = secrets(d);
  const passed: string[] = [];
  let any = false;
  for (const member of unit.members) {
    const repo = member.repo;
    if (repo.setup.length + repo.test.length === 0) continue;
    any = true;
    const where = unit.members.length > 1 ? ` in ${repo.slug}` : "";
    const access = accessFor(d, repo.slug, active.slot ?? 0, nested ? { name: unit.name, dir: member.folder } : undefined);
    const deadlineMs = Math.min(CHECKS_MAX_MS, repo.timeout_min * 60_000);
    let outcome: Awaited<ReturnType<typeof access.helper.validate>>;
    try {
      outcome = await access.helper.validate({
        repo: repo.slug,
        slot: access.slot ?? 0,
        ...(access.project ? { project: access.project } : {}),
        setup: repo.setup,
        test: repo.test,
        deadlineMs,
        ...repoEnv(d, repo.slug),
      });
    } catch (error) {
      return { pass: false, text: redact(`The checks could not run${where}: ${errorMessage(error)}`, values) };
    }
    const failed = outcome.results.find((result) => result.code !== 0);
    if (failed) {
      const tail = tailLines(failed.output);
      const said = `The check \`${failed.command}\`${where} failed with exit code ${failed.code}. Fix this first.`;
      return { pass: false, text: redact(tail === "" ? said : `${said}\nThe last lines of its output:\n\`\`\`\n${tail}\n\`\`\``, values) };
    }
    if (outcome.timeout !== null) {
      const minutes = Math.round(deadlineMs / 60_000);
      return { pass: false, text: `The ${outcome.timeout === "setup" ? "setup" : "test"} commands${where} ran past ${minutes} minutes and were stopped. Fix this first.` };
    }
    passed.push(...outcome.results.map((result) => `\`${result.command}\``));
  }
  if (!any) return { pass: true, text: NO_CHECKS };
  return { pass: true, text: redact(`The checks passed: ${passed.join(", ")}.`, values) };
}
