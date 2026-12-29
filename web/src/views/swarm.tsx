import { useQuery } from "@tanstack/react-query";
import { ArrowLeft } from "lucide-react";
import { useEffect, useState } from "react";

import { HEADER_HEALTH_MS } from "@/components/controls/standby-switch";
import { type BoxView, Lanes, runPath } from "@/components/look/lanes";
import { RunAgentsList } from "@/components/look/run-agents";
import { Loading, LoadFailed, StaleNotice } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Page, Surface, ViewTabs } from "@/components/ui/layout";
import { api } from "@/lib/api";
import { plural } from "@/lib/format";
import { KIND_ICONS } from "@/lib/icons";
import { useLive } from "@/lib/live";
import { flightWords } from "@/lib/live-words";
import { orderRuns } from "@/lib/swarm";
import { Link } from "@/lib/router";
import { useTitle } from "@/lib/title";
import { wordsIn } from "@/lib/words";

const VIEWS = [
  { id: "corner", label: "From the corner" },
  { id: "above", label: "From above" },
] as const;

/** The view a person chose, kept in this browser for the next visit. */
const VIEW_KEY = "abox-web-swarm-view";
function readView(): BoxView {
  try {
    return window.localStorage.getItem(VIEW_KEY) === "above" ? "above" : "corner";
  } catch {
    return "corner";
  }
}
function keepView(view: BoxView): void {
  try {
    window.localStorage.setItem(VIEW_KEY, view);
  } catch {
    // no storage: the choice lasts until the page reloads
  }
}

export function SwarmPage() {
  useTitle("Swarm");
  const live = useLive();
  const health = useQuery({ queryKey: ["health"], queryFn: api.health, refetchInterval: HEADER_HEALTH_MS });
  const [view, setView] = useState<BoxView>(readView);
  const [asked, setAsked] = useState<string | null>(null);
  const runs = live.data?.runs;
  const near = runs?.find((run) => run.run_id === asked) ?? null;
  useEffect(() => {
    if (near === null) return;
    const back = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) setAsked(null);
    };
    window.addEventListener("keydown", back);
    return () => window.removeEventListener("keydown", back);
  }, [near]);
  const agents = runs?.reduce((sum, run) => sum + run.agents.length + run.agents_more, 0) ?? 0;
  const working = runs?.reduce((sum, run) => sum + run.agents.filter((agent) => agent.state === "active").length, 0) ?? 0;
  return (
    <Page
      icon={KIND_ICONS.swarm}
      title="Swarm"
      description="The runs in flight and their agents, live. See which agents are working, which are waiting, and what each run has cost so far."
      actions={
        runs !== undefined ? (
          <p className="text-meta text-muted-foreground tabular-nums">
            {flightWords(runs) || "0 runs in flight"} · {plural(agents, "agent")}, {working} at work
          </p>
        ) : undefined
      }
    >
      {live.data === undefined || runs === undefined ? (
        live.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not read what the box is doing" error={live.error} />
        )
      ) : (
        <>
          {live.isError ? <StaleNotice error={live.error} /> : null}
          <Surface className="@container overflow-hidden">
            {near !== null ? (
              <div className="flex items-center justify-between gap-3 px-3 py-2">
                <Button variant="ghost" size="sm" onClick={() => setAsked(null)}>
                  <ArrowLeft aria-hidden="true" />
                  All runs
                </Button>
                <Link to={runPath(near.run_id)} className="text-meta underline underline-offset-4">
                  Open the run
                </Link>
              </div>
            ) : (
              // a narrow figure is always drawn as for a phone (brand/atlas/player.ts)
              <ViewTabs
                label="How the box is drawn"
                tabs={VIEWS}
                current={view}
                onSelect={(next) => {
                  setView(next);
                  keepView(next);
                }}
                className="hidden px-3 @lg:flex"
              />
            )}
            <Lanes runs={runs} slots={live.data.slots} queue={live.data.queue} requests={live.data.requests} sessions={live.data.sessions} view={view} said={live.data.words} standby={health.data?.paused ?? false} near={near?.run_id ?? null} onRun={setAsked} />
          </Surface>
          {runs.length === 0 ? <p className="text-meta text-muted-foreground">No run is in flight. The agents are waiting.</p> : null}
          {orderRuns(runs).map((run) => (
            <RunAgentsList key={run.run_id} run={run} words={wordsIn(live.data?.words, run.source)} />
          ))}
        </>
      )}
    </Page>
  );
}
