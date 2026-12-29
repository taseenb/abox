// The words of a figure: what a box, a project or a run is doing, one fact to a line, each named for what it is. A status is
// in a fixed place at the figure's bottom left corner, which the camera keeps free (`eyeOn`), so it never covers the drawing. Pure.
import type { Box, Change, Member, Role, Run, Session, Unit, World } from "./data.ts";
import { aheadOf, answers, branchIn, changesOf, draftOf, headOf, known, NAMES, type Place, shortOf, span, STATION_OF, unitOf, usd } from "./data.ts";
import { legOf } from "./parts/proxy.ts";
import type { Focus } from "./scene.ts";

/** A line of a caption. `mark`: a bullet, or the icon of a state: an agent is at work, a run waits, or it is blocked. Without one it says where or what the thing is. */
export interface Row {
  text: string;
  mark?: "dot" | "run" | "wait" | "cross";
  /** It goes on with the line before: no icon, and the same colour. */
  more?: boolean;
  /** What one run is doing: the agent at work, or none. The frame of a caption with this line has that agent's colour, or that of a wait or a stop. */
  agent?: Role | null;
  /** The agent that the line is about: it has that agent's colour, not that of a state. */
  who?: Role;
  /** A branch, after the text: its icon says what it is, and no word does. */
  branch?: string;
}
export interface Panel {
  title: string;
  rows: Row[];
}
/** How wide a status is, in pixels, in every view and whatever it says; and how high at the most: eight lines. The rest of it scrolls. */
export const WIDTH = 224;
export const MOST = 138;
/** The room it takes with all its lines, so the drawing never moves for it. */
const w = WIDTH + 16;
const whole = { w, h: MOST + 14 };
// A run seldom says all that it can: with a long reason it has a line or two of its margin.
export const ROOM = { world: whole, box: whole, run: { w, h: 122 }, gate: { w, h: 38 } } as const;

/** What a drawing of invented data says of it. */
export const EXAMPLE = "Example data";

export const PLACE_NAMES: Record<Place, string> = { here: "on your computer", network: "on your network", cloud: "in the cloud" };
const dot = (text: string): Row => ({ text, mark: "dot" });
const live = (text: string, who?: Role): Row => ({ text, mark: "run", ...(who && { who }) });
export const count = (n: number, one: string, many = `${one}s`): string => `${n} ${n === 1 ? one : many}`;
const LONGEST = 34;
const cut = (text: string, most = LONGEST): string => (text.length > most ? `${text.slice(0, most - 1)}…` : text);
/** The letters of a status's title. */
const LINE = 31;

/** How many of what: active runs, those that wait, those that are blocked, a person's own sessions, and the queue. */
export function countsOf({ runs, sessions = [], queue = [], today = null }: { runs: readonly Run[]; sessions?: readonly Session[]; queue?: Box["queue"]; today?: number | null }): Row[] {
  const are = (state: Run["state"]): number => runs.filter((run) => run.state === state && run.moves?.over === undefined).length;
  const [active, waiting, blocked, queued] = [are("working"), are("waiting"), are("blocked"), runs.filter((run) => run.state === "queued").length + queue.length];
  const rows: Row[] = [
    ...(active ? [{ text: count(active, "active run"), mark: "run" } as const] : []),
    ...(waiting ? [{ text: count(waiting, "waiting run"), mark: "wait" } as const] : []),
    ...(blocked ? [{ text: count(blocked, "blocked run"), mark: "cross" } as const] : []),
    ...(sessions.length ? [dot(count(sessions.length, "direct mode session"))] : []),
    ...(queued ? [dot(`${count(queued, "run")} in the queue`)] : []),
  ];
  return [...(rows.length ? rows : [dot("no active run")]), ...(today === null ? [] : [dot(`${usd(today)} spent today`)])];
}
/** Of a box that answers, and has not said what it does. */
export const UNREAD = "not read yet";
const downOf = (box: Box): Row[] | null =>
  box.state === "unreachable" ? [dot(box.seen === null ? "no answer" : `no answer since ${box.seen}`)] : box.state === "unread" ? [dot(UNREAD), ...(box.why ? [{ text: box.why }] : [])] : box.state === "standby" ? [dot("on standby"), dot("no new run starts")] : null;
export const unitRows = (box: Box, unit: Unit): Row[] => countsOf({ runs: box.runs.filter((run) => unitOf(run) === unit.name) });

const onBranch = (text: string, branch: string | null | undefined): Row => (branch ? { text, branch: cut(branch) } : { text });
/** A repository: its default branch where a box knows it, and what its run does, or how many it has. `change`: what the run that is looked at left, with the branch it is on. `mine`: the run of its lane. */
export function repoRows(box: Box, repo: string, project: string | null, change: Change | null = null, mine?: Run): Row[] {
  const runs = mine ? [mine] : box.runs.filter((run) => run.repo === repo && (project === null || run.project === project));
  return [
    ...(branchIn(box, repo) ? [onBranch("", branchIn(box, repo))] : []),
    ...(change?.branch ? [onBranch(draftOf(change), change.branch)] : []),
    ...(runs.length === 1 ? runRows(runs[0] as Run) : countsOf({ runs })),
  ];
}
/** One repository of a run that works in several: its default branch, what the run changed there and what it left. */
export const memberRows = (box: Box, { repo, files, more = 0, change }: Member): Row[] => [
  ...(branchIn(box, repo) ? [onBranch("", branchIn(box, repo))] : []), ...(change ? [onBranch(draftOf(change), change.branch)] : []),
  ...(files ? [dot(files.length ? `${count(files.length + more, "file")} changed` : "no file changed")] : []),
];
/** The repositories of a run that works in several: each with the branch of its draft, or its default one, and then what the run does. */
export const severalRows = (box: Box, run: Run): Row[] => [...run.members.map(({ repo, change }) => onBranch(repo, change?.branch ?? branchIn(box, repo))), ...runRows(run)];
/** A project: its repositories by their whole names, so with whose they are, and what goes on in it. */
export const projectRows = (box: Box, unit: Unit): Row[] => [...unit.repos.map((repo) => onBranch(repo, branchIn(box, repo))), ...unitRows(box, unit)];
export const isProject = (unit: Unit): boolean => !(unit.repos.length === 1 && unit.repos[0] === unit.name);

/** What a run left: each draft by its number is at the end of its way. */
function deliveredAs(run: Run): string {
  const [first, ...more] = changesOf(run);
  return !first ? "finished" : answers(run) ? `answered on ${known(run.source).name}` : more.length ? `delivered as ${more.length + 1} PR drafts` : `delivered as ${draftOf(first.change)}`;
}
/** What a run is doing now, or what holds it: that comes first, with its icon and its reason. */
export const stateOf = (run: Run): Row => ({ ...stateIn(run), agent: run.state === "working" && run.packed <= 0.5 ? (aheadOf(run)?.role ?? null) : null });
function stateIn(run: Run): Row {
  const why = (state: string): string => (run.why === null ? state : `${state}: ${run.why}`);
  if (run.state === "waiting") return { text: why("Waiting"), mark: "wait" };
  if (run.state === "blocked") return { text: why("Blocked"), mark: "cross" };
  if (run.state === "queued") return dot(run.asked < 1 ? "the task is being written" : "in the queue");
  if (run.state === "cancelled") return dot("cancelled");
  if (run.state === "done") return dot(deliveredAs(run));
  if (run.packed > 0.5) return live(run.going > 0 || run.doing === "delivering" ? "agentd delivers the change" : "agentd checks the change");
  const first = aheadOf(run);
  if (first) {
    const same = run.agents.filter((one) => one.state === "active" && one.role === first.role).length;
    return live(same > 1 ? `${same} ${NAMES[first.role]}s active` : first.file ? `${NAMES[first.role]} on ${shortOf(first.file.path)}` : `${NAMES[first.role]} active`, first.role);
  }
  if (run.doing !== null) return live(run.doing);
  const last = run.agents.reduce<Run["agents"][number] | null>((far, one) => (!far || STATION_OF[one.role] >= STATION_OF[far.role] ? one : far), null);
  return last ? live(`${NAMES[last.role]} finished`, last.role) : live("starting");
}
const costOf = (run: Run): Row[] => (run.cost === null || run.cost < 0.005 ? [] : [dot(`${usd(run.cost)} spent`)]);
/** A run's caption in its box. */
export const runRows = (run: Run): Row[] => [stateOf(run), ...costOf(run)];
export const sessionRows = (one: Session): Row[] => [dot(`direct mode with ${one.harness}`), dot(`for ${span(one.seconds)}`)];

/** What took a secret in the box's proxy in the last minutes: the ones that were asked for last, first. */
export function takenRows({ requests }: Box): Row[] {
  const by = new Map<string, number>();
  for (const { secret, host, count: n } of [...(requests?.taken ?? [])].reverse()) by.set(`${secret} to ${host}`, (by.get(`${secret} to ${host}`) ?? 0) + n);
  return [...by].slice(0, 3).map(([what, n]) => dot(`${what}: ${count(n, "request")}`));
}

/** What goes through a run's gate now, in one line: that is all there is to look at there. */
function gateOf(run: Run): string {
  const [ask] = run.requests ?? [];
  if (!ask) return run.sent > 0 && run.sent < 1 ? "agentd scans the change" : "No agent has a secret";
  const { sealed, inside } = legOf(ask.along);
  if (ask.along < 0.5) return ask.secret === null ? "A request with no secret" : inside ? "An empty place for the secret" : sealed < 1 ? "The secret joins the request" : "The service gets the secret";
  return inside ? "The answer has no secret" : sealed < 1 ? "The secret stays in the proxy" : "The answer comes back";
}

/** The status of what is looked at: a run or its gate, a box, or all of them. */
export function panelOf(world: World, focus: Focus): Panel {
  const box = world.boxes.find((one) => one.name === focus.box);
  const run = box?.runs.find((one) => one.id === focus.run);
  if (run && focus.part) return { title: gateOf(run), rows: [] };
  if (run) {
    const [files, rounds] = [run.members.reduce((sum, one) => sum + (one.files?.length ?? 0) + (one.more ?? 0), 0), run.rounds ?? 0];
    const whose = run.title === null ? "" : run.repo;
    const wide = run.members.filter((one) => one.files?.length).length;
    return {
      title: cut(headOf(run), LINE),
      rows: [
        // A task with no words has its repository in the title.
        ...(whose ? [{ text: whose }] : []), stateOf(run),
        ...(files ? [dot(`${count(files, "file")} changed${wide > 1 ? ` in ${wide} repositories` : ""}`)] : []), ...(rounds ? [dot(count(rounds, "review"))] : []), ...costOf(run),
      ],
    };
  }
  if (box) return { title: box.name, rows: [...(box.place === null ? [] : [{ text: PLACE_NAMES[box.place] }]), ...(downOf(box) ?? countsOf(box))] };
  const on = world.boxes.filter((one) => one.state === "on");
  const [rest, lost, unread] = (["standby", "unreachable", "unread"] as const).map((state) => world.boxes.filter((one) => one.state === state).length) as [number, number, number];
  const spent = on.map((one) => one.today).filter((one) => one !== null);
  return {
    title: count(world.boxes.length, "box", "boxes"),
    rows: [
      ...countsOf({ runs: on.flatMap((one) => one.runs), sessions: on.flatMap((one) => one.sessions), queue: on.flatMap((one) => one.queue), today: spent.length ? spent.reduce((a, b) => a + b, 0) : null }),
      ...(rest ? [dot(`${count(rest, "box", "boxes")} on standby`)] : []), ...(lost ? [dot(`${count(lost, "box", "boxes")} with no answer`)] : []), ...(unread ? [dot(`${count(unread, "box", "boxes")} ${UNREAD}`)] : []),
    ],
  };
}
