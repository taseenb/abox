import { Pause, Play } from "lucide-react";
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";

import { AgentSquare } from "@/components/look/marks";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { formatDuration } from "@/lib/format";
import { useMotion } from "@/lib/motion";
import { clockWords, partWords, told } from "@/lib/replay";
import { roleColour, roleOf } from "@/lib/run-timeline";
import type { Words } from "@/lib/words";

import type { AtlasPlayer, Replay } from "./atlas";

/** The colours of who has the run: an agent's own; agentd's and a wait's are greys. */
const colourOf = (who: Replay["parts"][number]["who"]): string | undefined => (who === "agentd" ? "var(--foreground)" : who === "waits" ? "var(--muted-foreground)" : who === "none" ? undefined : roleColour(roleOf(who)));

const squareOf = (role: string) => (roleOf(role) === "other" ? "spare1" : (role as "triage"));

interface ReplayBarProps {
  /** Null while the record is read. */
  replay: Replay | null;
  player: AtlasPlayer | null;
  /** The box still has the run's tool calls, so the replay shows which files its agents were on. */
  aims: boolean;
  words: Words;
}

/** The bar under a run that is over. The figure is a still of its end until Play, the bar or an event is pressed. */
export function ReplayBar({ replay, player, aims, words }: ReplayBarProps) {
  const { reduced } = useMotion();
  const track = useRef<HTMLDivElement>(null);
  const [playing, setPlaying] = useState(false);
  /** The place, as often as its words change; the bar's line follows each picture without a render. */
  const [now, setNow] = useState<{ at: number; seconds: number } | null>(null);
  const events = useMemo(() => told(replay?.events ?? [], words), [replay, words]);

  useEffect(() => {
    const length = replay?.length ?? 0;
    const line = (at: number) => track.current?.style.setProperty("--at", `${length > 0 ? (100 * at) / length : 100}%`);
    const shown = (at: number, seconds: number) => `${Math.floor(seconds)} ${events.findLastIndex((one) => one.at <= at)}`;
    let last = "";
    line(length);
    player?.listen((at, seconds) => {
      line(at);
      if (at >= length) setPlaying(false);
      if (shown(at, seconds) === last) return;
      last = shown(at, seconds);
      setNow({ at, seconds });
    });
    return () => {
      player?.listen(null);
      setNow(null);
      setPlaying(false);
    };
  }, [replay, events, player]);

  const place = now ?? { at: replay?.length ?? 0, seconds: replay?.seconds ?? 0 };
  const current = events.findLastIndex((one) => one.at <= place.at);
  const seek = (at: number) => {
    setPlaying(false);
    player?.seek(at);
  };
  const toggle = () => {
    setPlaying(!playing);
    player?.run(!playing);
  };
  const drag = (event: PointerEvent<HTMLDivElement>) => {
    const { left, width } = event.currentTarget.getBoundingClientRect();
    seek(((event.clientX - left) / Math.max(width, 1)) * (replay?.length ?? 0));
  };
  const onKey = (event: KeyboardEvent) => {
    if (replay === null) return;
    const to = { ArrowLeft: place.at - 1, ArrowRight: place.at + 1, Home: 0, End: replay.length }[event.key];
    if (to === undefined) return;
    event.preventDefault();
    seek(to);
  };
  const total = replay?.seconds ?? 0;
  const clock = `${clockWords(place.seconds)} of ${clockWords(total)}`;
  return (
    <div className="space-y-2 border-t px-3 py-2.5">
      <div className="flex min-w-0 items-center gap-3">
        {reduced ? null : (
          <Button variant="outline" size="xs" className="w-20" disabled={replay === null} onClick={toggle}>
            {playing ? <Pause aria-hidden="true" /> : <Play aria-hidden="true" />} {playing ? "Pause" : "Play"}
          </Button>
        )}
        <div
          ref={track}
          role="slider"
          tabIndex={replay === null ? -1 : 0}
          aria-label="The moment of the run"
          aria-disabled={replay === null}
          aria-valuemin={0}
          aria-valuemax={Math.round(total)}
          aria-valuenow={Math.round(place.seconds)}
          aria-valuetext={`${clock}: ${events[current]?.text ?? "the task comes in"}`}
          className={cn("relative flex h-6 min-w-0 flex-1 touch-none items-center gap-px", replay !== null && "cursor-pointer")}
          onKeyDown={onKey}
          onPointerDown={(event) => {
            if (replay === null) return;
            event.currentTarget.setPointerCapture(event.pointerId);
            drag(event);
          }}
          onPointerMove={(event) => {
            if (event.currentTarget.hasPointerCapture(event.pointerId)) drag(event);
          }}
        >
          {replay === null ? <span className="h-2 flex-1 rounded-xs bg-line" /> : replay.parts.map(({ who, from, to, seconds }, n) => (
            <span
              key={n}
              data-who={who}
              title={`${partWords(who)}, ${formatDuration(seconds)}`}
              className={cn("h-2 min-w-px rounded-xs", who === "none" && "bg-line", (who === "agentd" || who === "waits") && "opacity-55")}
              style={{ flex: `${to - from} 0 0`, background: colourOf(who) }}
            />
          ))}
          {replay === null ? null : <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 w-0.5 -translate-x-1/2 bg-foreground" style={{ left: "var(--at, 100%)" }} />}
        </div>
        <output className="shrink-0 text-right text-meta text-muted-foreground tabular-nums">{clock}</output>
      </div>
      {aims ? null : <p className="text-label text-muted-foreground">The trail of this run is gone, so its replay does not show which files the agents were on.</p>}
      <details className="group min-w-0">
        <summary className="cursor-pointer text-meta text-muted-foreground hover:text-foreground">What happened</summary>
        <ol aria-label="The events of the run" className="mt-2 max-h-72 overflow-y-auto">
          {events.map(({ at, seconds, text, role }, n) => (
            <li key={n}>
              <button
                type="button"
                aria-current={n === current ? "step" : undefined}
                onClick={() => seek(at)}
                className={cn("flex w-full min-w-0 items-center gap-3 rounded-sm px-2 py-1 text-left text-meta hover:bg-raised", n === current ? "bg-raised text-foreground" : "text-muted-foreground")}
              >
                <span className="w-14 shrink-0 text-right font-mono tabular-nums">{clockWords(seconds)}</span>
                {role === undefined ? <span className="size-2.5 shrink-0" /> : <AgentSquare role={squareOf(role)} />}
                <span className="min-w-0 truncate" title={text}>
                  {text}
                </span>
              </button>
            </li>
          ))}
        </ol>
      </details>
    </div>
  );
}
