/**
 * A project task's prompts: `{{PROJECT}}`'s section, each member's commands, its `AGENTS.md` files.
 * A plain repository passes no project: every value is the repository's own, and the section is empty.
 */
import { disabledMemberLine } from "../disabled-members.js";
import type { Member } from "../units.js";
import { truncate } from "../util.js";
import { fillPlaceholders } from "./prompts.js";

/** What a project task's prompts know: the project's name, its members, the issue's own repository, the slot. */
export interface ProjectContext {
  name: string;
  members: readonly Member[];
  /** The slug of the repository the issue is on (one of the members'). */
  origin: string;
  /** The project slot's number k (its tree is `project.NAME@k`). */
  slot: number;
  /** The project's members the configuration disables: not the task's, each named so its folder's absence is known. */
  disabled?: readonly string[];
}

/** A project slot's `ABOX_SLOT` is 4 + k: its ports never meet those of its members' own slots (0-3). */
const PROJECT_SLOT_BASE = 4;

export function projectAboxSlot(project: Pick<ProjectContext, "slot">): number {
  return PROJECT_SLOT_BASE + project.slot;
}

function isOrigin(project: ProjectContext, member: Member): boolean {
  return member.repo.slug.toLowerCase() === project.origin.toLowerCase();
}

function commandList(commands: readonly string[]): string {
  return commands.map((command) => `\`${command}\``).join(", ");
}

function memberLine(project: ProjectContext, member: Member): string {
  const { repo } = member;
  const parts = [`- \`${member.folder}/\` holds \`${repo.slug}\` on the base branch \`${repo.base}\`.`];
  if (isOrigin(project, member)) parts.push("The issue is on this repository.");
  parts.push(repo.setup.length > 0 ? `Setup runs ${commandList(repo.setup)}.` : "It has no setup commands.");
  parts.push(repo.test.length > 0 ? `Tests run ${commandList(repo.test)}.` : "It has no test commands.");
  return parts.join(" ");
}

/** `{{PROJECT}}`'s value: one section for a project task, empty for a plain repository. */
export function projectSection(project: ProjectContext | undefined): string {
  if (!project) return "";
  return [
    "## Project",
    "",
    `This task belongs to the project \`${project.name}\`. It can change any of the project's repositories:`,
    "",
    ...project.members.map((member) => memberLine(project, member)),
    "",
    ...(project.disabled ?? []).flatMap((slug) => [disabledMemberLine(slug), ""]),
    "Each repository's folder is a worktree on the task's branch. The `scratch/` folder holds anything that is not in a",
    "repository, and abox removes it later. Your tree is a slot of the project, and `ABOX_SLOT` is",
    `${projectAboxSlot(project)} in it.`,
  ].join("\n");
}

/** Commands for `{{SETUP}}` or `{{TESTS}}`: the repository's own list, each member's under its folder in a project. */
export function commandsValue(
  project: ProjectContext | undefined,
  own: readonly string[],
  pick: (member: Member) => readonly string[],
  none: string,
): string {
  const list = (commands: readonly string[]) =>
    commands.length > 0 ? commands.map((command) => `- \`${command}\``).join("\n") : none;
  if (!project) return list(own);
  return project.members.map((member) => `In \`${member.folder}/\`:\n\n${list(pick(member))}`).join("\n\n");
}

/**
 * Fills the template, `{{PROJECT}}` included. `{{PROJECT}}` sits at the end of a line: a project task's value starts
 * with a blank line, and a plain repository's is empty, so its prompt gains no line. A project task whose template has
 * no `{{PROJECT}}` (an override without it) gets the section before the prompt. A plain repository's prompt has no
 * project section.
 */
export function renderTemplate(
  template: string,
  names: readonly string[],
  values: Record<string, string>,
  project: ProjectContext | undefined,
): string {
  const section = projectSection(project);
  const filled = fillPlaceholders(template, names, { ...values, PROJECT: section ? `\n\n${section}` : "" });
  return section && !template.includes("{{PROJECT}}") ? `${section}\n\n${filled}` : filled;
}

/** The whole `AGENTS.md` budget of a triage prompt, for one repository or a project's members together. */
const MAX_AGENTS_MD_TOTAL = 12_000;
const MIN_MEMBER_AGENTS_MD = 3_000;

/** Each member's `AGENTS.md` cap: an equal share of the budget, at least 3,000 characters. */
export function memberAgentsMdCap(members: number): number {
  return Math.max(MIN_MEMBER_AGENTS_MD, Math.floor(MAX_AGENTS_MD_TOTAL / Math.max(1, members)));
}

/** A member's committed `AGENTS.md` (null when it has none), read as `projectAgentsMd` reads one repository's. */
export interface MemberAgentsMd {
  folder: string;
  text: string | null;
}

/**
 * `{{PROJECT_AGENTS_MD}}` in a project: each member's file under a heading with its folder, each one capped. The files
 * together stay within `MAX_AGENTS_MD_TOTAL` for any number of members: a member's file past the budget is
 * named, not included.
 */
export function renderMembersAgentsMd(entries: readonly MemberAgentsMd[]): string {
  const cap = memberAgentsMdCap(entries.length);
  let left = MAX_AGENTS_MD_TOTAL;
  return entries
    .map(({ folder, text }) => {
      if (!text) return `### \`${folder}/\`\n\n(\`${folder}/\` has no AGENTS.md)`;
      if (left <= 0) return `### \`${folder}/\`\n\n(\`${folder}/\` has an AGENTS.md, past this prompt's budget: read it in the folder)`;
      const own = Math.min(cap, left);
      left -= Math.min(text.length, own);
      return `### \`${folder}/\`\n\n${truncate(text, own)}`;
    })
    .join("\n\n");
}
