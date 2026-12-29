// What a drawing is made from: boxes, their runs and sessions, as they are at one moment. A simulated story, a live answer
// and a finished run's record all become this, and nothing past this file knows which of the three it was. Pure types.
//
// `null` means that nobody says it, which is not the same as none: a drawing leaves the thing still, and claims nothing.

export type Known<T> = T | null;

export const ROLES = ["triage", "lead", "builder", "reviewer", "explorer"] as const;
export type Role = (typeof ROLES)[number];
export const NAMES: Record<Role, string> = { triage: "triager", lead: "lead", builder: "builder", reviewer: "reviewer", explorer: "explorer" };
/** The station each works at, in the order a run meets them; after the last is agentd's place. */
export const STATION_OF: Record<Role, number> = { triage: 0, lead: 1, builder: 2, reviewer: 3, explorer: 0 };
export const STATIONS = 4;

/** abox's own outcomes: there is no "failed", because a run that cannot go on is blocked, and says why. */
export type State = "queued" | "working" | "waiting" | "blocked" | "cancelled" | "done";

/** A file and the repository it is in: two repositories of a project can have the same path. */
export interface Spotted {
  repo: string;
  path: string;
}

export interface Agent {
  role: Role;
  state: "active" | "idle" | "done";
  /** The file it is on, the one it comes from, and for how many seconds it has been on it. */
  file: Known<Spotted>;
  was: Known<Spotted>;
  since: number;
  /** Seconds since it began, and since it ended. */
  came?: number;
  went?: number;
  model: Known<string>;
}

export interface File {
  path: string;
  how: "added" | "edited" | "deleted";
  /** Lines; null where only the name is known. */
  added: Known<number>;
  removed: Known<number>;
  /** Seconds since the last change to it, on the picture's clock; null in a record that does not say when. */
  ago: Known<number>;
  /** The reviewer sent it back, and it is not made again yet. */
  marked: boolean;
  /** Seconds since its first change, and how many lines it had before the last one. */
  first?: number;
  before?: number;
  /** The review that goes on finds something in it; and its last change put that right. */
  found?: boolean;
  healed?: boolean;
}

/** A request through the secrets proxy: the secret's name and the host, never a value. */
export interface Request {
  host: string;
  secret: Known<string>;
  /** 0 … 1: out to the host by a half, and back. */
  along: number;
}

export interface Check {
  name: string;
  state: "next" | "now" | "ok" | "failed" | "skipped";
  /** Seconds since it is on the list, since it began, and since its result. */
  came?: number;
  began?: number;
  ended?: number;
}

/** When the last things happened in a run, in seconds before now. A drawing eases by them, and one that is left out was long ago. */
export interface Moves {
  /** Its code is there. */
  here?: number;
  /** It came to its state, and from which. */
  state?: number;
  from?: State;
  /** The last review came to its end, and approved the change. */
  round?: number;
  approved?: number;
  /** 0 … 1: how much of the change the reviewer has read. Left out: nobody says how long that takes. */
  read?: number;
  /** 0 … 2: a handoff. By 1 the lead has written it, and by 2 the lead of the next session has it. */
  note?: number;
  /** agentd took what the run made. */
  taken?: number;
  /** What it leaves began to go out. */
  left?: number;
  /** 0 … 1: the picture of a run that is over makes room for the next one. */
  cleared?: number;
  /** Its box has it no more: since when, while its lane still closes. */
  over?: number;
  /** 0 … 1: how much of its lane is there. Left out: all of it. */
  lane?: number;
}

/** A source or a host by its name: GitHub's mark is only for GitHub. */
export const known = (name = "GitHub"): { name: string; mark: "github" | "globe" } => (name.toLowerCase() === "github" ? { name: "GitHub", mark: "github" } : { name, mark: "globe" });
/** What a run leaves on the repository's host. */
export interface Change {
  ref: string;
  what: "draft" | "answer";
  branch: Known<string>;
  commits: Known<number>;
  /** Its page at the host, for a link. */
  url?: string | undefined;
}

/** A repository that a run works in: the one of its task, and in a project any other that it may change. Each that it changes gets a change of its own. */
export interface Member {
  repo: string;
  /** Whether the run changed it; `files` says which files, where that is known. */
  changed: Known<boolean>;
  files: Known<File[]>;
  /** How many more it changed, that nobody named. */
  more?: number;
  change: Known<Change>;
  /** Its page at the host, for a link. */
  url?: string | undefined;
}

/** What a task can be: what a person asks for by itself (the last three), and what the triager or a label says of any other. */
export const TYPES = ["bug", "feature", "refactor", "docs", "chore", "question", "plan", "correction"] as const;
export type TaskType = (typeof TYPES)[number];

/** What starts a run: a task, in a person's words. Today it is always a GitHub issue or a comment on one; any other message can be one. */
export interface Trigger {
  /** Where it came from: the name of an extension that gives `trigger@1`. Left out: GitHub. */
  source?: string | undefined;
  /** Its thread: `#142`. */
  ref: string;
  repo: string;
  /** The person's words. */
  title: Known<string>;
  /** The type of the task; a card has it in capitals. */
  type: Known<TaskType>;
  /** Its page at its source, for a link: only where a box said it. */
  url?: string | undefined;
}

export interface Run extends Trigger {
  id: string;
  project: Known<string>;
  kind: "run" | "plan" | "question" | "correction";
  state: State;
  /** Its source's own word for what it does now (agentd's step or phase), for when no agent is at work. */
  doing: Known<string>;
  /** Why it waits, or what blocked it. */
  why: Known<string>;
  /** The station its code is at, 0 … 3; between two while it slides. */
  at: number;
  /** 0 … 1: how much of what it made is gathered at the end of the lane, where agentd checks it and sends it. */
  packed: number;
  /** 0 … 2: how far that is on its way to GitHub: 0.5 agentd scans it, at the end of its place; 1 it is through; 2 abox's bot has it. */
  sent: number;
  agents: Agent[];
  /** The first is `repo`. They are the same from the run's first moment to its last. */
  members: Member[];
  rounds: Known<number>;
  requests: Known<Request[]>;
  /** How often it recalled and kept, how many of the recalls came last, how lately (seconds), and whose memory: a repository's, or its project's. Nobody on a box says what is kept. */
  memory: Known<{ recalled: number; last: number; kept: Known<number>; ago: number; bank: string }>;
  checks: Known<Check[]>;
  /** 0 … 1 while a person writes the task: how much of it is there. */
  asked: number;
  /** 0 … 1 while its trigger comes in, and while its change goes out. */
  coming: number;
  going: number;
  cost: Known<number>;
  seconds: Known<number>;
  moves?: Moves;
  /** It happened on a box. Only the adapters (adapt.ts) say so; without it a drawing says that its data is an example. */
  real?: true;
}

/** Presence only: what is typed and answered in a session is nobody's business but the person's. */
export interface Session {
  harness: string;
  repo: string;
  project: Known<string>;
  seconds: number;
  /** 0 … 1 while it comes and while it goes: how much of its place there is. */
  there?: number;
  /** The service that a command of it asks in each turn, and the secret that the request takes there. A box doesn't say it, so only an example has it. */
  calls?: Omit<Request, "along">;
}

/** What took a secret in a box's proxy, by the minute: names and a count. The proxy can't tell who asked, so it is the box's and of no run. */
export interface Taken {
  secret: string;
  host: string;
  minute: string;
  count: number;
}

/** A repository as its paths. A large one gives the folders a run touches, and says how many files it left out. */
export interface Repo {
  name: string;
  paths: readonly string[];
  more: number;
  /** Seconds since its files are known, just after they are: the plain block gives way to them. */
  came?: number;
}

/** What a box works on: a project with its repositories, or a repository of its own. */
export interface Unit {
  name: string;
  repos: readonly string[];
}

export type Place = "here" | "network" | "cloud";
export const PLACES: readonly Place[] = ["here", "network", "cloud"];

export interface Box {
  name: string;
  /** null: nobody said where it is. */
  place: Known<Place>;
  /** `standby`: a person put it to rest. `unreachable`: the client has no answer, and `seen` says since when. `unread`: it answers, and what it does is not known yet; `why` says what for. */
  state: "on" | "standby" | "unreachable" | "unread";
  seen: Known<string>;
  why?: string;
  /** How deep the room can become with the sessions beside it, where that is known: the eye keeps as much in view, so the box is seen to grow with a lane and to shrink without it. */
  deep?: number;
  runs: Run[];
  sessions: Session[];
  queue: Trigger[];
  /** What it is set up for, at work or not; null: only what has a run is known. */
  units: Known<readonly Unit[]>;
  repos: Readonly<Record<string, Repo>>;
  /** What went through its secrets proxy in the last minutes, and the seconds since the last of it was seen. Left out: nobody says it. */
  requests?: { taken: readonly Taken[]; ago: number };
  /** The default branch of each repository it knows that of. */
  branches: Readonly<Record<string, string>>;
  /** Memory is an extension: without it there is no shelf. */
  memory: boolean;
  today: Known<number>;
  /** It is a box that answered: see `Run.real`. */
  real?: true;
}

export interface World {
  client: string;
  /** Where the repositories are, and the drafts go. Left out: GitHub (`known`). */
  host?: string;
  boxes: Box[];
  /** Written data that comes in through an adapter, as a test page's: it is an example all the same. Nothing says the opposite. */
  example?: true;
}
/** Whether any of it is invented. A drawing of it always says so (`Drawing.example`), and no surface can leave that out. */
export const isExample = ({ boxes, example }: World): boolean => example === true || boxes.some((box) => !box.real || box.runs.some((run) => !run.real));

/** A path or a repository by its last part. */
export const shortOf = (name: string): string => name.slice(name.lastIndexOf("/") + 1);
/** The project or the repository a run is in. */
export const unitOf = (one: { project: Known<string>; repo: string }): string => one.project ?? one.repo;
/** A box's units: what it says, and what its runs show. A session is in none: it has a folder of its own. */
/** What is known of a repository, and its default branch, by a name from outside: `constructor` is one. */
export const repoIn = ({ repos }: Box, name: string): Repo | undefined => (Object.hasOwn(repos, name) ? repos[name] : undefined);
export const branchIn = ({ branches }: Box, name: string): string | undefined => (Object.hasOwn(branches, name) ? branches[name] : undefined);
export function unitsOf(box: Box): Unit[] {
  const units = new Map((box.units ?? []).map((unit) => [unit.name, unit]));
  for (const one of box.runs) {
    const had = units.get(unitOf(one))?.repos ?? [];
    if (!had.includes(one.repo)) units.set(unitOf(one), { name: unitOf(one), repos: [...had, one.repo] });
  }
  return [...units.values()];
}

/** What a run left, and where: a change for each repository that it changed, or one answer. */
export const changesOf = (run: Run): { repo: string; change: Change }[] => run.members.flatMap(({ repo, change }) => (change ? [{ repo, change }] : []));
/** A draft pull request, by its number. */
export const draftOf = ({ ref }: Change): string => `PR draft ${ref}`;
/** The answer that a run gives instead of a change. */
export const answers = (run: Run): boolean => run.members[0]?.change?.what === "answer";

/** A run by its thread and its words. */
export const headOf = ({ ref, title, repo }: Trigger): string => `${ref} ${title ?? repo}`.trimStart();

/** The agent that has the run: of those at work, the one farthest on. */
export const aheadOf = (run: Run): Agent | null =>
  run.agents.filter((one) => one.state === "active").reduce<Agent | null>((far, one) => (!far || STATION_OF[one.role] > STATION_OF[far.role] ? one : far), null);

/** What a run says of itself in a few words, as the terminal's row does (cli/internal/lane). A figure's own words are in status.ts. */
export function wordsOf(run: Run): string {
  if (run.state === "queued") return "in the queue";
  if (run.state === "waiting") return run.why === null ? "waits" : `waits: ${run.why}`;
  if (run.state === "blocked") return run.why === null ? "blocked" : `blocked: ${run.why}`;
  if (run.state === "cancelled") return "cancelled";
  if (run.state === "done") {
    const [first, ...more] = changesOf(run);
    return !first ? "done" : answers(run) ? "answered" : more.length ? `${more.length + 1} PR drafts` : draftOf(first.change);
  }
  if (run.packed > 0.5) return run.going > 0 || run.doing === "delivering" ? "agentd · delivers" : "agentd · verifies";
  const first = aheadOf(run);
  // Between two agents, who had it last.
  if (!first && run.doing !== null) return run.doing;
  if (!first) return run.agents.length ? `${NAMES[run.agents.reduce((far, one) => (STATION_OF[one.role] >= STATION_OF[far.role] ? one : far)).role]} done` : "starts";
  const same = run.agents.filter((one) => one.state === "active" && one.role === first.role).length;
  return same > 1 ? `${same} ${NAMES[first.role]}s` : `${NAMES[first.role]}${first.file ? ` · ${shortOf(first.file.path)}` : ""}`;
}

export const span = (seconds: number): string => (seconds < 60 ? `${Math.round(seconds)} s` : seconds < 3600 ? `${Math.round(seconds / 60)} min` : `${Math.floor(seconds / 3600)} h ${String(Math.round((seconds % 3600) / 60)).padStart(2, "0")}`);
export const usd = (cost: number): string => `$${cost.toFixed(2)}`;
