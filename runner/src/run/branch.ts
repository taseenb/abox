/**
 * A title's slug: lower case, ASCII letters and digits, runs of anything else one `-`, with no `-` at either end ("" when
 * nothing is left), at most `max` characters. A cut ends on a whole word: one that falls inside a word goes
 * back to the last `-` within the limit; a first word longer than the limit is cut at `max`. The branch's (48) and the
 * plan folder's (40, `run/planfiles.ts`).
 */
export function titleSlug(title: string, max: number): string {
  const full = title
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  if (full.length <= max) return full;
  const cut = full.slice(0, max);
  const word = full[max] === "-" ? cut.length : cut.lastIndexOf("-");
  return (word > 0 ? cut.slice(0, word) : cut).replace(/-+$/g, "");
}

/**
 * A run's branch: `agent/THREAD_SHORT-SLUG` (`issue-N`, say); a project task's names the origin member's
 * folder first, `agent/PREFIX-THREAD_SHORT-SLUG` (its short name, or `OWNER__REPO` when another member shares it). The
 * repo host's extension reads the issue back from either form.
 */
export function branchFor(threadShort: string, title: string, prefix?: string): string {
  const slug = titleSlug(title, 48);
  return `agent/${prefix ? `${prefix}-` : ""}${threadShort}${slug ? `-${slug}` : ""}`;
}
