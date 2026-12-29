import type { RunStage, TrailRecord } from "@api/types";
import { Flag } from "lucide-react";
import { memo, type ReactNode } from "react";

import { Folded } from "@/components/folded";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/list";
import { StatusBadge } from "@/components/ui/status";
import { cn } from "@/lib/cn";
import { absoluteTime, formatCount, formatDuration, formatInt, formatOffset, formatUsd, plural } from "@/lib/format";
import { markName } from "@/lib/run-timeline";
import type { Tone } from "@/lib/tones";
import { agentName, fieldLabel, fieldValue, numberField, textField } from "@/lib/trail-text";

/**
 * A record's fields are arbitrary JSON, rendered as text only. Memoised: a poll must not redraw thousands of rows.
 *
 * A row sits on the kit's row slots (look/scale.css: `kit-row` in a `kit-list`): the time into the run as its lead, the
 * record's headline and its meta, a status and an action in the list's columns, the text it holds under them. It is
 * the kit's `Row` plus what a trail row needs on its `<li>`: an id to point at, `aria-current` and a ref to bring the
 * record a link names into view.
 */

const centerOnMount = (element: HTMLElement | null): void => element?.scrollIntoView?.({ block: "center" });

interface Slots {
  title: ReactNode;
  meta?: ReactNode;
  status?: ReactNode;
  actions?: ReactNode;
  detail?: ReactNode;
}

function TrailItem({
  at,
  start,
  mark,
  slots,
  stage = false,
  id,
  highlight = false,
  children,
}: {
  at: string;
  start: string;
  mark: ReactNode;
  slots: Slots;
  stage?: boolean;
  id?: string;
  highlight?: boolean;
  /** read by screen readers before the row's text */
  children?: ReactNode;
}) {
  const { title, meta, status, actions, detail } = slots;
  return (
    <li
      id={id}
      ref={highlight ? centerOnMount : undefined}
      aria-current={highlight ? "location" : undefined}
      className={cn("kit-row text-body", stage && "bg-muted/40", highlight && "bg-info/10 ring-2 ring-ring ring-inset")}
    >
      <span className="kit-slot-lead">
        <time dateTime={at} title={absoluteTime(at)} className="text-label whitespace-nowrap tabular-nums">
          {formatOffset(at, start)}
        </time>
      </span>
      <div className="kit-slot-main">
        {children}
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 break-words">
          <span aria-hidden="true" className="inline-flex shrink-0 items-center text-muted-foreground">
            {mark}
          </span>
          {title}
        </div>
        {meta !== undefined ? <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-meta break-words text-muted-foreground">{meta}</div> : null}
      </div>
      {status !== undefined || actions !== undefined ? (
        <div className="kit-slot-side">
          {status !== undefined ? <div className="kit-slot-status">{status}</div> : null}
          {actions !== undefined ? <div className="kit-slot-actions">{actions}</div> : null}
        </div>
      ) : null}
      {detail !== undefined ? <div className="kit-row-detail space-y-1">{detail}</div> : null}
    </li>
  );
}

const KIND_LABEL: Record<string, string> = { session: "session", user: "prompt", synthetic: "injected", assistant: "step", tool: "tool", shell: "shell", idle: "idle", truncated: "cap" };

const Duration = ({ ms }: { ms: number | null }) => (ms === null ? null : <span>{formatDuration(ms / 1000)}</span>);
const Failure = ({ text, query }: { text: string | null; query: string }) => (text === null ? null : <p className="text-destructive"><Folded text={text} query={query} /></p>);

function Tokens({ tokens }: { tokens: unknown }) {
  if (typeof tokens !== "object" || tokens === null) return null;
  const t = tokens as Record<string, unknown>;
  const input = typeof t.input === "number" ? t.input : null;
  const output = typeof t.output === "number" ? t.output : null;
  if (input === null && output === null) return null;
  return (
    <span>
      {formatCount(input)} in · {formatCount(output)} out
    </span>
  );
}

/** A tool's or a step's own word for how it ended: an error is one, a finished call is ok, anything else is said as is. */
const endTone = (word: string): Tone => (word === "error" ? "error" : word === "completed" ? "ok" : "neutral");

/** A present, non-empty text, folded when long. */
const text = (value: string | null): value is string => value !== null && value !== "";

function slotsOf(record: TrailRecord, query: string, onSession: ((session: string) => void) | undefined): Slots {
  const field = (key: string) => textField(record, key);
  const count = (key: string) => numberField(record, key);
  switch (record.kind) {
    case "session": {
      const model = field("model");
      const title = field("title");
      return {
        title: (
          <span>
            Agent&apos;s session started{model !== null ? <> on <Code>{model}</Code></> : null}
          </span>
        ),
        meta: title !== null ? <span>{title}</span> : undefined,
      };
    }
    case "user": {
      const preview = field("preview");
      const chars = count("chars");
      return {
        title: <span className="font-medium">Prompt</span>,
        meta: chars !== null ? <span>{formatCount(chars)} characters</span> : undefined,
        detail: text(preview) ? <Folded text={preview} query={query} /> : undefined,
      };
    }
    case "synthetic": {
      const chars = count("chars");
      return {
        title: (
          <>
            <span className="font-medium">Injected context</span>
            <Badge>{field("source") ?? "other"}</Badge>
          </>
        ),
        meta: chars !== null ? <span>{formatCount(chars)} characters, content not stored</span> : undefined,
      };
    }
    case "assistant": {
      const preview = field("preview");
      const model = field("model");
      const finish = field("finish");
      const calls = count("tool_calls");
      const cost = count("cost_usd");
      const error = field("error");
      const tokens = <Tokens tokens={record.tokens} />;
      const ms = count("duration_ms");
      const hasMeta = ms !== null || cost !== null || (calls !== null && calls > 0) || (typeof record.tokens === "object" && record.tokens !== null);
      return {
        title: (
          <>
            <span className="font-medium">Step</span>
            {model !== null ? <Code>{model}</Code> : null}
          </>
        ),
        meta: hasMeta ? (
          <>
            <Duration ms={ms} />
            {cost !== null ? <span>{formatUsd(cost)}</span> : null}
            {tokens}
            {calls !== null && calls > 0 ? <span>{plural(calls, "tool call")}</span> : null}
          </>
        ) : undefined,
        status: finish !== null ? <StatusBadge tone={finish === "error" ? "error" : "neutral"}>{finish}</StatusBadge> : undefined,
        detail:
          text(preview) || error !== null ? (
            <>
              {text(preview) ? <Folded text={preview} query={query} /> : null}
              <Failure text={error} query={query} />
            </>
          ) : undefined,
      };
    }
    case "tool": {
      const input = field("input_preview");
      const output = field("output_preview");
      const child = field("child");
      const status = field("status");
      const error = field("error");
      const ms = count("duration_ms");
      return {
        title: <Code>{field("name") ?? "tool"}</Code>,
        meta: ms !== null ? <Duration ms={ms} /> : undefined,
        status: status !== null ? <StatusBadge tone={endTone(status)}>{status}</StatusBadge> : undefined,
        actions:
          child !== null && onSession !== undefined ? (
            <Button variant="outline" size="xs" onClick={() => onSession(child)}>
              open its session
            </Button>
          ) : undefined,
        detail:
          text(input) || error !== null || text(output) ? (
            <>
              {text(input) ? <Folded text={input} query={query} className="font-mono text-label" /> : null}
              <Failure text={error} query={query} />
              {text(output) ? (
                <Folded text={output} query={query} className="text-label text-muted-foreground" label={`output, ${formatInt(count("output_chars") ?? output.length)} characters`} />
              ) : null}
            </>
          ) : undefined,
      };
    }
    case "shell": {
      const command = field("command_preview");
      const output = field("output_preview");
      return {
        title: <span className="font-medium">Shell command run by a person</span>,
        detail:
          command !== null || text(output) ? (
            <>
              {command !== null ? <Folded text={command} query={query} className="font-mono text-label" /> : null}
              {text(output) ? <Folded text={output} query={query} className="text-label text-muted-foreground" label="output" /> : null}
            </>
          ) : undefined,
      };
    }
    case "idle": {
      const outcome = field("outcome");
      const error = field("error");
      return {
        title: <span className="font-medium">Agent&apos;s session went idle</span>,
        status: outcome !== null ? <StatusBadge tone={outcome === "succeeded" ? "ok" : "error"}>{outcome}</StatusBadge> : undefined,
        detail: error !== null ? <Failure text={error} query={query} /> : undefined,
      };
    }
    case "truncated":
      return {
        title: <span className="font-medium">Size cap reached</span>,
        status: <StatusBadge tone="warn">capped</StatusBadge>,
        detail: (
          <p className="text-warning">
            The trail reached its size cap ({field("reason") ?? "run-cap"}): later steps are not recorded here. The ledger stages are complete.
          </p>
        ),
      };
    default:
      return {
        title: <span className="font-medium">Unknown record</span>,
        meta: (
          <span>
            A record of kind <Code>{record.kind}</Code>, which this page does not know how to show.
          </span>
        ),
      };
  }
}

export const TrailRow = memo(function TrailRow({
  record,
  start,
  query = "",
  highlight = false,
  onSession,
}: {
  record: TrailRecord;
  start: string;
  query?: string;
  highlight?: boolean;
  /** Must be a stable function, or every row redraws on every render. */
  onSession?: (session: string) => void;
}) {
  // a kind is a string, but "__proto__" and "constructor" are strings too: only the table's own keys are labels
  const kind = Object.hasOwn(KIND_LABEL, record.kind) ? KIND_LABEL[record.kind] : record.kind;
  const agent = agentName(record);
  return (
    <TrailItem at={record.ts} start={start} id={`record-${record.n}`} highlight={highlight} mark={<Badge title={record.session}>{agent}</Badge>} slots={slotsOf(record, query, onSession)}>
      <span className="sr-only">
        {agent}, {kind}:
      </span>
    </TrailItem>
  );
});

/** A field as a list (a plan's steps) or as text (folded when long). */
function FieldValue({ value }: { value: string | string[] }) {
  if (typeof value === "string") return <Folded text={value} />;
  return (
    <ol className="list-decimal space-y-1 pl-4">
      {value.map((item, i) => (
        <li key={i}>{item}</li>
      ))}
    </ol>
  );
}

export const StageRow = memo(function StageRow({ stage, start }: { stage: RunStage; start: string }) {
  const fields = Object.entries(stage.fields);
  // The ledger's own names, but for a handoff: its name there says little, so it is beside "ledger".
  const handoff = stage.stage === "rotated";
  return (
    <TrailItem
      at={stage.ts}
      start={start}
      stage
      mark={<Flag className="size-3.5" />}
      slots={{
        title: <span className="font-medium">{handoff ? markName(stage) : stage.stage}</span>,
        meta: <span>{handoff ? `ledger: ${stage.stage}` : "ledger"}</span>,
        detail:
          fields.length > 0 ? (
            <>
              <DescriptionList label={`${stage.stage}'s fields`}>
                {fields.map(([key, value]) => (
                  <Description key={key} label={fieldLabel(key)}>
                    <FieldValue value={fieldValue(key, value)} />
                  </Description>
                ))}
              </DescriptionList>
              <details className="mt-1">
                <summary className="cursor-pointer text-label text-muted-foreground">Raw</summary>
                <CodeBlock scrolls aria-label={`${stage.stage}'s fields as stored`} className="mt-1 max-h-96 overflow-auto p-2 break-words whitespace-pre-wrap">
                  {JSON.stringify(stage.fields, null, 2)}
                </CodeBlock>
              </details>
            </>
          ) : undefined,
      }}
    />
  );
});
