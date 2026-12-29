// The page's one enhancement, loaded as a module from the page's own origin: the brand's player over each still,
// from the still's own moment. Without it the page is whole. In "Autonomous run" the step that plays is marked in the
// list, and a press on a step takes the figure to it.
import { pauseButton } from "@brand/atlas/pause.ts";
import type { World } from "@brand/atlas/data.ts";
import { mount, type Player } from "@brand/atlas/player.ts";

import { clockOf, type FigureName, FIGURES, stepAt } from "../figures.ts";

const list = document.querySelector<HTMLElement>("[data-steps]");
const steps = [...(list?.children ?? [])];
let marked = -1;
function mark(step: number): void {
  if (step === marked) return;
  steps[marked]?.removeAttribute("aria-current");
  steps[step]?.setAttribute("aria-current", "step");
  marked = step;
}

/** The figure that plays the run the steps tell of. */
let run: { host: HTMLElement; player: Player } | null = null;
for (const host of document.querySelectorAll<HTMLElement>("[data-plays]")) {
  const name = host.dataset["plays"] as FigureName;
  const told = name === "how";
  const figure = FIGURES[name];
  // A session's drawing says the harness that the reader chose.
  const world = name !== "direct" && name !== "session" ? figure.world : (clock: number): World => {
    const now = figure.world(clock);
    const [harness = ""] = `${document.documentElement.dataset["harness"]}`.split("-");
    return { ...now, boxes: now.boxes.map((box) => ({ ...box, sessions: box.sessions.map((one) => ({ ...one, harness })) })) };
  };
  const player = mount(host, { ...figure, world, ...(told ? { onClock: (clock: number) => mark(stepAt(clock)) } : {}) });
  pauseButton(host, player);
  if (told) run = { host, player };
}

steps.forEach((step, n) => {
  // The step's number becomes its button, so a keyboard has one too; a press anywhere on the step does the same.
  const number = step.firstElementChild;
  if (!number || !list) return;
  const button = document.createElement("button");
  button.type = "button";
  button.className = number.className;
  button.textContent = number.textContent;
  button.setAttribute("aria-label", `${list.dataset["steps"]} ${n + 1}`);
  number.replaceWith(button);
  step.addEventListener("click", () => {
    run?.player.seek(clockOf(n));
    run?.host.scrollIntoView({ block: "nearest" });
  });
});
list?.classList.add("abox-steps-on");
