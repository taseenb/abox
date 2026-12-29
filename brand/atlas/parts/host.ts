// Both ends of the way: a trigger starts a run at one, at the task's source, and what the run leaves is at the other: a draft
// where the repositories are, an answer where the question was. Today both are GitHub, which is its own mark. Any other is a
// service, by its name. The bot's head is abox's event listener: it sees a new trigger and starts the run. Each end is drawn along x, on the road, round z = 0.
import { answers, type Change, changesOf, draftOf, known, type Run } from "../data.ts";
import { ease } from "../math.ts";
import { sizeAt } from "../plates.ts";
import { type Drawing, type Mark, Road } from "../draw.ts";
import { amid, follows, LONG_AGO, NEXT, softMax } from "../motion.ts";
import { LEAVE } from "../tape.ts";
import { BOT_IN, BOT_OUT, CHANGE, GITHUB_IN, GITHUB_OUT, ICON, PORT, TRIGGER } from "./sizes.ts";
import { type Asked, trigger } from "./trigger.ts";

/**
 * What landed is a row on the road, the newest nearest to the bot. From one to the next there is room for an icon on its plate, also
 * where the plate is seen aslant: an icon is as large in every view, so the farther off, the more of the road it takes. `STEP`: what
 * that is near by, where there is room for four.
 */
const STEP = 2.6;
const stepAt = (zoom: number): number => Math.max((1.36 * sizeAt(ICON.thread, zoom)) / zoom, 2.2);
const MOST = 4;
/** How much farther out they are where the whole box is seen: the trigger's bubble, the names beside the road and the row need their room. */
const AWAY = { trigger: 4.8, in: 4.4, out: 2.7 } as const;

export const changeIcon = (change: Change): Mark["name"] => (change.what === "answer" ? "comment" : "draft");
export const triggerAt = (apart: number): number => TRIGGER - apart * AWAY.trigger;
/** `places`: how many drafts a run that is looked at can leave. GitHub is past the last of them from the start, because it never moves. */
export const githubAt = (side: "in" | "out", apart: number, places = 1): number => (side === "in" ? GITHUB_IN - apart * AWAY.in : GITHUB_OUT + (1 - apart) * (places - 1) * STEP + apart * AWAY.out);
export const mostOf = (run: Run | null | undefined): number => (!run || answers(run) ? 1 : Math.min(Math.max(run.members.length, 1), MOST));

/**
 * How much of a run's way out is to the bot, 0 … 1; the rest is outside the box. A change that agentd pushed is there already. An
 * answer comes from the code, and a change that nobody saw pushed from where it was.
 */
export const toBot = (run: Run): number => (answers(run) ? 0.75 : 0.6 * (1 - Math.min(run.sent / 2, 1)));

/** What a run leaves, outside the box: a draft for each repository that it changed, or its answer. */
interface Left {
  run: Run;
  repo: string;
  change: Change;
  /** 0 … 1: how far it is from the bot to its place. And for how many seconds it is out. */
  out: number;
  ago: number;
}
const leftOf = (run: Run): Left[] =>
  changesOf(run).map((one, n, { length }) => ({
    run, ...one, out: ease(toBot(run), 1, follows(run.going, n, length)),
    ago: (run.moves?.left ?? LONG_AGO) - LEAVE * (toBot(run) + n * NEXT),
  })).filter(({ out }) => out > 0);

/** One of them, where it is now and how large. */
interface Placed extends Left {
  x: number;
  size: number;
}
/**
 * The row, the newest first. They are things on a road: each that comes out of the bot goes to the place nearest to it, and pushes
 * the others on, so no two are ever in one place, and none goes over another. What there is no room for, and what makes room, goes
 * on into GitHub.
 */
function rowOf(runs: readonly Run[], { run: focused, apart }: End, step: number, github: number): Placed[] {
  const row: Placed[] = runs.flatMap(leftOf).sort((a, b) => a.ago - b.ago).map((one) => ({ ...one, x: BOT_OUT + (CHANGE - BOT_OUT) * one.out, size: !focused || one.run === focused ? 1 : ease(0, 1, apart) }));
  const cleared = ({ run }: Left): number => run.moves?.cleared ?? 0;
  // The oldest goes first: one that makes room behind others that stay gets smaller in its place, and the row closes.
  const stays = row.findLastIndex((one) => cleared(one) === 0);
  let room = -Infinity;
  row.forEach((one, n) => {
    const shrinks = n < stays ? cleared(one) : 0;
    const much = one.size * (1 - ease(0, 0.5, shrinks));
    one.x = softMax(one.x, room, 0.6);
    // While it is still in the bot it is small, and needs less.
    room = one.x + ((step * (1 + through(one.x))) / 2) * ease(0, 0.12, one.out) * one.size * (1 - ease(0.4, 1, shrinks));
    one.size = much;
  });
  // What makes room goes on as it stands, the drafts of one run behind each other.
  const from = new Map(row.map(({ run, x }) => [run, x]).reverse() as [Run, number][]);
  row.forEach((one, n) => {
    const ahead = github - (from.get(one.run) ?? github);
    one.x = Math.min(one.x + (n > stays ? ahead * ease(0, 1, cleared(one)) : 0), github);
    one.size *= ease(0.5 * step, 0.95 * step, github - one.x);
  });
  return row.filter(({ size }) => size > 0.02);
}

/** How near a bot what goes through it gets smaller. */
const REACH = 1.1;
/** How large a thing on the road is, 0 … 1: it goes into the bot, and comes out of it. */
export const through = (x: number): number => 0.3 + 0.7 * ease(0, REACH, Math.min(Math.abs(x - BOT_IN), Math.abs(x - BOT_OUT)));

function bot(d: Drawing, x: number, busy: boolean, says: boolean): void {
  d.mark("bot", [x, PORT, 0], ICON.bot, "ink", busy ? 1 : 0.8, { bare: true });
  if (says) d.note("bot", [x, PORT, 0], "up", 17, "event listener");
}

export interface End {
  /** Where the task that is shown came from; left out, GitHub. */
  source?: string | undefined;
  /** The host of the repositories. */
  host: string | undefined;
  /** How many drafts the run that is looked at can leave: `mostOf`. */
  places?: number;
  /** The run that is looked at; without one, all that the box left. */
  run: Run | null;
  /** 0 … 1: how much of what landed is there. */
  lands: number;
  /** How far GitHub is moved out, 0 … 1. */
  apart: number;
  busy: boolean;
}

export function begins(d: Drawing, { source, apart, busy }: End, asked: Asked | null): void {
  const x = githubAt("in", apart);
  const { name, mark } = known(source);
  d.mark(mark, [x, PORT, 0], ICON.github, "ink", 1, { bare: true });
  d.note("github-in", [x, PORT, 0], "up", 10, name);
  if (mark === "globe") d.host("github-in", [x, PORT, 0], name);
  if (asked) trigger(d, triggerAt(apart), asked, { name, mark }, apart > 0.5);
  bot(d, BOT_IN, busy, true);
}

export function ends(d: Drawing, end: End, runs: readonly Run[]): void {
  const { host, places = 1, run, lands, apart, busy } = end;
  const near = d.look.detail === "near";
  const x = githubAt("out", apart, places);
  const { name, mark } = known(run && answers(run) ? run.source : host);
  bot(d, BOT_OUT, busy, false);
  const row = rowOf(runs, end, stepAt(d.look.zoom ?? 16), x);
  const road = new Road([[BOT_OUT, PORT, 0], [CHANGE, PORT, 0]]);
  const mine = run ? row.filter((one) => one.run === run) : row;
  const several = near && mine.length > 1;
  const idOf = (one: Placed): string => (several ? `change-${one.repo}` : one === mine[0] ? "change" : `change-${one.run.id}-${one.repo}`);
  // The oldest first, as a run names its repositories.
  for (const one of row.toReversed()) {
    const { x: at, size, out, change } = one;
    if (out < 1) road.tail(d, out, 1, 0.9 * amid(out, 0.3));
    d.mark(changeIcon(change), [at, PORT, 0], ICON.thread * size * through(at), "ink", 1, { moves: out < 1 || size < 1 });
    if (out >= 1 && size >= 1) d.link(idOf(one), [at, PORT, 0], ICON.thread, change.url);
  }
  // They have their names once they are in their places.
  const [last] = mine;
  const count = runs.flatMap(leftOf).length;
  if (last && mine.every(({ out }) => out >= 1) && last.size >= 1) {
    const nameOf = ({ change, run: { ref } }: Placed): string => (change.what === "answer" ? `answer in ${ref}` : draftOf(change));
    if (near) mine.toReversed().forEach((one, n) => {
      const { commits } = one.change;
      const made = commits ? `${commits} commit${commits > 1 ? "s" : ""} by agentd` : "";
      d.note(idOf(one), [one.x, PORT, 0], n % 2 ? "up" : "near", 8, nameOf(one), several ? [{ text: one.repo }, ...(made ? [{ text: made }] : [])] : made, { r: several ? 0.6 : 0.8 });
    });
    else d.note("change", [last.x, PORT, 0], "near", 14, count > 1 ? `${count} delivered` : nameOf(last), "", { few: last.change.ref, r: 1.2 });
  }
  d.mark(mark, [x, PORT, 0], ICON.github, "ink", run ? 0.34 + 0.66 * lands : 1, { bare: true });
  if (near) d.note("github-out", [x, PORT, 0], "up", 11, name);
  if (mark === "globe") d.host("github-out", [x, PORT, 0], name);
}
