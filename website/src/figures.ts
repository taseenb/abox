// The page's figures: which of the brand's (brand/atlas/figures.ts) it shows, and the steps of "Autonomous run" on the
// clock of the run beside them. The build draws the stills from here (stills.ts), the page lays them out
// (parts/figure.tsx) and the player plays them (enhance/figures.ts). Relative imports: Node reads it too.
import { WEBSITE } from "../../brand/atlas/figures.ts";
import { type Event, REST, tape } from "../../brand/atlas/index.ts";

/** The widths a still is drawn for: the column from 1200 px, the column from 768 px, and a phone's (styles.css). */
export type At = keyof (typeof WEBSITE)["hero"]["sizes"];

export const FIGURES = { hero: WEBSITE.hero, autonomous: WEBSITE.autonomous, direct: WEBSITE.direct, how: WEBSITE.how, session: WEBSITE.session, boxes: WEBSITE.boxes, control: WEBSITE.control };
export type FigureName = keyof typeof FIGURES;

/** The run that "Autonomous run" plays. */
const RUN = tape("feature");
const when = (is: (event: Event) => boolean): number => RUN.plays[RUN.record.events.findIndex(is)] ?? 0;
/**
 * The six steps in the order of the text (copy-sections.ts): from when each is the one that plays, and the moment that
 * tells it, where a press on it takes the figure.
 */
export const STEPS: readonly { from: number; tells: number }[] = [
  { from: 0, tells: 2.2 },
  { from: when(({ stage }) => stage === "triage_started"), tells: when(({ stage }) => stage === "look") + 0.5 },
  { from: when(({ stage }) => stage === "build_started"), tells: when(({ stage }) => stage === "file") + 1 },
  { from: when((event) => event.stage === "agent" && event.role === "reviewer"), tells: when(({ stage }) => stage === "review") - 0.6 },
  { from: when(({ stage }) => stage === "step"), tells: when((event) => event.stage === "step" && event.name === "scan" && event.state === "now") + 0.4 },
  { from: when(({ stage }) => stage === "delivery"), tells: when(({ stage }) => stage === "delivery") + 2.2 },
];
/** The step that plays at a moment of the figure's clock. */
export const stepAt = (clock: number): number => {
  const t = clock % (RUN.length + REST);
  return STEPS.findLastIndex((step) => step.from <= t);
};
export const clockOf = (step: number): number => STEPS[step]?.tells ?? 0;
