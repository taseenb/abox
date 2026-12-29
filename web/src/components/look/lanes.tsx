import type { LiveView, RunDetail } from "@api/types";
import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";

import { useBox } from "@/lib/box";
import { cn } from "@/lib/cn";
import { useExtensions } from "@/lib/config";
import { plural } from "@/lib/format";
import { lanesOf, MOST_LANES, workedOn, workedWords } from "@/lib/lanes";
import { useCalls, useKept } from "@/lib/live";
import { boxWords, liveWords } from "@/lib/live-words";
import { useMotion } from "@/lib/motion";
import { navigateTo } from "@/lib/router";
import type { LiveRun } from "@/lib/swarm";
import { NEUTRAL_WORDS, type Words } from "@/lib/words";

import type { AtlasPlayer, Figure, Replay } from "./atlas";
import { ReplayBar } from "./replay";

/** The box and its runs as the brand draws them. The page says in words what a figure shows, and has its links. */

export const runPath = (id: string): string => `/runs/${encodeURIComponent(id)}`;
const openRun = (id: string): void => navigateTo(runPath(id));

/** Whether the box has Memory: an installed extension provides it. */
function useMemoryInstalled(): boolean {
  const { data } = useExtensions();
  return data?.extensions.some((extension) => extension.installed !== undefined && extension.provides?.some((contract) => contract.startsWith("memory@"))) ?? false;
}

export type BoxView = "corner" | "above";
/** The height of a figure in px, from 512 px of width on, and under it, where it is drawn as for a phone. */
const boxSize = (view: BoxView, lanes: number): [number, number] => [(view === "corner" ? 400 : 300) + Math.max(lanes - 3, 0) * (view === "corner" ? 24 : 16), 520];
const RUN_SIZE: [number, number] = [360, 620];

/** The figure's place, of its full height from the first paint; the player's chunk comes after it. `figure`: null while what it needs is read; the one before it stays. */
function AtlasFigure({ figure, label, size, className, onPlayer }: { figure: Figure | null; label?: string | undefined; size: [number, number]; className?: string | undefined; onPlayer?: (player: AtlasPlayer | null) => void }) {
  const host = useRef<HTMLDivElement>(null);
  const player = useRef<AtlasPlayer | null>(null);
  const latest = useRef(figure);
  const start = useRef<((host: HTMLElement, figure: Figure) => AtlasPlayer) | null>(null);
  const show = useCallback(() => {
    if (latest.current === null || start.current === null || host.current === null) return;
    if (player.current !== null) return player.current.set(latest.current);
    player.current = start.current(host.current, latest.current);
    onPlayer?.(player.current);
  }, [onPlayer]);
  useEffect(() => {
    latest.current = figure;
    show();
  }, [figure, show]);
  useEffect(() => {
    let gone = false;
    if (typeof IntersectionObserver === "undefined") return;
    import("./atlas").then(
      ({ play }) => {
        if (gone) return;
        start.current = play;
        show();
      },
      // without the chunk the words beside the figure still say it all
      () => undefined,
    );
    return () => {
      gone = true;
      player.current?.destroy();
      player.current = null;
      onPlayer?.(null);
    };
  }, [onPlayer, show]);
  const [tall, small] = size;
  const named = label !== undefined ? { role: "img", "aria-label": label } : { "aria-hidden": true };
  return (
    <div className={cn("@container min-w-0", className)}>
      <div
        ref={host}
        {...named}
        data-figure={figure === null || figure.run !== null ? "run" : (figure.angle ?? "corner")}
        className="atlas bg-background h-(--atlas-small) @lg:h-(--atlas-tall)"
        style={{ "--atlas-tall": `${tall}px`, "--atlas-small": `${small}px` } as CSSProperties}
      />
    </div>
  );
}

interface LanesProps {
  runs: readonly LiveRun[];
  /** How many runs the box takes at once: the figure has the height for them, so the page stays as it is when a run comes. */
  slots: number | null;
  view: BoxView;
  /** What waits for its turn, the next one first. */
  queue?: LiveView["queue"];
  /** The requests that took a secret, and the person's sessions. */
  requests?: LiveView["requests"] | undefined;
  sessions?: LiveView["sessions"] | undefined;
  said?: LiveView["words"] | undefined;
  standby?: boolean;
  /** The run that is looked at near by, and what a press on a run does: it opens the run's page if nothing else is said. */
  near?: string | null;
  onRun?: (id: string) => void;
  /** The runs are invented. */
  example?: boolean;
  className?: string;
}

const NONE: LiveView["queue"] = [];

/** The box now: a lane for each run. */
export function Lanes({ runs, slots, view, queue = NONE, requests, sessions, said, standby = false, near = null, onRun = openRun, example = false, className }: LanesProps) {
  const { on: motion } = useMotion();
  const { name } = useBox();
  const memory = useMemoryInstalled();
  const calls = useCalls(near);
  const { runs: drawn, more } = useMemo(() => lanesOf(runs), [runs]);
  const shows = useMemo(() => ({ runs: drawn, queue, calls, ...(requests ? { requests } : {}), ...(sessions ? { sessions } : {}) }), [drawn, queue, calls, requests, sessions]);
  const box = name ?? "this box";
  const run = shows.runs.some((one) => one.run_id === near) ? near : null;
  const figure = useMemo((): Figure => ({ shows, box, standby, memory, run, angle: view === "above" ? "above" : undefined, example, motion, onRun }), [shows, box, standby, memory, run, view, example, motion, onRun]);
  return (
    <div className={className}>
      <AtlasFigure figure={figure} label={boxWords(runs, said)} size={boxSize(view, Math.min(Math.max(slots ?? 0, runs.length), MOST_LANES))} />
      {more > 0 ? <p className="px-3 pb-2 text-label text-muted-foreground">and {plural(more, "more run")}</p> : null}
    </div>
  );
}

/** One run: live while it is in flight, and after it as its record says that it ended, with a bar that plays it again. */
export function Lane({ detail, live, words = NEUTRAL_WORDS, className }: { detail: RunDetail; live?: LiveRun | undefined; words?: Words; className?: string }) {
  const { on: motion } = useMotion();
  const { name } = useBox();
  const memory = useMemoryInstalled();
  const { run_id: id, thread } = detail.run;
  const calls = useCalls(live === undefined ? null : id);
  const over = live === undefined ? detail : null;
  // agentd may still write the record of a run that just left the live answer: it is played once it says how the run ended
  const plays = over !== null && over.run.outcome !== "running";
  const kept = useKept(plays ? over : null);
  const shows = useMemo(() => {
    if (over === null) return { runs: live === undefined ? [] : [live], calls };
    // with the change's text its files have their sizes: the still waits for it, so that no size jumps
    return kept.diff === undefined ? null : { detail: over, diff: kept.diff, ...(kept.calls ? { calls: kept.calls } : {}) };
  }, [over, live, calls, kept.diff, kept.calls]);
  const [player, setPlayer] = useState<AtlasPlayer | null>(null);
  const [replay, setReplay] = useState<Replay | null>(null);
  const figure = useMemo((): Figure | null => shows && { shows, box: name ?? "this box", standby: false, memory, run: id, motion, onReplay: setReplay }, [shows, name, memory, id, motion]);
  return (
    <div className={className}>
      <AtlasFigure figure={figure} label={`${thread}: ${live !== undefined ? liveWords(live, words) : workedWords(workedOn(detail))}`} size={RUN_SIZE} onPlayer={setPlayer} />
      {plays ? <ReplayBar key={id} replay={kept.calls === undefined ? null : replay} player={player} aims={detail.trail.available} words={words} /> : null}
    </div>
  );
}

const DORMANT: Figure = { shows: { runs: [], calls: [] }, box: "box", standby: false, memory: false, run: null, silent: true, motion: false };
/** The box with nothing at work, still and without a word: where no box is known yet. */
export function Dormant({ className }: { className?: string }) {
  return <AtlasFigure figure={DORMANT} size={[260, 220]} className={className} />;
}
