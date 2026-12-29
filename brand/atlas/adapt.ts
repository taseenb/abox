// From what a box publishes to the format of the drawings (data.ts, tape.ts): `liveBox` from the live answer, `recordOf`
// from a finished run's page. The shapes here are the parts of `runner/src/observe/types.ts` that are read, so those types
// fit them. What a box does not say stays `null`, and a drawing leaves it out. Pure.
import type { Agent, Box, Change, File, Known, Member, Moves, Place, Role, Run, Session, Taken, TaskType, World } from "./data.ts";
import { NAMES, repoIn, ROLES, type Spotted, STATION_OF, TYPES } from "./data.ts";
import { changesIn, type FileFacts, filesAfter, glideFiles, momentsOf, type Sized, treesIn } from "./files.ts";
import { clamp, ease } from "./math.ts";
import { LONG_AGO, LANES } from "./motion.ts";
import type { Event, RunRecord } from "./tape.ts";

const roleOf = (name: string | null): Role | null => ROLES.find((role) => role === name || NAMES[role] === name) ?? null;
/** `acme/web#142` is `#142`. */
const refOf = (thread: string): string => (thread.includes("#") ? thread.slice(thread.lastIndexOf("#")) : thread);

/** agentd's phases (`RunPhase`) and steps (`StepStage`), as stations; 4 is agentd's place. */
export const PHASES: Readonly<Record<string, number>> = { triaging: 0, planning: 1, building: 1, correcting: 1, waiting: 1, delivering: 4 };
export const STEPS: Readonly<Record<string, number | null>> = { "starting building": 1, "starting correcting": 1, verifying: null, delivering: 4 };

export interface LiveRunFacts {
  run_id: string;
  source?: string;
  thread: string;
  title?: string | null;
  thread_url?: string | null;
  repo: string;
  project?: string;
  /** Every repository that a project's run may change, the one of its task first. Without it, only that one is known. */
  repos?: readonly string[];
  /** What the triager says that the task is. */
  type?: TaskType | null;
  phase: string | null;
  change: string | null;
  started_at: string | null;
  cost_usd: number | null;
  step: string | null;
  review_rounds: number | null;
  waiting: string | null;
  agents: readonly { session: string; agent: string | null; model: string | null; state: "active" | "idle" | "done"; started_at: string | null }[];
}
/** A line of the trail: a tool call has its name, and the file that it is on (`member`, the file's repository) where it is on one. */
export interface TrailFacts extends FileFacts {
  ts: string;
  run_id: string;
  session: string;
  agent: string | null;
  kind: string;
  name?: unknown;
  path?: unknown;
  /** Of a text that was put in: whose it is. */
  source?: unknown;
}
export interface LiveFacts {
  runs: readonly LiveRunFacts[];
  /** What waits for its turn, the next one first. */
  queue?: readonly { source: string; thread: string; repo: string }[] | undefined;
  records: readonly TrailFacts[];
  requests?: readonly Taken[];
  sessions?: readonly { harness: string; repo?: string; project?: string; started_at: string }[];
}

/** What a run works in: its repository, and in a project the others that it may change, where a box says them. */
type Tree = Pick<LiveRunFacts, "repo" | "project" | "repos">;
const reposOf = ({ repo, repos }: Tree): string[] => [...new Set([repo, ...(repos ?? [])])];

/** A page that a figure may link to. */
const pageOf = (url: unknown): string | undefined => (typeof url === "string" && /^https:\/\/[^\s/]+\/\S+$/.test(url) ? url : undefined);
/** Where the host has a box's repositories: the page of a task or of a change begins with it, and then the name of its repository. */
function rootOf(pages: readonly { repo: string; url?: string | undefined }[]): string | undefined {
  for (const { repo, url = "" } of pages) {
    const root = url.slice(0, url.toLowerCase().indexOf(`/${repo.toLowerCase()}/`) + 1);
    if (/^https:\/\/[^/?#]+\/[^?#]*$/.test(root)) return root;
  }
  return undefined;
}

/** The file a tool call is on, where that is a file of one of the run's repositories. */
export function pathOf(call: TrailFacts, tree: Tree): (Spotted & { writes: boolean }) | null {
  if (call.kind !== "tool" || typeof call.name !== "string" || typeof call.path !== "string") return null;
  const member = typeof call.member === "string" ? call.member.toLowerCase() : null;
  const repo = reposOf(tree).find((one) => one.toLowerCase() === member);
  return repo === undefined ? null : { repo, path: call.path, writes: !/^read$/i.test(call.name) };
}

const seconds = (from: string | null, to: number): Known<number> => (from === null ? null : Math.max((to - Date.parse(from)) / 1000, 0));

/** The times that a run's agents were given what Memory recalled. The trail has no word of it, and what is kept it does not know. */
const recallsIn = (records: readonly TrailFacts[]): string[] => records.filter(({ kind, source }) => kind === "synthetic" && source === "memory").map(({ ts }) => ts);

export function liveRun(one: LiveRunFacts, records: readonly TrailFacts[], now: number): Run {
  const waits = one.phase === "waiting" || one.waiting !== null;
  const mine = records.filter((record) => record.run_id === one.run_id);
  const agents = one.agents.flatMap((agent): Agent[] => {
    const role = roleOf(agent.agent);
    if (role === null) return [];
    const calls = mine.filter((record) => record.session === agent.session).flatMap((record) => {
      const on = pathOf(record, one);
      return on ? [{ file: { repo: on.repo, path: on.path }, ts: record.ts }] : [];
    });
    const [last, before] = [calls[calls.length - 1], calls[calls.length - 2]];
    return [{ role, state: agent.state, model: agent.model, file: last?.file ?? null, was: before?.file ?? null, since: last ? (seconds(last.ts, now) ?? 0) : 9 }];
  });
  const active = agents.filter((agent) => agent.state === "active").map((agent) => STATION_OF[agent.role]);
  const farthest = active.length ? Math.max(...active) : -1;
  const phase = one.phase === null ? undefined : PHASES[one.phase];
  const step = one.step === null ? undefined : STEPS[one.step];
  const taken = !waits && (step === 4 || phase === 4);
  const url = pageOf(one.thread_url);
  const root = rootOf([{ repo: one.repo, url }]);
  const changes = changesIn(mine, one.run_id);
  const recalled = recallsIn(mine).length;
  const memberOf = (repo: string): Member => {
    const files = filesAfter(changes, repo, (ts) => seconds(ts, now) ?? 0);
    const more = changes.findLast((one) => one.repo.toLowerCase() === repo.toLowerCase())?.more;
    return { repo, changed: files && files.length > 0, files, ...(more ? { more } : {}), change: null, ...(root ? { url: root + repo } : {}) };
  };
  return {
    id: one.run_id, source: one.source, ref: refOf(one.thread), title: one.title ?? null, ...(url ? { url } : {}), type: one.phase === "correcting" ? "correction" : (one.type ?? null), repo: one.repo, project: one.project ?? null, kind: one.phase === "correcting" ? "correction" : "run",
    state: waits ? "waiting" : "working", doing: one.step !== null && (taken || step !== null) ? one.step : (one.phase ?? ""), why: waits ? one.waiting : null,
    at: taken ? 3 : waits ? Math.max(farthest, phase ?? 0) : farthest >= 0 ? farthest : (step ?? phase ?? 0), packed: taken ? 1 : 0, sent: 0,
    agents, members: reposOf(one).map(memberOf), rounds: one.review_rounds, requests: null, memory: recalled ? { recalled, last: 0, kept: null, ago: LONG_AGO, bank: one.project ?? one.repo } : null, checks: null,
    asked: 1, coming: 1, going: 0, cost: one.cost_usd, seconds: seconds(one.started_at, now), real: true,
  };
}

/** What a box says of itself now. `about` is what its client knows: its name and its place. */
export function liveBox(about: { name: string; place: Known<Place> }, live: LiveFacts, now: number, more: Partial<Box> = {}): Box {
  return { ...about, state: "on", seen: null, runs: live.runs.map((one) => liveRun(one, live.records, now)), sessions: (live.sessions ?? []).map((one): Session => ({ harness: one.harness, repo: one.repo ?? one.project ?? "", project: one.project ?? null, seconds: seconds(one.started_at, now) ?? 0 })), ...(live.requests ? { requests: { taken: live.requests, ago: LONG_AGO } } : {}), queue: (live.queue ?? []).map(({ source, thread, repo }) => ({ source, ref: refOf(thread), repo, title: null, type: null })), units: null, repos: treesIn(live.records), branches: {}, memory: false, today: null, real: true, ...more };
}

/** For how long after an answer what is new in it is still coming, and what a run made is on its way out. */
const [GLIDES, LEAVES] = [1.4, 3.2];
/**
 * Between two answers: the code slides from where it was to where it is, who is new comes and who is done goes, and an agent goes
 * from file to file. It says no more than the two do: when a thing happened is when it was seen. `ago`: seconds since the second one came.
 */
export function glide(was: Run | undefined, run: Run, ago: number): Run {
  const same = was?.id === run.id ? was : undefined;
  const left = same !== undefined && (run.sent > same.sent || run.going > same.going);
  // An agent has no name of its own in an answer: it is the first, the second … of its role.
  const [before, now] = [numbered(same?.agents ?? []), numbered(run.agents)];
  const slides = same && run.at !== same.at ? 0.6 : 0;
  const fresh = ago < GLIDES;
  const agents = [...now].map(([key, one]): Agent => {
    const old = before.get(key);
    const active = old?.state === "active";
    if (one.state !== "active") return active && fresh ? { ...one, went: ago } : one;
    if (!same || !active) return { ...one, since: one.since + ago, ...(same && fresh ? { came: ago - slides } : {}) };
    return old.file?.path === one.file?.path && old.file?.repo === one.file?.repo ? { ...one, since: 9 + ago } : { ...one, was: old.file, since: ago };
  });
  const members = run.members.map((one) => ({ ...one, files: glideFiles(same?.members.find(({ repo }) => repo === one.repo)?.files ?? null, one.files, ago) }));
  const more = (run.memory?.recalled ?? 0) - (same?.memory?.recalled ?? 0);
  const memory = run.memory && more > 0 ? { ...run.memory, last: more, ago } : run.memory;
  if (!same) return { ...run, agents, members, memory, ...(was || !fresh ? {} : { moves: { ...run.moves, here: ago } }) };
  if (ago >= (left ? LEAVES : GLIDES)) return { ...run, agents, members, memory };
  const gone = fresh ? [...before].flatMap(([key, one]): Agent[] => (one.state === "active" && !now.has(key) ? [{ ...one, state: "done", went: ago }] : [])) : [];
  const moves: Moves = {
    ...run.moves, ...(run.state === same.state ? {} : { state: ago, from: same.state }),
    ...((run.rounds ?? 0) > (same.rounds ?? 0) ? { round: ago } : {}), ...(run.packed > same.packed ? { taken: ago } : {}),
  };
  // A lead beside the one that there was: that one handed off.
  if (before.has("lead-0") && leadsOf(run) > leadsOf(same)) moves.note = (2 * ago) / GLIDES;
  const to = (from: number, end: number, k: number): number => from + (end - from) * k;
  const listed = new Set(same.checks?.map(({ name }) => name));
  return {
    ...run, at: to(same.at, run.at, ease(0, 0.9, ago)), packed: to(same.packed, run.packed, ease(0, GLIDES, ago)),
    sent: to(same.sent, run.sent, ease(0.4, 2.3, ago)), going: to(same.going, run.going, ease(2, LEAVES, ago)),
    members, memory, checks: run.checks && run.checks.map((check) => (listed.has(check.name) ? check : { ...check, came: ago })), agents: [...agents, ...gone], moves,
  };
}
const leadsOf = ({ agents }: Run): number => agents.filter(({ role }) => role === "lead").length;
function numbered(agents: readonly Agent[]): Map<string, Agent> {
  const count = new Map<Role, number>();
  return new Map(agents.map((one) => {
    const n = count.get(one.role) ?? 0;
    count.set(one.role, n + 1);
    return [`${one.role}-${n}`, one];
  }));
}
/** Who sits there comes with its place and goes with it, and the others make room. */
function sit(was: readonly Session[], now: readonly Session[], ago: number): Session[] {
  // it has no name of its own: what it is and since when, to the second
  const [born, then] = [(one: Session): string => `${one.harness} ${one.repo}`, [...now]];
  // one that was still on its way goes on from where it is
  const comes = (one: Session, from: number): Session => (from + ago / LANES < 1 ? { ...one, there: from + ago / LANES } : one);
  const stay = was.flatMap((one): Session[] => {
    const n = then.findIndex((other) => born(other) === born(one) && other.seconds >= one.seconds - 1);
    const there = one.there ?? 1;
    if (n >= 0) return then.splice(n, 1).map((other) => comes(other, there));
    return there > ago / LANES ? [{ ...one, there: there - ago / LANES }] : [];
  });
  return [...stay, ...then.map((one) => comes(one, 0))];
}
/** Whether an answer has a request that the one before had not. */
const asks = (was: readonly Taken[], now: readonly Taken[]): boolean => now.some((one) => one.count > (was.find(({ secret, host, minute }) => secret === one.secret && host === one.host && minute === one.minute)?.count ?? 0));

/**
 * A run that an answer no longer has makes room, and then its lane closes: its box says that it is over, and not how it ended.
 * The next answers may come before that is done, so it goes on from where it is.
 */
function leaves(run: Run, ago: number): Run[] {
  const over = (run.moves?.over ?? 0) + ago;
  if (over >= GLIDES + LANES) return [];
  const agents = run.agents.map((one): Agent => (one.state === "active" ? { ...one, state: "done", went: ago } : one.went === undefined ? one : { ...one, went: one.went + ago }));
  return [{ ...run, agents, moves: { ...run.moves, over, cleared: Math.max(run.moves?.cleared ?? 0, Math.min(over / GLIDES, 1)), lane: Math.min(run.moves?.lane ?? 1, 1 - clamp((over - GLIDES) / LANES)) } }];
}
/** A new one has its lane opened first, from as far as it is. */
const opens = (run: Run, from: number, ago: number): Run => (from + ago / LANES < 1 ? { ...run, moves: { ...run.moves, lane: from + ago / LANES } } : run);
export const glideWorld = (was: World | null, world: World, ago: number): World => ({
  ...world,
  boxes: world.boxes.map((box) => {
    const old = was?.boxes.find((one) => one.name === box.name);
    const gone = (old?.runs ?? []).filter((run) => !box.runs.some((one) => one.id === run.id));
    const repos = ago < GLIDES && old ? Object.fromEntries(Object.entries(box.repos).map(([name, repo]) => [name, repoIn(old, name) ? repo : { ...repo, came: ago }])) : box.repos;
    const requests = box.requests && old?.requests && asks(old.requests.taken, box.requests.taken) ? { ...box.requests, ago } : box.requests;
    return { ...box, repos, sessions: old ? sit(old.sessions, box.sessions, ago) : box.sessions, ...(requests ? { requests } : {}), runs: [...box.runs.map((run) => {
      const had = old?.runs.find((one) => one.id === run.id);
      return old ? opens(glide(had, run, ago), had ? (had.moves?.lane ?? 1) : 0, ago) : glide(run, run, GLIDES + ago);
    }), ...gone.flatMap((run) => leaves(run, ago))] };
  }),
});

export interface DetailFacts {
  run: {
    run_id: string; source?: string; started: string; ended: string; thread: string; thread_url?: string | null; repo: string; project?: string; repos?: readonly string[]; kind: "run" | "correction"; title: string | null;
    outcome: string; reason: string | null; change: string | null; cost_usd: number | null; review_rounds: number | null; last_review_verdict?: string | null; block_class: string | null;
  };
  stages: readonly { ts: string; stage: string; fields: Readonly<Record<string, unknown>> }[];
  sessions: readonly { id: string; agent: string | null; model: string | null; started_at: string | null; ended_at: string | null }[];
  steps: readonly { step: string; started: string | null; ended: string | null; outcome: string | null }[];
  paths: { list: readonly string[]; more: number } | null;
  change_url?: string | null;
}

/** The files of a stored change and how much of each: from its text, as `git diff` writes it. */
export function filesOfDiff(text: string): Omit<File, "ago" | "marked">[] {
  const files: (Omit<File, "ago" | "marked"> & { added: number; removed: number })[] = [];
  let head = true;
  for (const line of text.split("\n")) {
    const named = /^diff --git a\/.* b\/(.+)$/.exec(line);
    const file = files[files.length - 1];
    if (named) {
      files.push({ path: named[1] as string, how: "edited", added: 0, removed: 0 });
      head = true;
    } else if (!file) continue;
    else if (line.startsWith("@@")) head = false;
    else if (head && line.startsWith("new file")) file.how = "added";
    else if (head && line.startsWith("deleted file")) file.how = "deleted";
    else if (!head && line.startsWith("+")) file.added++;
    else if (!head && line.startsWith("-")) file.removed++;
  }
  return files;
}

/** The changes of a project's run, one for each repository, as agentd writes them in its ledger. */
function listOf(value: unknown): { repo: string; change: string; url: unknown }[] {
  return (Array.isArray(value) ? (value as unknown[]) : []).flatMap((one) => {
    const { repo, change, url } = (one ?? {}) as Record<string, unknown>;
    return typeof repo === "string" && typeof change === "string" ? [{ repo, change, url }] : [];
  });
}

/** Why a paused run stopped, as what it waits for. */
const PAUSES: Readonly<Record<string, string>> = { answers: "for your answer", person: "for you to start it again", budget: "for more budget" };
/** The steps that are drawn, of agentd's own; the others are its housekeeping. */
const DRAWN = ["tests", "scan", "push"];

/** The most files that agents are on in a replay: of a long run's, some of them, as many in each part of it. */
const LOOKS = 48;
/** The files each session was on, one after another: more than one call on a file at a time is one. */
function looksOf(trail: readonly TrailFacts[], run: Tree): { call: TrailFacts; on: Spotted }[] {
  const last = new Map<string, string>();
  const all = trail.flatMap((call) => {
    const on = pathOf(call, run);
    if (!on || last.get(call.session) === `${on.repo} ${on.path}`) return [];
    last.set(call.session, `${on.repo} ${on.path}`);
    return [{ call, on }];
  });
  const share = Math.min(LOOKS / all.length, 1);
  return all.filter((_one, n) => Math.floor((n + 1) * share + 1e-9) > Math.floor(n * share + 1e-9));
}
/** What the reviewer said: the ledger has the last round's word only, and a round before it has none. */
const VERDICTS: Readonly<Record<string, "approved" | "changes_requested">> = { approve: "approved", approved: "approved", changes_requested: "changes_requested" };

/** A finished run as a record. `trail`: its tool calls, while the box still has them; `diff`: the text of its change. */
/** The most recalls that a replay shows one by one. */
const RECALLS = 6;
export function recordOf(detail: DetailFacts, trail: readonly TrailFacts[] = [], diff = ""): RunRecord {
  const { run } = detail;
  const zero = Date.parse(run.started);
  const at = (ts: string): number => (Date.parse(ts) - zero) / 1000;
  const text = (value: unknown): string | null => (typeof value === "string" ? value : null);
  const events: Event[] = [];
  const [asked, sorry] = [["question", "needs-info", "answered"].includes(run.outcome), run.reason ?? ""];
  const page = pageOf(run.thread_url);
  const left = (what: Change["what"], id: string, url: string | undefined): Change => ({ ref: refOf(id), what, branch: null, commits: null, ...(url ? { url } : {}) });
  const draft = (change: string, url?: unknown): Change => left("draft", change, pageOf(url) ?? (change === run.change ? pageOf(detail.change_url) : undefined));
  // A project's run names each repository that it changed; any other has the one change of its own repository.
  const named = detail.stages.flatMap(({ fields }) => [listOf(fields["changes"])]).findLast((list) => list.length) ?? [];
  const changes = named.length ? named.map(({ repo, change, url }) => ({ repo, change: draft(change, url) })) : run.change === null ? [] : [{ repo: run.repo, change: draft(run.change) }];

  for (const { ts, stage, fields } of detail.stages) {
    const t = at(ts);
    if (stage === "run_started" || stage === "triage_started" || stage === "build_started" || stage === "correction_started" || stage === "explore_started" || stage === "build_resumed" || stage === "cancelled") events.push({ at: t, stage });
    else if (stage === "build_waiting") events.push({ at: t, stage, reason: text(fields["reason"]) ?? "for its turn" });
    else if (stage === "paused") events.push({ at: t, stage: "build_waiting", reason: PAUSES[text(fields["reason"]) ?? sorry] ?? (sorry || "for you") });
    else if (stage === "blocked") events.push({ at: t, stage, reason: (text(fields["reason"]) ?? sorry).split("\n")[0] as string, class: run.block_class ?? "unknown" });
    else if ((stage === "delivery" || stage === "correction_delivery") && changes.length && run.outcome !== "blocked") events.push({ at: t, stage: "delivery", changes });
    else if (stage === "run_finished") {
      if (asked && !changes.length) events.push({ at: t, stage: "delivery", changes: [{ change: left("answer", run.thread, page) }] });
      events.push({ at: t, stage, verdict: run.outcome });
    }
  }

  // A run may end with no word for it, as one that gave its task back.
  const last = detail.stages.at(-1);
  if (last && !["running", "waiting", "paused"].includes(run.outcome) && !events.some(({ stage }) => stage === "run_finished" || stage === "blocked" || stage === "cancelled")) events.push({ at: at(last.ts), stage: "run_finished", verdict: run.outcome });

  const said = detail.stages.find(({ stage }) => stage === "triage_verdict")?.fields["type"];
  const type = TYPES.find((one) => one === said);

  // Who worked, from when to when. The lead waits while an agent of its own works.
  const count = new Map<Role, number>();
  const looks = looksOf(trail, run);
  // A lead that handed off was there until the next one came, where its harness does not say when it ended.
  const handed = new Map(detail.stages.filter(({ stage }) => stage === "rotated").map(({ fields }) => [fields["from"], detail.sessions.find(({ id }) => id === fields["session"])?.started_at ?? null]));
  let rounds = 0;
  for (const session of detail.sessions) {
    const role = roleOf(session.agent);
    if (role === null || session.started_at === null) continue;
    const n = count.get(role) ?? 0;
    count.set(role, n + 1);
    const from = at(session.started_at);
    if (role === "builder" || role === "reviewer") events.push({ at: from, stage: "agent", role: "lead", state: "idle", n: Math.max((count.get("lead") ?? 0) - 1, 0) });
    events.push({ at: from, stage: "agent", role, state: "active", n, ...(session.model ? { model: session.model } : {}) });
    for (const { call, on } of looks) if (call.session === session.id) events.push({ at: at(call.ts), stage: "look", role, repo: on.repo, path: on.path, n });
    const ended = session.ended_at ?? handed.get(session.id) ?? null;
    if (ended === null) continue;
    if (role === "reviewer" && rounds < (run.review_rounds ?? 0)) {
      rounds++;
      events.push({ at: at(ended), stage: "review", verdict: rounds === run.review_rounds ? (VERDICTS[run.last_review_verdict ?? ""] ?? null) : null });
    }
    if (handed.has(session.id)) events.push({ at: at(ended), stage: "handoff" });
    events.push({ at: at(ended), stage: "agent", role, state: "done", n });
  }

  for (const { step, started, ended, outcome } of detail.steps) {
    if (!DRAWN.includes(step)) continue;
    if (started !== null) events.push({ at: at(started), stage: "step", name: step, state: "now" });
    if (ended !== null) events.push({ at: at(ended), stage: "step", name: step, state: outcome === "ok" ? "ok" : outcome === "skipped" ? "skipped" : "failed" });
  }

  const recalls = recallsIn(trail.filter((record) => record.run_id === run.run_id));
  const step = Math.ceil(recalls.length / RECALLS);
  for (let n = 0; n < recalls.length; n += step) events.push({ at: at(recalls[n] as string), stage: "memory", recalled: Math.min(step, recalls.length - n) });

  // Which files, the trail says as they change. The change says it once more, and of a run without them for the first time: they are
  // there from the moment agentd takes it. Of several changes it has the files of the first alone (runner/src/run/verify-unit.ts).
  const known = new Map<string, Sized>();
  for (const { ts, repo, files, more } of momentsOf(changesIn(trail, run.run_id))) for (const file of files) {
    known.set(`${repo} ${file.path}`, file);
    events.push({ at: at(ts), stage: "file", repo, ...file, more });
  }
  const news = (repo: string, file: Sized): boolean => {
    const was = known.get(`${repo} ${file.path}`);
    return !was || (file.added !== null && (was.added !== file.added || was.removed !== file.removed));
  };
  const repo = changes[0]?.repo ?? run.repo;
  const sizes = filesOfDiff(diff);
  const files = sizes.length ? sizes : (detail.paths?.list ?? []).map((path) => ({ path, how: "edited" as const, added: null, removed: null }));
  // The ledger counts them all, and names some.
  const listed = new Set([...files.map(({ path }) => path), ...[...known.keys()].filter((key) => key.startsWith(`${repo} `)).map((key) => key.slice(repo.length + 1))]);
  const more = detail.paths ? Math.max(detail.paths.list.length + detail.paths.more - listed.size, 0) : 0;
  const taken = Math.min(...events.filter((event) => event.stage === "step" || event.stage === "delivery" || event.stage === "blocked").map((event) => event.at));
  if (files.length && Number.isFinite(taken)) for (const file of files) if (news(repo, file)) events.push({ at: taken - 0.001, stage: "file", repo, ...file, more });

  const root = rootOf([{ repo: run.repo, url: page }, ...changes.map(({ repo, change }) => ({ repo, url: change.url }))]);
  return {
    id: run.run_id, source: run.source, ...(page ? { url: page } : {}), ...(root ? { root } : {}), ref: refOf(run.thread), title: run.title, repo: run.repo, project: run.project ?? null, kind: run.kind, ...(type ? { type } : {}),
    // At one moment, what ends comes before what starts.
    events: events.map((event, n) => ({ event, n })).sort((a, b) => a.event.at - b.event.at || a.n - b.n).map(({ event }) => event),
    cost: run.cost_usd, says: { files: known.size ? "each" : files.length ? "end" : "never", requests: false, memory: recalls.length > 0, checks: detail.steps.length > 0, aim: trail.length > 0 }, real: true,
  };
}

/** A story as a box would keep it: no requests, no memory, and not what the reviewer found in which file. */
export function asToday(record: RunRecord): RunRecord {
  const kept = record.events.filter(({ stage }) => stage !== "request" && stage !== "memory").map((event): Event => (event.stage === "review" ? { at: event.at, stage: event.stage, verdict: event.verdict } : event));
  return { ...record, events: kept, says: { files: "each", requests: false, memory: false, checks: true, aim: true } };
}
