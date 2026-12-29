import { AgentSquare } from "@/components/look/marks";
import { runPath } from "@/components/look/lanes";
import { Section } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { StatusDot } from "@/components/ui/status";
import { formatUsd, plural } from "@/lib/format";
import { liveWords, titleOf } from "@/lib/live-words";
import { Link } from "@/lib/router";
import { agentsOf, type LiveRun } from "@/lib/swarm";
import type { Tone } from "@/lib/tones";
import { NEUTRAL_WORDS, type Words } from "@/lib/words";

/** The runs in flight in words, beside the figure that draws them: its links for the keyboard, and what it leaves out. */

const RunLink = ({ run }: { run: LiveRun }) => (
  <Link to={runPath(run.run_id)} className="font-mono text-meta font-medium hover:underline">
    {titleOf(run)}
  </Link>
);

/** A row for each run: its link, what it does (or why it waits) and its cost. */
export function RunRows({ runs, wordsOf }: { runs: readonly LiveRun[]; wordsOf: (run: LiveRun) => Words }) {
  return (
    <List label="Runs in flight" bordered={false} className="border-t">
      {runs.map((run) => (
        <Row key={run.run_id} title={<RunLink run={run} />} meta={liveWords(run, wordsOf(run))} value={formatUsd(run.cost_usd)} />
      ))}
    </List>
  );
}

const STATES: Record<string, { words: string; tone: Tone }> = {
  active: { words: "at work", tone: "running" },
  idle: { words: "between turns", tone: "neutral" },
  done: { words: "done", tone: "ok" },
};

/** One run's agents: who started them, their models, what they do and what they cost. */
export function RunAgentsList({ run, words = NEUTRAL_WORDS, link = true }: { run: LiveRun; words?: Words; link?: boolean }) {
  const working = run.agents.filter((agent) => agent.state === "active").length;
  const summary = [
    ...(run.slot !== null ? [`slot ${run.slot}`] : []),
    `${plural(run.agents.length + run.agents_more, "agent")}${working > 0 ? `, ${working} at work` : ""}`,
    formatUsd(run.cost_usd),
  ];
  return (
    <Section
      title={link ? <RunLink run={run} /> : titleOf(run)}
      description={liveWords(run, words)}
      actions={<p className="text-meta text-muted-foreground tabular-nums">{summary.join(" · ")}</p>}
    >
      {run.agents.length === 0 ? (
        <p className="text-meta text-muted-foreground">{run.phase === "waiting" ? "No agent works on it while it waits." : "No agent has started yet."}</p>
      ) : (
        <List label={`The agents of ${run.thread}`}>
          {agentsOf(run.agents).map(({ agent, role, name, parent }) => {
            const state = STATES[agent.state] ?? { words: agent.state, tone: "neutral" as const };
            return (
              <Row
                key={agent.session}
                lead={role === "other" ? <span className="size-2.5" /> : <AgentSquare role={role} dim={agent.state === "done"} />}
                title={name}
                meta={[agent.model ?? "no model yet", ...(parent !== null ? [`started by the ${parent}`] : [])].join(" · ")}
                status={<StatusDot tone={state.tone}>{state.words}</StatusDot>}
                value={formatUsd(agent.cost_usd)}
              />
            );
          })}
        </List>
      )}
      {run.agents_more > 0 ? <p className="text-label text-muted-foreground">and {plural(run.agents_more, "more agent")} the box does not list</p> : null}
    </Section>
  );
}
