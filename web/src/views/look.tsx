import type { LiveAgent } from "@api/types";
import { Pencil, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";

import { Badge } from "@brand/parts/badge";

import { Cell, DarkLane } from "@/components/look/cells";
import { Dormant, Lanes } from "@/components/look/lanes";
import { RunAgentsList } from "@/components/look/run-agents";
import { Wave } from "@/components/look/wave";
import { AgentSquare } from "@/components/look/marks";
import { Button } from "@/components/ui/button";
import { EmptyState, IconButton, Kbd, Skeleton, Switch } from "@/components/ui/controls";
import { Textarea } from "@/components/ui/fields";
import { PageHeader, Section, ViewTabs } from "@/components/ui/layout";
import { Description, DescriptionList, List, Row } from "@/components/ui/list";
import { Menu } from "@/components/ui/overlay";
import { StatusBadge, StatusDot } from "@/components/ui/status";
import { AGENT_ROLES, MOTION, PALETTE, type AgentRole } from "@/look/tokens";
import { cn } from "@/lib/cn";
import { KIND_ICONS, type Kind } from "@/lib/icons";
import { roleName } from "@/lib/roles";
import { TONE_NAMES } from "@/lib/tones";
import type { LiveRun } from "@/lib/swarm";
import { useTitle } from "@/lib/title";

/** Generated from cli/internal/look/tokens.json, which the CLI reads too. */

const NEUTRALS = ["bg", "surface", "raised", "line", "edge", "muted", "ink"] as const;
const SIGNALS = ["focus", "ok", "warn", "error"] as const;
const ROLE_NAMES: Record<AgentRole, string> = {
  triage: roleName("triage"),
  lead: roleName("lead"),
  builder: roleName("builder"),
  reviewer: roleName("reviewer"),
  spare1: "spare 1",
  spare2: "spare 2",
  spare3: "spare 3",
  spare4: "spare 4",
};

const demoAgent = (session: string, agent: string, parent: string | null, minute: number, state: LiveAgent["state"]): LiveAgent => ({
  session,
  agent,
  parent,
  model: "deepseek/flash",
  state,
  started_at: `2026-11-10T10:${String(minute).padStart(2, "0")}:00Z`,
  cost_usd: 0.04,
});

const DEMO: LiveRun = {
  run_id: "demo-swarm",
  source: "events",
  thread: "acme/api#57",
  repo: "acme/api",
  title: "Limit the sign-in attempts",
  thread_url: null,
  type: "feature",
  phase: "building",
  change: null,
  started_at: "2026-11-10T10:00:00Z",
  last_activity_at: "2026-11-10T10:06:00Z",
  cost_usd: 0.31,
  step: null,
  review_rounds: 0,
  waiting: null,
  slot: 1,
  agents: [
    demoAgent("t", "triage", null, 0, "done"),
    demoAgent("l", "lead", null, 2, "active"),
    demoAgent("b1", "builder", "l", 3, "done"),
    demoAgent("b2", "builder", "l", 5, "active"),
    demoAgent("b3", "builder", "l", 6, "active"),
    demoAgent("r", "reviewer", "l", 8, "idle"),
  ],
  agents_more: 0,
};

/** One run of each kind a lane tells apart: several builders, a triage, a review, agentd at the wall, and a wait. */
export const DEMO_RUNS: LiveRun[] = [
  { ...DEMO, run_id: "demo-1", thread: "acme/web#128", title: "Remember the last filter", type: null, phase: "triaging", slot: 0, cost_usd: 0.02, agents: [demoAgent("t", "triage", null, 0, "active")] },
  DEMO,
  { ...DEMO, run_id: "demo-3", thread: "acme/docs#7", title: "Explain the import command", type: "docs", slot: 2, review_rounds: 2, agents: [demoAgent("l", "lead", null, 2, "idle"), demoAgent("r", "reviewer", "l", 8, "active")] },
  { ...DEMO, run_id: "demo-4", thread: "acme/cli#9", title: "Wrong exit code on a timeout", type: "bug", slot: 3, phase: "delivering", step: "verifying", agents: [] },
  { ...DEMO, run_id: "demo-5", thread: "acme/api#58", title: "Split the orders module", type: "refactor", phase: "waiting", slot: null, waiting: "run 1 is changing `src/api`", agents: [] },
];

function Swatch({ name, hex, token }: { name: string; hex: string; token: string }) {
  return (
    <li className="min-w-0 space-y-1">
      <span aria-hidden="true" className="block h-12 rounded-lg border" style={{ backgroundColor: `var(${token})` }} />
      <span className="block truncate text-label font-medium">{name}</span>
      <span className="block font-mono text-label text-muted-foreground">{hex}</span>
    </li>
  );
}

const Label = ({ children }: { children: string }) => <h3 className="text-meta text-muted-foreground">{children}</h3>;

/** The kit: every primitive once, so a change to one is seen in both themes. */
function Kit() {
  const [on, setOn] = useState(true);
  const [view, setView] = useState<"yours" | "deployed">("yours");
  return (
    <div className="space-y-6">
      <div className="space-y-2">
        <Label>Type</Label>
        <p className="text-page font-semibold tracking-tight">Page 24</p>
        <p className="text-heading font-semibold">Heading 20</p>
        <p className="text-title font-semibold">Section title 16</p>
        <p className="text-body">Body 14: Geist, figures in tabular form.</p>
        <p className="text-meta text-muted-foreground">Meta 13: what a row says under its title.</p>
        <p className="text-label text-muted-foreground">Label 12: a field&apos;s label, a footer note.</p>
        <p className="font-mono text-label">acme/web#128 · $0.42 · 12.4k tokens</p>
      </div>

      <div className="space-y-2">
        <Label>Controls: 36, 32 and 28 px</Label>
        <div className="flex flex-wrap items-center gap-2">
          <Button>Primary</Button>
          <Button variant="outline">Outline</Button>
          <Button size="sm" variant="ghost">
            Ghost
          </Button>
          <Button size="xs" variant="danger">
            Stop
          </Button>
          <IconButton icon={RefreshCw} label="Refresh" />
          <Switch checked={on} onChange={setOn} label="Motion" />
          <Kbd>Ctrl</Kbd>
          <Kbd>Enter</Kbd>
        </div>
      </div>

      <div className="space-y-2">
        <Label>In-page tabs</Label>
        <ViewTabs label="Copy" tabs={[{ id: "yours", label: "Yours" }, { id: "deployed", label: "Deployed" }]} current={view} onSelect={setView} />
      </div>

      <div className="space-y-2">
        <Label>States</Label>
        <div className="flex flex-wrap gap-2">
          {TONE_NAMES.map((tone) => (
            <StatusBadge key={tone} tone={tone}>
              {tone}
            </StatusBadge>
          ))}
        </div>
        <div className="flex flex-wrap gap-4">
          {TONE_NAMES.map((tone) => (
            <StatusDot key={tone} tone={tone}>
              {tone}
            </StatusDot>
          ))}
        </div>
      </div>

      <Section
        icon={KIND_ICONS.repository}
        title="A section"
        description="A header with an icon, a title, a line of description and its actions; then one bordered list."
        actions={<Button size="sm" variant="outline">Add</Button>}
        footer="A footer note says where a change goes."
      >
        <List label="Repositories (sample)">
          <Row
            icon={KIND_ICONS.repository}
            title="acme/web"
            meta="tests: npm test · 2 runs today"
            status={<StatusBadge tone="ok">watched</StatusBadge>}
            value="$1.20"
            actions={<Menu label="More for acme/web" items={[{ label: "Edit", icon: Pencil, onSelect: () => undefined }, { label: "Remove", icon: Trash2, danger: true, onSelect: () => undefined }]} />}
          />
          <Row
            icon={KIND_ICONS.repository}
            title="acme/a-repository-with-a-long-name"
            meta="no test command"
            status={<StatusBadge tone="warn">no tests</StatusBadge>}
            value="$0.00"
            actions={<Menu label="More for acme/a-repository-with-a-long-name" items={[{ label: "Edit", icon: Pencil, onSelect: () => undefined }]} />}
          />
        </List>
      </Section>

      <DescriptionList label="A description list (sample)">
        <Description label="State">
          <StatusBadge tone="paused">paused</StatusBadge>
        </Description>
        <Description label="Heartbeat">12 s ago</Description>
        <Description label="A longer label">its value, aligned with the others</Description>
      </DescriptionList>

      <div className="grid gap-4 sm:grid-cols-2">
        <Textarea aria-label="A text area (sample)" defaultValue={"Several lines,\nthe same edge as a field."} mono />
        <div className="space-y-2">
          <Skeleton className="h-4 w-3/4" />
          <Skeleton className="h-4 w-1/2" />
          <Skeleton className="h-9 w-full" />
        </div>
      </div>

      <EmptyState icon={KIND_ICONS.runs} title="No run yet" action={<Button size="sm">Add a repository</Button>}>
        Mention the bot on an issue of a watched repository.
      </EmptyState>

      <div className="space-y-2">
        <Label>Icons: one per kind</Label>
        <ul className="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-4">
          {(Object.keys(KIND_ICONS) as Kind[]).map((kind) => {
            const Icon = KIND_ICONS[kind];
            return (
              <li key={kind} className="flex items-center gap-2 text-meta">
                <Icon aria-hidden="true" className="size-4 text-muted-foreground" />
                {kind}
              </li>
            );
          })}
        </ul>
      </div>
    </div>
  );
}

function ThemePanel({ theme }: { theme: "light" | "dark" }) {
  const palette = PALETTE[theme];
  return (
    <section aria-labelledby={`look-${theme}`} className={cn(theme, "min-w-0 space-y-8 rounded-xl border bg-background p-4 text-foreground md:p-6")}>
      <div className="flex items-center justify-between gap-3">
        <h2 id={`look-${theme}`} className="text-title font-semibold">
          {theme === "light" ? "Light" : "Dark"}
        </h2>
        <Badge className="size-5" label="abox" />
      </div>

      <div className="space-y-3">
        <Label>Neutrals</Label>
        <ul className="grid grid-cols-4 gap-3 sm:grid-cols-7">
          {NEUTRALS.map((key) => (
            <Swatch key={key} name={key} hex={palette[key]} token={`--look-${key}`} />
          ))}
        </ul>
      </div>

      <div className="space-y-3">
        <Label>Focus and states</Label>
        <ul className="grid grid-cols-4 gap-3 sm:grid-cols-7">
          {SIGNALS.map((key) => (
            <Swatch key={key} name={key} hex={palette[key]} token={`--look-${key}`} />
          ))}
        </ul>
      </div>

      <div className="space-y-3">
        <Label>Agents</Label>
        <ul className="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-4">
          {AGENT_ROLES.map((role, i) => (
            <li key={role} className="flex min-w-0 items-center gap-2">
              <AgentSquare role={role} active={i < 4} className="size-3.5" />
              <span className="truncate text-meta">{ROLE_NAMES[role]}</span>
              <span className="ml-auto font-mono text-label text-muted-foreground">{palette[`agent-${role}`]}</span>
            </li>
          ))}
        </ul>
      </div>

      <div className="space-y-3">
        <Label>The box now, from the corner and from above</Label>
        <div className="kit-bordered overflow-hidden">
          <Lanes runs={DEMO_RUNS} slots={6} view="corner" example />
        </div>
        <div className="kit-bordered overflow-hidden">
          <Lanes runs={DEMO_RUNS} slots={6} view="above" example />
        </div>
      </div>

      <div className="space-y-3">
        <Label>A run&apos;s agents</Label>
        <RunAgentsList run={DEMO} link={false} />
      </div>

      <div className="space-y-3">
        <Label>The dormant box</Label>
        <Dormant />
      </div>

      <div className="space-y-3">
        <Label>The loader, 16, 24 and 40 px, and a dark lane</Label>
        <div className="flex flex-wrap items-center gap-6">
          <Cell size={16} />
          <Cell size={24} />
          <Cell size={40} />
          <DarkLane />
        </div>
      </div>

      <div className="space-y-3">
        <Label>Wave: a line from a seed (64 by 16, live), and values as steps</Label>
        <div className="flex items-center gap-6">
          <Wave width={64} height={16} live />
          <Wave width={160} height={24} values={[3, 5, 4, 8, 6, 9, 7, 12]} />
        </div>
      </div>

      <Kit />
    </section>
  );
}

export function LookPage() {
  useTitle("Look");
  return (
    <div className="space-y-8">
      <PageHeader
        icon={KIND_ICONS.box}
        title="Look"
        description={
          <>
            The tokens and kit of abox in both themes. They include the neutrals and signals, a colour for each agent, the type scale, the controls, the states
            and the rows. Each run has a lane, and moves only while an agent works in it. Motion: a breath every {(MOTION.breathMs / 1000).toFixed(1)} s, at most{" "}
            {MOTION.fps} frames a second. The switch in the header or the system&apos;s reduced-motion setting
            turns it off.
          </>
        }
      />
      <div className="grid gap-6 2xl:grid-cols-2">
        <ThemePanel theme="dark" />
        <ThemePanel theme="light" />
      </div>
    </div>
  );
}
