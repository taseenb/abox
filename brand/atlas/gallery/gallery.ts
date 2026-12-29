// The gallery: the three views, a run played again, a live box, and the parts alone. Nothing here is part of the atlas.
import tokens from "../../tokens.json";
import {
  ANGLES, type AngleName, asToday, type Box, boxOf, Drawing, eyeOn, type Focus, glideWorld, holdsOf, liveBox, paletteOfTokens, partsOf, projectionOf, realAt, REPOS, roomOf, type Run, runAt, sceneOf,
  span, STORIES, type StoryName, svgFile, tape, type Tape, tapeOf, type World, worldAt, wordsOf,
} from "../index.ts";
import { type Event } from "../tape.ts";
import { mount, type Options, type Player } from "../player.ts";
import { bare } from "./bare.ts";
import { ANSWERS } from "./live.ts";
import { type IconName, ICONS, iconFile } from "../icons.ts";
import { DOCS, README, type Shown, WEB_UI, WEBSITE } from "../figures.ts";
import { sheet } from "./sheet.ts";

const $ = <E extends HTMLElement>(selector: string, from: ParentNode = document): E => from.querySelector(selector) as E;
const players: Player[] = [];
const figure = (host: HTMLElement, options: Options): Player => {
  const player = mount(host, options);
  players.push(player);
  return player;
};
const button = (words: string, press: () => void): HTMLButtonElement => {
  const one = document.createElement("button");
  one.textContent = words;
  one.addEventListener("click", press);
  return one;
};
const alone = (run: Run, more: Partial<Box> = {}): World => ({ client: "your laptop", host: "GitHub", boxes: [boxOf(run, more)] });
const html = document.documentElement;

/** One box, all of them, and one run: a click goes nearer, and Escape comes back. */
function worldSection(): Player {
  const nav = $("#world nav");
  let focus: Focus = { box: "office-pc", run: null };
  const world = figure($("#world .atlas"), { world: worldAt, still: 10, focus, onOpen: open });
  function open(what: string): void {
    const [kind, id = ""] = what.split(":");
    const holds = worldAt(world.clock()).boxes.find((one) => one.runs.some((run) => run.id === id));
    go(kind === "box" ? { box: id, run: null } : { box: holds?.name ?? focus.box, run: id });
  }
  function go(to: Focus): void {
    focus = to;
    world.go(to);
    const run = worldAt(world.clock()).boxes.flatMap((one) => one.runs).find((one) => one.id === to.run);
    nav.replaceChildren(...[button("All boxes", () => go({ box: null, run: null })), ...(to.box ? [button(to.box, () => go({ box: to.box, run: null }))] : []), ...(to.run ? [button(run?.ref ?? to.run, () => {})] : [])]);
    nav.lastElementChild?.setAttribute("aria-current", "true");
  }
  go(focus);
  addEventListener("keydown", (event) => {
    if (event.key === "Escape" && focus.box) go(focus.run ? { box: focus.box, run: null } : { box: null, run: null });
  });
  let [angle, held]: [AngleName | undefined, boolean] = [undefined, false];
  $("[data-set=angle]").addEventListener("click", (event) => {
    angle = angle ? undefined : "above";
    world.set({ angle });
    (event.target as HTMLElement).textContent = angle ? "From the corner" : "From above";
  });
  $("[data-set=hold]").addEventListener("click", (event) => {
    held = !held;
    world.set({ speed: held ? 0 : 1 });
    (event.target as HTMLElement).textContent = held ? "Go on" : "Pause";
  });
  return world;
}

/** A run, played again. */
function replaySection(): Player {
  const section = $("#replay");
  let [name, today, playing]: [StoryName, boolean, boolean] = ["feature", false, true];
  let now: Tape = tapeOf(STORIES[name]);
  const [play, track, head, output, list] = [$<HTMLButtonElement>(".time button", section), $(".track", section), $(".head", section), $("output", section), $("ol", section)];
  const run = figure($(".atlas", section), {
    still: 0, focus: { box: "abox-01", run: now.record.id },
    world: (clock) => alone(runAt(now, Math.min(clock, now.length)), { repos: today ? {} : REPOS }),
    onClock: tick,
  });
  const time = (s: number): string => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, "0")}`;
  const NAME: Record<string, string> = { triage: "triager", none: "" };
  function tick(clock: number): void {
    const t = Math.min(clock, now.length);
    head.style.left = `${(100 * t) / now.length}%`;
    const words = wordsOf(runAt(now, t));
    output.textContent = `${time(realAt(now, t))} of ${time(realAt(now, now.length))}`;
    track.setAttribute("aria-valuetext", `${span(realAt(now, t))}: ${words}`);
    partsOf(now).forEach((part, n) => (($(".parts", section).children[n] as HTMLElement | undefined)?.setAttribute("data-now", String(t >= part.from && t < part.to))));
    let last = 0;
    now.plays.forEach((at, n) => at <= t && (last = n));
    [...list.children].forEach((item, n) => item.setAttribute("data-now", String(n === last)));
    if (playing && clock >= now.length) hold(true);
  }
  function hold(stop: boolean): void {
    playing = !stop;
    play.textContent = playing ? "Pause" : "Play";
    run.set({ speed: playing ? 1 : 0 });
  }
  const say = ({ at, stage, ...rest }: Event): string => `${time(at)} ${stage} ${Object.values(rest).map((value) => (typeof value === "object" && value ? Object.values(value).join(" ") : String(value))).join(" ")}`;
  function choose(next: StoryName, as: boolean): void {
    [name, today] = [next, as];
    now = tapeOf(as ? asToday(STORIES[next]) : STORIES[next]);
    for (const one of $("nav", section).children) one.setAttribute("aria-current", String(one.textContent === next));
    for (const one of section.querySelectorAll<HTMLElement>("[data-says]")) one.setAttribute("aria-pressed", String((one.dataset["says"] === "today") === as));
    $(".parts", section).replaceChildren(...partsOf(now).map(({ who, from, to }) => {
      const one = document.createElement("div");
      one.dataset["who"] = who;
      one.style.flex = `${to - from} 0 0`;
      if (!["agentd", "waits", "none", "explorer"].includes(who)) one.style.setProperty("--tone", `var(--agent-${who})`);
      one.textContent = NAME[who] ?? who;
      one.title = `${NAME[who] ?? who}, ${span(Math.max(realAt(now, to) - realAt(now, from), 0))}`;
      return one;
    }));
    list.replaceChildren(...now.record.events.map((event, n) => {
      const item = document.createElement("li");
      item.textContent = item.title = say(event);
      item.addEventListener("click", () => { hold(true); run.seek(now.plays[n] as number); });
      return item;
    }));
    run.set({});
    run.go({ box: "abox-01", run: now.record.id });
    run.seek(0);
    hold(false);
  }
  $("nav", section).append(...(Object.keys(STORIES) as StoryName[]).map((story) => button(story, () => choose(story, today))));
  for (const one of section.querySelectorAll<HTMLElement>("[data-says]")) one.addEventListener("click", () => choose(name, one.dataset["says"] === "today"));
  play.addEventListener("click", () => {
    if (!playing && run.clock() >= now.length) run.seek(0);
    hold(playing);
  });
  const drag = (event: PointerEvent): void => {
    const rect = track.getBoundingClientRect();
    run.seek(now.length * Math.min(Math.max((event.clientX - rect.left) / rect.width, 0), 0.9999));
  };
  track.addEventListener("pointerdown", (event) => { hold(true); track.setPointerCapture(event.pointerId); drag(event); });
  track.addEventListener("pointermove", (event) => { if (track.hasPointerCapture(event.pointerId)) drag(event); });
  track.addEventListener("keydown", (event) => {
    const by = { ArrowLeft: -1, ArrowRight: 1 }[event.key];
    if (!by) return;
    event.preventDefault();
    hold(true);
    run.seek(Math.min(Math.max(run.clock() + by, 0), now.length));
  });
  choose("feature", false);
  return run;
}

/** A box as it answers now. */
function liveSection(): void {
  const EVERY = 4;
  let shown = -1;
  const worldOf = (n: number): World => {
    const { at, live } = ANSWERS[n] as (typeof ANSWERS)[number];
    return { client: "your laptop", host: "GitHub", example: true, boxes: [liveBox({ name: "office-pc", place: "network" }, live, at)] };
  };
  figure($("#live .atlas"), {
    still: 0, focus: { box: "office-pc", run: null },
    world: (clock) => {
      const n = Math.floor(clock / EVERY) % ANSWERS.length;
      if (n !== shown) $("#live pre").textContent = JSON.stringify(ANSWERS[(shown = n)]?.live, null, 1);
      return glideWorld(n ? worldOf(n - 1) : null, worldOf(n), clock % EVERY);
    },
  });
}

/** What a run and a box can be. */
function statesSection(): void {
  const small = (into: HTMLElement, title: string, line: string, options: Options): Player => {
    const one = document.createElement("figure");
    one.innerHTML = `<div class="atlas"></div><figcaption><b></b> <span></span></figcaption>`;
    ($("b", one)).textContent = title;
    ($("span", one)).textContent = line;
    into.append(one);
    return figure($(".atlas", one), options);
  };
  const at = (story: StoryName, t: number, change: Partial<Run> = {}): Options => {
    const moment = Math.min(t, tape(story).length);
    return { world: () => alone({ ...runAt(tape(story), moment), ...change }), still: moment, focus: { box: "abox-01", run: STORIES[story].id }, labels: "none" };
  };
  const states = $("#states .grid");
  small(states, "In the queue.", "The lane is dark, and its code is not there.", at("feature", 0, { state: "queued", asked: 1 }));
  small(states, "Active.", "The lane is lit up to the code, and an agent is over it.", at("feature", 25));
  small(states, "Waiting for you.", "Its station is framed, and the ring of a wait is tied to it.", at("waiting", 99));
  small(states, "Blocked.", "The lane is shut where it stopped, with a cross tied to it. The outlines are what it changed.", at("blocked", 99));
  small(states, "Cancelled.", "Only the code's outline is left.", at("cancelled", 99));
  small(states, "Delivered.", "The lane is dark, and the draft is at the end of the way.", at("feature", 99));

  const boxes = $("#boxes .grid");
  const rest = (more: Partial<Box>): Options => ({ world: () => ({ client: "your laptop", host: "GitHub", boxes: [boxOf(runAt(tape("feature"), 0), { runs: [], today: null, ...more })] }), still: 0, focus: { box: "abox-01", run: null } });
  small(boxes, "Nothing to do.", "It has no lane until a run comes.", rest({}));
  small(boxes, "A run is over, and one comes.", "Its lane closes behind it, and another opens. The others make room. The box shrinks and grows with them.", { world: (clock) => worldAt(26 + (clock % 14)), still: 0, labels: "none", focus: { box: "cloud-1", run: null } });
  small(boxes, "On standby.", "A lid is over the lanes: nothing starts.", rest({ state: "standby" }));
  small(boxes, "No answer.", "Its outline, and since when. The last thing known is not drawn as if it were now.", rest({ state: "unreachable", seen: "14:02" }));
  small(boxes, "Not read yet.", "It answers, and what it does isn't known: its port is there, and nothing is drawn in it.", rest({ state: "unread", why: "press it to log in" }));
  const many = (clock: number): World => {
    const { boxes: [one, two, three], ...world } = worldAt(clock) as World & { boxes: [Box, Box, Box] };
    return { ...world, boxes: [one, { ...two, state: "standby", runs: [] }, { ...three, state: "unread", why: "press it to log in" }, { ...one, name: "vm-2", state: "unreachable", seen: "14:02" }] };
  };
  small(boxes, "All of them, among the others.", "At work, on standby, not read yet, and with no answer.", { world: (clock) => many(24 + (clock % 14)), still: 0, focus: { box: null, run: null } });
}

/** The figures of each surface. */
function figuresSection(): void {
  for (const [surface, figures] of Object.entries({ Website: WEBSITE, Docs: DOCS, README, "Web UI": WEB_UI })) {
    const head = document.createElement("h3");
    head.textContent = surface;
    $("#figures").append(head);
    for (const { name: title, sizes, ...options } of Object.values<Shown>(figures)) {
      const one = document.createElement("figure");
      const words = document.createElement("figcaption");
      words.textContent = `${title}. ${Object.values(sizes).map(([w, h]) => `${w} by ${h}`).join(", ")}`;
      one.append(...Object.values(sizes).map(([w, h]) => {
        const host = document.createElement("div");
        host.className = "atlas sized";
        host.style.cssText = `width:${w}px;height:${h}px`;
        return host;
      }), words);
      $("#figures").append(one);
      for (const host of one.querySelectorAll<HTMLElement>(".atlas")) figure(host, options);
    }
  }
}

/** The same drawings as files. */
async function stillsSection(): Promise<void> {
  const palette = paletteOfTokens(tokens.look, html.dataset["theme"] as "dark" | "light");
  const made: [string, World, Focus, 0 | 1 | 2][] = [["Many boxes", worldAt(10), { box: null, run: null }, 0], ["One box", worldAt(10), { box: "office-pc", run: null }, 1], ["One run", alone(runAt(tape("feature"), 25)), { box: "abox-01", run: "r-142" }, 2]];
  const out = await Promise.all(made.map(async ([title, of, on, near]) => {
    const eye = eyeOn(holdsOf(of, on), ANGLES.corner[(["world", "box", "run"] as const)[near]], 900, 560, roomOf(on));
    const scene: Drawing = sceneOf(of, on, near, { states: true, labels: "few", brief: false, beat: 0, zoom: eye.zoom });
    const svg = svgFile(scene, projectionOf(eye, 900, 560), palette, title);
    const zipped = await new Response(new Blob([svg]).stream().pipeThrough(new CompressionStream("gzip"))).arrayBuffer();
    const one = document.createElement("figure");
    const img = new Image();
    img.src = `data:image/svg+xml,${encodeURIComponent(svg)}`;
    img.alt = title;
    const words = document.createElement("figcaption");
    words.textContent = `${title}: ${Math.round(svg.length / 1024)} kB, ${Math.round(zipped.byteLength / 1024)} kB gzipped`;
    one.append(img, words);
    return one;
  }));
  $("#still .grid").replaceChildren(...out);
}

/** The icons, and abox's own mark. */
function iconsSection(): void {
  const says: Record<IconName, string> = {
    bot: "the event listener", github: "GitHub's own mark", draft: "a draft pull request",
    check: "a check that passed", cross: "one that failed, a blocked run",
  };
  $("#icons .icons").replaceChildren(...(Object.keys(ICONS) as IconName[]).map((icon) => {
    const one = document.createElement("figure");
    one.innerHTML = `${iconFile(ICONS[icon])}<figcaption></figcaption>`;
    $("figcaption", one).textContent = says[icon];
    if (icon !== "github") one.classList.add("askew");
    return one;
  }));
}

/** The page's own switches: the theme, and what every figure has. */
function switches(): void {
  const resheet = sheet($("#parts .sheet"));
  $("[data-set=theme]").addEventListener("click", ({ currentTarget }) => {
    const light = html.dataset["theme"] !== "light";
    html.dataset["theme"] = light ? "light" : "dark";
    (currentTarget as HTMLElement).textContent = light ? "Dark" : "Light";
    resheet();
    void stillsSection();
  });
  const toggle = (name: string, set: (on: boolean) => Partial<Options>): void => $(`[data-set=${name}]`).addEventListener("click", ({ currentTarget }) => {
    const one = currentTarget as HTMLElement;
    const on = one.getAttribute("aria-pressed") !== "true";
    one.setAttribute("aria-pressed", String(on));
    for (const player of players) player.set(set(on));
  });
  toggle("states", (on) => ({ states: on }));
  toggle("status", (on) => ({ status: on }));
  toggle("labels", (on) => ({ labels: on ? "all" : "few" }));
}

const query = new URLSearchParams(location.search);
if (query.has("bare")) bare(query);
else {
  // `world` and `run` are there for the console, and for a script that takes pictures.
  Object.assign(window, { world: worldSection(), run: replaySection() });
  liveSection();
  statesSection();
  figuresSection();
  iconsSection();
  void stillsSection();
  switches();
}
