/**
 * A plan's public words, pure: the draft's body (`renderPlanBody`), the issue's one summary comment
 * (`renderPlanSummary`) and an invalid plan's sentence. The phases' titles are the model's text: the caller masks
 * them (`postable`) before they reach these. Only titles, counts and the estimate are shown; no plan text is a verb.
 */

/** A phase as shown: its masked title and its checkboxes' counts. */
interface PlanPhaseView {
  title: string;
  done: number;
  total: number;
}

/** A plan read from the pushed commit: its phases and estimate, or why it is not valid. */
export type PlanView = { ok: true; phases: readonly PlanPhaseView[]; estimate?: number } | { ok: false; why: string };

const items = (n: number): string => `${n} ${n === 1 ? "item" : "items"}`;

/**
 * A phase's title where abox numbers it: without the plan's own leading `Phase N:` (or `Phase N -`), any
 * case and any N, as abox's number is the phase's place in the plan and a second, other number would only mislead.
 */
export function phaseTitle(title: string): string {
  return title.replace(/^\s*phase\s+\d+\s*[:\-\u2013\u2014]\s*/iu, "") || title;
}

/** One line a phase: `1. Title (3 items)`, or `(1 of 3 items done)` once a box is ticked. */
export function planPhaseLines(phases: readonly PlanPhaseView[]): string[] {
  return phases.map((phase, index) => `${index + 1}. ${phaseTitle(phase.title)} (${phase.done > 0 ? `${phase.done} of ${items(phase.total)} done` : items(phase.total)})`);
}

/** The estimate's line: the plan's `Budget: $N`, or none. `as`: its label's end (", as first written"). */
function estimateLine(estimate: number | undefined, as = ""): string {
  return estimate !== undefined ? `**Estimate${as}:** $${estimate}` : `**Estimate${as}:** none given.`;
}

/** "The plan is not valid: <why>. Reply to change it.". `why` is the parser's sentence. */
export function planInvalidText(why: string): string {
  const reason = why.trim().replace(/\.$/, "");
  // "The plan has no README.md" reads on as "the plan has…"; a name such as README.md keeps its case
  const lowered = /^[A-Z][a-z]/.test(reason) ? `${reason[0]!.toLowerCase()}${reason.slice(1)}` : reason;
  return `The plan is not valid: ${lowered}. Reply to change it.`;
}

/** The plan's facts: its phases and estimate (`as`: their labels' end), or why it is not valid. */
function planFacts(view: PlanView, as = ""): string[] {
  if (!view.ok) return [planInvalidText(view.why)];
  return [`**Phases${as}:**`, "", ...planPhaseLines(view.phases), "", estimateLine(view.estimate, as)];
}

/**
 * The plan's draft body: what it holds, where the plan's live state is, how to change and approve it, the plan's
 * facts, `Closes #N`. It is written once, at the plan's delivery (no repo-host@1 op edits a change's
 * body), so it says only what stays true: the plan as first written, its facts labelled so; the plan's
 * live state is where the task's is, `abox tasks` and the web (no status lives on the issue).
 */
export function renderPlanBody(input: { number: number; prefix: string; plan: PlanView }): string {
  const issue = input.number > 0 ? ` for #${input.number}` : "";
  return [
    `This draft holds abox's plan${issue} as first written. The plan's live state is in \`abox tasks\` and the web. While the plan waits for approval, a comment here changes it, and \`${input.prefix} go\` approves it. abox then builds it on this branch.`,
    "",
    ...planFacts(input.plan, ", as first written"),
    ...(input.number > 0 ? ["", `Closes #${input.number}`] : []),
  ].join("\n");
}

/** A revision's first line: the plan revised, or a revision that changed nothing. */
const PLAN_REVISED = "Plan revised.";
const PLAN_UNCHANGED = "The plan did not change.";

/**
 * The issue's one new comment when the plan is ready: its link, its phases, its estimate and one line
 * of what a person can do; an invalid plan's says why. A revision's is the same, its first line says it
 * (`revision`). The caller adds the footer.
 */
export function renderPlanSummary(input: { url: string; prefix: string; plan: PlanView; revision?: "revised" | "unchanged" }): string {
  const head = input.revision === undefined ? [] : [input.revision === "unchanged" ? PLAN_UNCHANGED : PLAN_REVISED, ""];
  if (!input.plan.ok) return [...head, input.url !== "" ? `The plan's draft: ${input.url}` : "The plan's draft is open.", "", planInvalidText(input.plan.why)].join("\n");
  const estimate = input.plan.estimate !== undefined ? `Estimate: $${input.plan.estimate}.` : "Estimate: none given.";
  return [
    ...head,
    input.url !== "" ? `The plan is ready for review: ${input.url}` : "The plan is ready for review.",
    "",
    ...planPhaseLines(input.plan.phases),
    "",
    estimate,
    "",
    `Reply to change it, or \`${input.prefix} go\` to approve: \`budget=N\`, \`gates=phase\`.`,
  ].join("\n");
}

/** The draft the last phase delivered: its kind's word (`PR`), its id as shown (`#179`) and its link. */
interface PhasesDraft {
  short: string;
  id: string;
  url: string;
}

/**
 * The issue's one comment once the last phase is delivered (the phases post nothing there while they
 * run, their summaries are on the draft): the draft's link, one line a phase with its counts, the open items' note when
 * any, and what a person can do (`action`). The phases' titles are masked by the caller. The caller adds the footer.
 */
export function renderPhasesDelivered(input: { draft: PhasesDraft; phases: readonly PlanPhaseView[]; note?: string; action: string }): string {
  const { short, id, url } = input.draft;
  const lines = input.phases.map((phase, index) => `- Phase ${index + 1}: ${phaseTitle(phase.title)}, ${phase.done} of ${items(phase.total)}`);
  return [
    `Draft ${short} ${url !== "" ? `[${id}](${url})` : id} is ready for review.`,
    ...(lines.length > 0 ? ["", ...lines] : []),
    ...(input.note !== undefined ? ["", input.note] : []),
    "",
    input.action,
  ].join("\n");
}
