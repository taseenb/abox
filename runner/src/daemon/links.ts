/**
 * What a public text may say of a repository: its link (the repo host's remote), the repositories it must not name, the
 * values it must not hold; and the render context a reply is written with.
 */
import { describeModels } from "../config.js";
import { stageName, type RenderContext } from "../run/comments.js";
import { otherRepositories, type PublicTextScope } from "../safetext.js";
import type { ActiveRun, RunMember } from "../state.js";
import { membersOf, projectNamed } from "../units.js";
import { errorMessage } from "../util.js";
import { credentials, modelsOf, plainValues } from "./context.js";
import type { Deps } from "./deps.js";
import { marksOf, wordsOf } from "./items.js";

/** `source`: the thread's (a run's own by default), whose marks a reply names. */
export async function renderContext(d: Deps, active?: ActiveRun, source = active?.source): Promise<RenderContext> {
  const kept = active ? modelsOf(d, active) : null;
  const marks = source === undefined ? undefined : marksOf(d, source);
  return {
    prefix: d.config.mentions.prefix,
    trigger: active?.trigger,
    ...(marks ? { marks } : {}),
    words: wordsOf(d, source),
    ...(d.bound().host !== null ? { host: d.bound().host as string } : {}),
    // another source than the repo host's: its replies point at the change alone
    ...(source !== undefined && source !== d.bound().host ? { otherSource: true } : {}),
    ...(active
      ? {
          scope: await publicScope(d, active.repo, active.project, active.members),
          cost: d.costs.costView(active),
          ...(active.review_limit ? { reviewLimit: { rounds: active.review_limit.rounds } } : {}),
          stage: stageName(active.phase),
          ...(kept
            ? {
                models: describeModels(
                  kept,
                  (ref) => `\`${ref}\``,
                  active.phase === "triaging" ? ["triage"] : ["lead", "builder", "reviewer"],
                ),
              }
            : {}),
        }
      : {}),
  };
}

/**
 * The repository as a link: the repo host's remote without `.git` (git asks it once per repository); "" when the host
 * does not answer it, and a link to it is then shown as text.
 */
async function repoLink(d: Deps, repo: string): Promise<string> {
  try {
    return (await d.git.hostRemote(repo)).replace(/\.git$/, "");
  } catch (error) {
    d.log({ level: "warn", msg: "the repo host did not say the repository's remote; a link to it is shown as text", repo, error: errorMessage(error) });
    return "";
  }
}

/**
 * What a public text on the repository's thread may say. `project` (a project run's, or its thread's): the project's
 * members are not other repositories and links into any of them stay links; one no longer configured has none.
 */
export async function publicScope(d: Deps, repo: string, project?: string, held?: readonly RunMember[]): Promise<PublicTextScope> {
  const found = project === undefined || held !== undefined ? null : projectNamed(d.config, project);
  // a run's members as it claimed them, else the project's now
  const members = project !== undefined && held !== undefined ? held.map((member) => member.repo) : found ? membersOf(d.config, found).map((member) => member.repo.slug) : [];
  const memberUrls: string[] = [];
  for (const slug of members) {
    if (slug.toLowerCase() === repo.toLowerCase()) continue;
    const link = await repoLink(d, slug);
    if (link !== "") memberUrls.push(link);
  }
  return {
    repoUrl: await repoLink(d, repo),
    ...(memberUrls.length > 0 ? { memberUrls } : {}),
    otherRepos: otherRepositories(
      d.config.repos.map((entry) => entry.slug),
      repo,
      members,
    ),
    secrets: credentials(d),
    ...(plainValues(d).length > 0 ? { plain: plainValues(d) } : {}),
  };
}
