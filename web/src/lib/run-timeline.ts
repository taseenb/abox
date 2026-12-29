import type { RunDetail, RunSession, RunStage, RunStep } from "@api/types";

import { toMs } from "./format";
import { shownWord } from "./outcome";
import { roleName, sessionName } from "./roles";
import { NEUTRAL_WORDS, type Words } from "./words";


export const TIMELINE_ROLES = ["triage", "lead", "builder", "reviewer"] as const;
export type TimelineRole = (typeof TIMELINE_ROLES)[number] | "other";

/** An agent abox does not know (an extension's) takes the first spare hue. */
export const roleOf = (agent: string | null): TimelineRole => ((TIMELINE_ROLES as readonly string[]).includes(agent ?? "") ? (agent as TimelineRole) : "other");

const STEP_NAMES: Record<string, string> = { export: "export", tests: "tests", scan: "secret scan", push: "push" };
export const stepName = (step: string, w: Words = NEUTRAL_WORDS): string => STEP_NAMES[step] ?? shownWord(step, w).replaceAll("_", " ");

export const stageName = (stage: string, w: Words = NEUTRAL_WORDS): string => shownWord(stage, w).replaceAll("_", " ");

/** A moment of the ledger in words; a handoff says to which session. */
export const markName = ({ stage, fields }: RunStage, w: Words = NEUTRAL_WORDS): string => `${stageName(stage, w)}${stage === "rotated" && typeof fields["number"] === "number" ? ` to session ${fields["number"]}` : ""}`;

export const roleColour = (role: TimelineRole): string => `var(--agent-${role === "other" ? "spare1" : role})`;

export interface Lane {
  session: RunSession;
  role: TimelineRole;
  name: string;
  depth: number;
  start: number | null;
  end: number | null;
  open: boolean;
}

export interface TimedStep extends RunStep {
  start: number | null;
  end: number | null;
}

export interface Mark {
  stage: string;
  name: string;
  ts: string;
  at: number;
}

export interface TimelineModel {
  start: number;
  end: number;
  lanes: Lane[];
  steps: TimedStep[];
  marks: Mark[];
  spans: boolean;
}

const ms = (value: string | null | undefined): number | null => (value === null || value === undefined ? null : toMs(value));

function ordered(sessions: readonly RunSession[]): Array<{ session: RunSession; depth: number }> {
  const ids = new Set(sessions.map((s) => s.id));
  const byStart = (a: RunSession, b: RunSession) => (ms(a.started_at) ?? Infinity) - (ms(b.started_at) ?? Infinity);
  const children = new Map<string, RunSession[]>();
  const roots: RunSession[] = [];
  for (const session of sessions) {
    if (session.parent !== null && ids.has(session.parent) && session.parent !== session.id) {
      const list = children.get(session.parent) ?? [];
      list.push(session);
      children.set(session.parent, list);
    } else {
      roots.push(session);
    }
  }
  const out: Array<{ session: RunSession; depth: number }> = [];
  const seen = new Set<string>();
  const walk = (session: RunSession, depth: number) => {
    if (seen.has(session.id)) return;
    seen.add(session.id);
    out.push({ session, depth });
    for (const child of [...(children.get(session.id) ?? [])].sort(byStart)) walk(child, depth + 1);
  };
  for (const root of [...roots].sort(byStart)) walk(root, 0);
  // a cycle the ledger should never hold leaves sessions unvisited: they follow, flat
  for (const session of sessions) if (!seen.has(session.id)) walk(session, 0);
  return out;
}

export function timelineOf(detail: RunDetail, now: number, words: Words = NEUTRAL_WORDS): TimelineModel {
  const running = detail.run.outcome === "running";
  const builders = detail.sessions.filter((s) => roleOf(s.agent) === "builder").sort((a, b) => (ms(a.started_at) ?? Infinity) - (ms(b.started_at) ?? Infinity));
  const number = new Map(builders.map((s, i) => [s.id, i + 1]));
  const lanes: Lane[] = ordered(detail.sessions).map(({ session, depth }) => {
    const role = roleOf(session.agent);
    const n = number.get(session.id);
    const start = ms(session.started_at);
    const end = ms(session.ended_at);
    return { session, role, name: n !== undefined && builders.length > 1 ? `${roleName("builder")} ${n}` : sessionName(session.agent, session.session), depth, start, end, open: start !== null && end === null };
  });
  const steps: TimedStep[] = detail.steps.map((step) => ({ ...step, start: ms(step.started), end: ms(step.ended) }));
  const marks: Mark[] = detail.stages.flatMap((stage: RunStage) => {
    const at = ms(stage.ts);
    return at === null ? [] : [{ stage: stage.stage, name: markName(stage, words), ts: stage.ts, at }];
  });

  const times = [ms(detail.run.started), ms(detail.run.ended), ...lanes.flatMap((l) => [l.start, l.end]), ...steps.flatMap((s) => [s.start, s.end]), ...marks.map((m) => m.at)].filter(
    (t): t is number => t !== null,
  );
  if (running) times.push(now);
  const start = times.length > 0 ? Math.min(...times) : now;
  let end = times.length > 0 ? Math.max(...times) : now;
  if (end <= start) end = start + 1000;
  // an open lane runs to the axis' end: now while the run works, the run's last moment after
  for (const lane of lanes) if (lane.open) lane.end = end;
  return { start, end, lanes, steps, marks, spans: lanes.some((l) => l.start !== null) };
}

export function place(model: Pick<TimelineModel, "start" | "end">, from: number, to: number): { left: number; width: number } {
  const total = model.end - model.start;
  const left = Math.min(100, Math.max(0, ((from - model.start) / total) * 100));
  const right = Math.min(100, Math.max(left, ((to - model.start) / total) * 100));
  return { left, width: Math.max(0.5, right - left) };
}

export function ticks(model: Pick<TimelineModel, "start" | "end">): Array<{ at: number; seconds: number }> {
  return [0, 25, 50, 75, 100].map((at) => ({ at, seconds: ((model.end - model.start) * at) / 100 / 1000 }));
}
