import type { Event, Part } from "@brand/atlas/tape.ts";

import { shownWord } from "./outcome";
import { roleName } from "./roles";
import { stepName } from "./run-timeline";
import { capital, NEUTRAL_WORDS, type Words } from "./words";

/** The words of a replay: what happens in a run, and who has it. */

/** `role`: whose event it is, for its square; a run's own have none. */
export interface Told {
  text: string;
  role?: string;
}

const STEP_WORDS: Record<string, string> = { now: "started", ok: "passed", skipped: "skipped", failed: "failed" };
/** A step that sends the change on does not pass or fail a check: it is done. */
const doneWord = (step: string, state: string): string => (step === "push" && state === "ok" ? "done" : (STEP_WORDS[state] ?? state));

/** An event in words; null where the bar's list does not have it: a lead that waits, a review with no verdict in the ledger, and one file of many. */
export function eventWords(event: Event, words: Words = NEUTRAL_WORDS): Told | null {
  switch (event.stage) {
    case "run_started":
      return { text: "The run starts" };
    case "triage_started":
      return { text: "Triage starts" };
    case "explore_started":
      return { text: "The search in the code starts" };
    case "build_started":
      return { text: "The build starts" };
    case "correction_started":
      return { text: "The correction starts" };
    case "agent":
      return event.state === "idle" ? null : { text: `${capital(roleName(event.role))} ${event.state === "active" ? "starts" : "finishes"}`, role: event.role };
    case "handoff":
      return { text: `${capital(roleName("lead"))} hands off to a fresh session`, role: "lead" };
    case "look":
      return { text: `${capital(roleName(event.role))} on ${event.path}`, role: event.role };
    case "review":
      return event.verdict === null ? null : { text: event.verdict === "approved" ? "The reviewer approves the change" : "The reviewer asks for changes", role: "reviewer" };
    case "step":
      return event.state === "next" ? null : { text: `${capital(stepName(event.name, words))} ${doneWord(event.name, event.state)}` };
    case "build_waiting":
      return { text: `The run waits ${event.reason}` };
    case "build_resumed":
      return { text: "The run goes on" };
    case "delivery":
      return { text: event.changes.some(({ change }) => change.what === "answer") ? "The answer is posted" : `${capital(event.changes.length > 1 ? words.changes : words.change)} ${event.changes.map(({ change }) => change.ref).join(", ")}` };
    case "blocked":
      return { text: `Blocked: ${event.reason}` };
    case "cancelled":
      return { text: "Cancelled" };
    case "run_finished":
      return { text: `The run ends: ${shownWord(event.verdict, words)}` };
    default:
      return null;
  }
}

const PHASES: readonly Event["stage"][] = ["triage_started", "explore_started", "build_started", "correction_started"];
/** The list of a run's events. A phase is in it only where the record has no agents: else who starts says it. */
export function told<T extends { event: Event }>(events: readonly T[], words: Words = NEUTRAL_WORDS): (T & Told)[] {
  const agents = events.some(({ event }) => event.stage === "agent");
  return events.flatMap((one) => {
    const said = agents && PHASES.includes(one.event.stage) ? null : eventWords(one.event, words);
    return said === null ? [] : [{ ...one, ...said }];
  });
}

/** Who has the run in a part of the bar. */
export const partWords = (who: Part["who"]): string => (who === "none" ? "no agent" : who === "waits" ? "waits" : roleName(who));

/** A moment of the run on its clock: `1:07`, or `1:02:07` from an hour on. */
export function clockWords(seconds: number): string {
  const s = Math.max(Math.floor(seconds), 0);
  const two = (n: number): string => String(n).padStart(2, "0");
  return s < 3600 ? `${Math.floor(s / 60)}:${two(s % 60)}` : `${Math.floor(s / 3600)}:${two(Math.floor(s / 60) % 60)}:${two(s % 60)}`;
}
