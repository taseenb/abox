import type { RunDetail } from "@api/types";
import type { ReactNode } from "react";

import { AgentSquare } from "@/components/look/marks";
import { Section } from "@/components/ui/layout";
import { cn } from "@/lib/cn";
import { absoluteTime, formatDuration } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { useNow } from "@/lib/live";
import { place, roleColour, stepName, ticks, timelineOf, type Lane, type TimedStep } from "@/lib/run-timeline";
import { NEUTRAL_WORDS, type Words } from "@/lib/words";

const STEP_TONE: Record<string, string> = { ok: "bg-foreground/55", failed: "bg-destructive", skipped: "bg-edge" };

const seconds = (from: number | null, to: number | null): number | null => (from === null || to === null ? null : Math.max(0, (to - from) / 1000));

function laneLabel(lane: Lane): string {
  const span = seconds(lane.start, lane.end);
  if (lane.start === null) return `${lane.name}: no span recorded`;
  const end = lane.open ? "still at work, or its end was not recorded" : `until ${absoluteTime(lane.end)}`;
  return `${lane.name}: ${formatDuration(span)}, from ${absoluteTime(lane.start)}, ${end}`;
}

/** A line of the drawing: its label in a column as wide in every line (11 rem, 14 from sm), then its track. */
function Line({ label, children, className, hidden = false }: { label: ReactNode; children: ReactNode; className?: string; hidden?: boolean }) {
  return (
    <div aria-hidden={hidden ? "true" : undefined} className={cn("flex min-w-0 items-center gap-3", className)}>
      <div className="flex w-44 min-w-0 shrink-0 items-center gap-2 sm:w-56">{label}</div>
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  );
}

function Track({ children, className }: { children?: ReactNode; className?: string }) {
  return (
    <div className={cn("relative h-5 min-w-0", className)}>
      <div aria-hidden="true" className="absolute inset-x-0 top-1/2 h-px bg-line" />
      {children}
    </div>
  );
}

function StepBar({ step, model, words }: { step: TimedStep; model: { start: number; end: number }; words: Words }) {
  const name = stepName(step.step, words);
  const outcome = step.outcome ?? "running";
  const label = `${name}: ${outcome}${step.ms !== null ? `, ${formatDuration(step.ms / 1000)}` : ""}`;
  // a shortcut's skipped step has an end and no start: a mark at its end
  const from = step.start ?? step.end;
  if (from === null) return null;
  const { left, width } = place(model, from, step.end ?? model.end);
  return (
    <span
      role="img"
      aria-label={label}
      title={label}
      data-outcome={outcome}
      className={cn("absolute top-1/2 h-2.5 -translate-y-1/2 rounded-xs", STEP_TONE[outcome] ?? "bg-info", step.start === null && "w-1.5")}
      style={{ left: `${left}%`, ...(step.start === null ? {} : { width: `${width}%` }) }}
    />
  );
}

export function RunTimeline({ detail, onSession, words = NEUTRAL_WORDS }: { detail: RunDetail; onSession?: ((session: string) => void) | undefined; words?: Words }) {
  const running = detail.run.outcome === "running";
  const now = useNow(running ? 5000 : 3_600_000);
  const model = timelineOf(detail, now, words);
  const total = seconds(model.start, model.end);
  const lanes = model.spans ? model.lanes : [];
  return (
    <Section
      icon={KIND_ICONS.time}
      title="Timeline"
      actions={
        <p className="text-meta text-muted-foreground tabular-nums">
          {model.lanes.length} {model.lanes.length === 1 ? "agent session" : "agent sessions"} · {formatDuration(total)}
          {running ? " so far" : ""}
        </p>
      }
      boxed
    >
      <div className="space-y-3">
        {!model.spans ? (
          <p className="text-body text-muted-foreground">
            {model.lanes.length === 0
              ? running
                ? "The ledger records the agents' sessions when the run ends. The lane above shows the agents at work."
                : "The ledger lists no agent's session for this run."
              : "This run's ledger has no session spans because the run is older than abox 0.8.3. Only its moments are shown."}
          </p>
        ) : null}
        <ol aria-label="Timeline lanes" className="space-y-2">
          {lanes.map((lane) => {
            const span = lane.start !== null && lane.end !== null ? place(model, lane.start, lane.end) : null;
            return (
              <li key={lane.session.id}>
                <Line
                  label={
                    <div className="flex min-w-0 items-center gap-2" style={{ paddingLeft: `${Math.min(lane.depth, 3) * 14}px` }}>
                      <AgentSquare role={lane.role === "other" ? "spare1" : lane.role} />
                      {onSession !== undefined ? (
                        <button type="button" onClick={() => onSession(lane.session.id)} className="max-w-40 shrink-0 truncate text-left text-meta font-medium hover:underline" title={`Show ${lane.name}'s records in the trail`}>
                          {lane.name}
                        </button>
                      ) : (
                        <span className="max-w-40 shrink-0 truncate text-meta font-medium">{lane.name}</span>
                      )}
                      <span className="hidden min-w-0 truncate font-mono text-label text-muted-foreground md:inline">
                        {lane.session.model ?? ""}
                        {lane.session.variant !== null ? ` · ${lane.session.variant}` : ""}
                      </span>
                    </div>
                  }
                >
                  <Track>
                    {span !== null ? (
                      <span
                        role="img"
                        aria-label={laneLabel(lane)}
                        title={laneLabel(lane)}
                        data-open={lane.open ? "" : undefined}
                        className="absolute top-1/2 h-2.5 -translate-y-1/2 rounded-xs"
                        style={{
                          left: `${span.left}%`,
                          width: `${span.width}%`,
                          background: lane.open ? `linear-gradient(to right, ${roleColour(lane.role)} 70%, transparent)` : roleColour(lane.role),
                        }}
                      />
                    ) : (
                      <span className="absolute inset-y-0 left-0 text-label text-muted-foreground">no span recorded</span>
                    )}
                  </Track>
                </Line>
              </li>
            );
          })}
          {model.steps.length > 0 ? (
            <li>
              <Line label={<span className="text-meta text-muted-foreground">Delivery steps</span>}>
                <Track>
                  {model.steps.map((step, i) => (
                    <StepBar key={`${step.step}-${i}`} step={step} model={model} words={words} />
                  ))}
                </Track>
              </Line>
            </li>
          ) : null}
          <li>
            <Line label={<span className="text-meta text-muted-foreground">Moments</span>}>
              <Track>
                {model.marks.map((mark, i) => {
                  const label = `${mark.name} at ${absoluteTime(mark.ts)}`;
                  return (
                    <span
                      key={`${mark.stage}-${i}`}
                      role="img"
                      aria-label={label}
                      title={label}
                      className="absolute top-1/2 h-3 w-px -translate-y-1/2 bg-foreground/70"
                      style={{ left: `${place(model, mark.at, mark.at).left}%` }}
                    />
                  );
                })}
              </Track>
            </Line>
          </li>
        </ol>
        <Line label={<span className="text-label text-muted-foreground">{absoluteTime(model.start)}</span>} className="items-start" hidden>
          <div className="relative h-4 text-label text-muted-foreground tabular-nums">
            {ticks(model).map((tick) => (
              <span
                key={tick.at}
                className={cn("absolute top-0 whitespace-nowrap", tick.at === 0 ? "" : tick.at === 100 ? "-translate-x-full" : "hidden -translate-x-1/2 sm:block")}
                style={{ left: `${tick.at}%` }}
              >
                {formatDuration(tick.seconds)}
              </span>
            ))}
          </div>
        </Line>
      </div>
    </Section>
  );
}
