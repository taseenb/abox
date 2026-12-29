// What starts a run: a bubble on the road from its source to abox, whose lines are typed, and over it a card with the task in
// the person's words, typed with them, and the type of the task once it is known. It is a message, whatever it came by. A
// new source is its mark at the start of the road (host.ts) and its words here. Pure.
import type { Box, Run, Trigger } from "../data.ts";
import type { Drawing } from "../draw.ts";
import { ICON, PORT } from "./sizes.ts";

/** The one task there is to show: how much of it is written, and what is behind it. */
export interface Asked {
  task: Trigger;
  written: number;
  /** How many are in the queue, where it is the first of them. */
  queue: number;
}

/** The task a card shows. Of a run: its own. Of a box: the one that is written or on its way in, so the card and what leaves it agree; then the first in the queue. */
export function askedOf(box: Box, run: Run | null): Asked | null {
  const one = run ?? box.runs.filter((other) => other.coming < 1).sort((a, b) => a.coming + a.asked - b.coming - b.asked)[0];
  if (one) return { task: one, written: one.asked, queue: 0 };
  const [first] = box.queue;
  return first ? { task: first, written: 1, queue: box.queue.length } : null;
}

const whereOf = ({ ref, type }: Trigger, { name, mark }: { name: string; mark: string }): string => (mark !== "github" ? `${ref} on ${name}` : `${type === "correction" ? "comment on" : "issue"} ${ref} on ${name}`);

/** Its bubble on the road; the card is tied to it wherever there is room for words (captions.ts). `whole`: the box is seen whole. */
export function trigger(d: Drawing, x: number, { task, written, queue }: Asked, from: { name: string; mark: string }, whole: boolean): void {
  const { ref, repo, title, type } = task;
  d.mark("message", [x, PORT, 0], ICON.message, "ink", 1, { typed: written });
  d.task({ at: [x, PORT, 0], ref, type, words: title ?? repo, written, link: task.url });
  d.link("trigger", [x, PORT, 0], ICON.message, task.url);
  // The rest, for the pointer: the card has the number, the type and as many of the words as it has room for, and near by the status has the repository.
  d.spot("trigger", [x, PORT, 0], 0.9, whereOf(task, from), [
    { text: title ?? repo }, ...(title === null || !whole ? [] : [{ text: repo }]),
    ...(queue ? [{ text: queue > 1 ? `1 of ${queue} in the queue` : "next in the queue", mark: "dot" as const }] : []),
  ]);
}
