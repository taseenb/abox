// The page of all the boxes, which `abox web` on this computer serves itself (cli/internal/cmds/webcmd/all.go). It asks
// for what each box says, draws it, and goes to a box that is pressed. It reads, and changes nothing.
import "@brand/css/fonts.css";
import "@brand/css/tokens.css";
import "@brand/atlas/atlas.css";
import "./boxes.css";
import type { World } from "@brand/atlas/data.ts";
import { drawn } from "./drawn.ts";
import { type Answer, worldOf } from "./says.ts";

const [EVERY, IDLE] = [2_000, 15 * 60_000];
/** So many answers that do not come are the end of the command. */
const LOST = 3;

const tokenOf = (() => {
  // The tokens come in the fragment, which no server is sent. They stay in this tab, for the way back from a box.
  const given = new URLSearchParams(location.hash.slice(1));
  for (const key of ["read", "switch"]) if (given.has(key)) sessionStorage.setItem(key, given.get(key) as string);
  if (location.hash) history.replaceState(null, "", location.pathname);
  return (key: string): string => sessionStorage.getItem(key) ?? "";
})();

const host = document.querySelector("main") as HTMLElement;
const foot = document.querySelector("footer") as HTMLElement;
const [says, button] = [foot.querySelector("p") as HTMLElement, foot.querySelector("button") as HTMLElement];
function tell(text: string, on: (() => void) | null = null): void {
  foot.hidden = text === "";
  if (says.textContent !== text) says.textContent = text;
  button.hidden = on === null;
  button.onclick = on;
}

let world: World = { client: "", boxes: [] };
/** On the way to a box: the words about it stay, since the terminal may wait for a password. */
let leaving = false;
function open(what: string): void {
  const name = what.startsWith("box:") ? what.slice(4) : "";
  const box = world.boxes.find((one) => one.name === name);
  if (!box || box.state === "unreachable") return;
  tell(`Opening ${name}. If its sudo needs a password, the terminal where abox web runs asks for it.`);
  leaving = true;
  location.assign(`/switch/${tokenOf("switch")}/${name}`);
}

const calm = matchMedia("(prefers-reduced-motion: reduce)");
const drawing = drawn(host, open, () => calm.matches);
calm.addEventListener("change", () => world.boxes.length && drawing.show(world));

let [last, failed, used, timer] = ["", 0, Date.now(), 0];
const again = (after: number): void => {
  clearTimeout(timer);
  timer = window.setTimeout(() => void ask(), after);
};
async function ask(): Promise<void> {
  if (document.hidden) return;
  if (Date.now() - used > IDLE) {
    drawing.hold();
    tell("Nobody used this page for 15 minutes, so it has stopped asking the boxes.", go);
    return;
  }
  let got: Answer;
  try {
    const answer = await fetch("/all/state", { headers: { "X-Abox-Token": tokenOf("read") }, cache: "no-store", credentials: "omit", redirect: "error" });
    if (!answer.ok) throw new Error(String(answer.status));
    got = (await answer.json()) as Answer;
  } catch {
    if (++failed >= LOST) {
      drawing.hold();
      tell("abox web has ended on this computer, so this is how the boxes were. Run abox web again for a new page.");
      return;
    }
    return again(EVERY);
  }
  // The time of an answer is no news, but for how long a session is open: that is in minutes.
  const text = JSON.stringify([got.boxes, got.boxes.some(({ says }) => says?.sessions.length) && got.now.slice(0, 16)]);
  const news = text !== last;
  [last, failed] = [text, 0];
  if (!leaving) tell("");
  again(EVERY);
  if (news) drawing.show((world = worldOf(got)));
}
function go(): void {
  [used, last, leaving] = [Date.now(), "", false];
  tell("");
  again(0);
}

for (const kind of ["pointerdown", "pointermove", "keydown", "wheel"]) addEventListener(kind, () => (used = Date.now()), { passive: true });
document.addEventListener("visibilitychange", () => !document.hidden && failed < LOST && again(0));
// Back from a box, the page may be as it was left, with its words about the way there.
addEventListener("pageshow", ({ persisted }) => persisted && go());
void ask();
