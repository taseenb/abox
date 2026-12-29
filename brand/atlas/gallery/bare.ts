// One figure and nothing else, from the page's query: for a picture of it. `box`, `run`, `story`, `clock`, `hold`, `angle`,
// `part`, `plain` (no state's colour), `nostatus`, `theme`, `w`, `h`, and a `name` for each label; `as`: two boxes in their other states.
import { type AngleName, boxOf, playedAt, STORIES, type StoryName, tape, type World, worldAt } from "../index.ts";
import { mount } from "../player.ts";

export function bare(query: URLSearchParams): void {
  document.body.className = "bare";
  document.documentElement.dataset["theme"] = query.get("theme") ?? "dark";
  const host = document.createElement("div");
  host.className = "atlas";
  host.style.cssText = `width:${query.get("w") ?? 1180}px;height:${query.get("h") ?? 720}px`;
  document.body.replaceChildren(host);
  const story = query.get("story") as StoryName | null;
  const world = (clock: number): World => {
    if (story) return { client: "your laptop", host: "GitHub", boxes: [boxOf(playedAt(tape(story), clock))] };
    const all = worldAt(clock);
    if (query.has("as")) all.boxes = all.boxes.map((one) => (one.name === "cloud-1" ? { ...one, state: "unreachable", seen: "14:02" } : one.name === "vm-1" ? { ...one, state: "standby", runs: [], sessions: [] } : one));
    return all;
  };
  const player = mount(host, {
    world, still: Number(query.get("clock") ?? 10), speed: query.has("hold") ? 0 : 1, states: !query.has("plain"), status: !query.has("nostatus"), labels: query.has("all") ? "all" : query.has("name") ? query.getAll("name") : "few", angle: (query.get("angle") ?? undefined) as AngleName | undefined,
    focus: { ...(story ? { box: "abox-01", run: STORIES[story].id } : { box: query.get("box"), run: query.get("run") }), ...(query.has("part") ? { part: "gate" as const } : {}) },
  });
  Object.assign(window, { player });
}
