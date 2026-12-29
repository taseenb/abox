import { useEffect, useId, useRef, useState, type ReactNode } from "react";

import type { OpConfigApplied, OpPlan, OpPlanHarness, OpPlanned, OpPlanUnit } from "@api/types";

import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { useOp } from "@/components/controls/use-op";
import { Loading } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button, type ButtonProps } from "@/components/ui/button";
import { Code, CodeBlock, PathList } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { ApiFailure } from "@/lib/api";

/** A stale plan comes back as a conflict carrying the new plan: shown, and applied only when asked again. */

const VISIBILITY_WARNING =
  "This box watches both public and private repositories. Text in a public repository's issues can steer the agents into the code and values of the private ones. Keep one trust domain per box.";

export const extensionLines = (plan: OpPlan): string[] => plan.extensions.flatMap((c) => c.lines);

export function DiffLines({ lines, more = 0, label }: { lines: string[]; more?: number; label: string }) {
  return (
    <CodeBlock scrolls aria-label={label} className="max-h-72 overflow-auto">
      {lines.map((line, i) => (
        <div key={i} className={line.startsWith("+") && !line.startsWith("+++") ? "text-success" : line.startsWith("-") && !line.startsWith("---") ? "text-destructive" : undefined}>
          {line === "" ? " " : line}
        </div>
      ))}
      {more > 0 ? <div className="text-muted-foreground">… ({more} more lines)</div> : null}
    </CodeBlock>
  );
}

export function Problems({ problems, title = "The configuration is not valid" }: { problems: OpPlan["problems"]; title?: string }) {
  return (
    <Alert variant="danger" title={title}>
      <ul className="space-y-1">
        {problems.map((p, i) => (
          <li key={i}>
            {p.path !== "" ? (
              <>
                <Code>{p.path}</Code>: {p.message}
              </>
            ) : (
              p.message
            )}
          </li>
        ))}
      </ul>
    </Alert>
  );
}

export function unitText(u: OpPlanUnit): string {
  const why = u.why.length > 0 ? ` (${u.why.join(", ")})` : "";
  if (u.action === "none") return `${u.unit}: no change`;
  if (u.action === "owed") return `${u.unit}: restart when ${u.runs === 1 ? "1 run finishes" : `${u.runs ?? 0} runs finish`}${why}`;
  return `${u.unit}: ${u.action}${why}`;
}

const STATE_TEXT: Record<NonNullable<OpPlan["state"]>, string> = {
  new: "A new configuration for the box.",
  identical: "The box's configuration is already this one.",
  "layout-only": "The box's configuration differs only in its layout. The values are the same.",
  changed: "Differences to deploy:",
};

/**
 * What the plan keeps that the box doubts, such as a model that ext.add's harness does not have in its catalog: said
 * above the plan.
 */
export const PlanWarnings = ({ planned }: { planned: { warnings?: string[] } }) => (
  <>
    {(planned.warnings ?? []).map((w) => (
      <Alert key={w} variant="warning">
        {w}
      </Alert>
    ))}
  </>
);

/** A part of a plan or of a consent, inside its dialog: a small heading and what it says. */
export function PlanPart({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="space-y-2">
      <h3 id={id} className="text-label font-medium tracking-wide text-foreground uppercase">
        {title}
      </h3>
      {children}
    </section>
  );
}

/** A harness's section: what its render would do to its config folder; whose: its id's ("The harness's": a plan with none). */
function HarnessPart({ h, title, whose }: { h: OpPlanHarness; title: string; whose: string }) {
  return (
    <PlanPart title={title}>
      {h.state === "invalid" ? (
        <Alert variant="warning" title={`${whose} configuration would not render`}>
          <ul>
            {h.problems.map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
        </Alert>
      ) : h.state === "new" || h.state === "changed" ? (
        <>
          <p>
            {h.id}'s configuration in <Code>{h.dir}</Code> changes:
          </p>
          <PathList aria-label={`${whose} files that change`}>
            {h.lines.map((l) => (
              <li key={l}>{l}</li>
            ))}
          </PathList>
          {h.diff.length > 0 ? <DiffLines lines={h.diff} more={h.more} label={`${whose} configuration's differences`} /> : null}
        </>
      ) : (
        <p>Unchanged.</p>
      )}
    </PlanPart>
  );
}

export function PlanView({ plan }: { plan: OpPlan }) {
  if (!plan.valid) return <Problems problems={plan.problems} />;
  const layer = plan.admin;
  const prompts = plan.prompts;
  return (
    <div className="space-y-4 text-body" aria-label="The plan">
      <PlanPart title="Configuration">
        {plan.state !== undefined ? <p>{STATE_TEXT[plan.state]}</p> : null}
        {plan.state === "changed" && plan.diff.length > 0 ? <DiffLines lines={plan.diff} label="The configuration's differences" /> : null}
      </PlanPart>
      {plan.repos.added.length > 0 || plan.repos.removed.length > 0 ? (
        <PlanPart title="Repositories">
          {plan.repos.added.length > 0 ? <p>Adds {plan.repos.added.join(", ")}.</p> : null}
          {plan.repos.removed.length > 0 ? <p>Removes {plan.repos.removed.join(", ")}.</p> : null}
        </PlanPart>
      ) : null}
      {plan.projects.added.length > 0 || plan.projects.removed.length > 0 || plan.projects.changed.length > 0 ? (
        <PlanPart title="Projects">
          {plan.projects.added.length > 0 ? <p>Adds {plan.projects.added.join(", ")}.</p> : null}
          {plan.projects.removed.length > 0 ? <p>Removes {plan.projects.removed.join(", ")}.</p> : null}
          {plan.projects.changed.length > 0 ? <p>Changes {plan.projects.changed.join(", ")}.</p> : null}
        </PlanPart>
      ) : null}
      {plan.visibility !== undefined ? (
        <Alert variant="warning">
          {VISIBILITY_WARNING} Public: {plan.visibility.public.join(", ")}. Private: {plan.visibility.private.join(", ")}.
        </Alert>
      ) : null}
      {layer !== undefined && (layer.changes.length > 0 || layer.present) ? (
        <PlanPart title="Your harness customisations">
          {layer.changes.length > 0 ? (
            <PathList aria-label="The customisations' changes">
              {layer.changes.map((c) => (
                <li key={`${c.op}${c.kind}${c.name}`}>
                  {c.op} {c.kind} {c.name}
                </li>
              ))}
            </PathList>
          ) : (
            <p>Unchanged.</p>
          )}
        </PlanPart>
      ) : null}
      {prompts !== undefined && (prompts.changes.length > 0 || prompts.present || prompts.warnings.length > 0) ? (
        <PlanPart title="Your prompts">
          {prompts.warnings.map((w) => (
            <Alert key={w} variant="warning">
              {w}
            </Alert>
          ))}
          {prompts.changes.length > 0 ? (
            prompts.changes.map((c) => (
              <div key={c.name} className="space-y-1">
                <p className="font-mono text-label text-foreground">
                  {c.op} prompt {c.name}
                  {c.base_only === true ? " (the default it was written against)" : ""}
                </p>
                {c.base_only !== true && c.diff.length > 0 ? <DiffLines lines={c.diff} more={c.more} label={`The prompt ${c.name}'s differences`} /> : null}
              </div>
            ))
          ) : (
            <p>Unchanged.</p>
          )}
        </PlanPart>
      ) : null}
      {plan.harness.id !== "" ? (
        <HarnessPart h={plan.harness} title={`${plan.harness.id}'s configuration (runs that name no harness)`} whose={`${plan.harness.id}'s`} />
      ) : (
        <HarnessPart h={plan.harness} title="Harness configuration" whose="The harness's" />
      )}
      {(plan.harnesses ?? []).map((other) => (
        <HarnessPart key={other.id} h={other} title={`${other.id}'s configuration`} whose={`${other.id}'s`} />
      ))}
      <PlanPart title="Services">
        {plan.units.length === 0 ? (
          <p>No box services are installed.</p>
        ) : (
          <ul className="space-y-1" aria-label="What the apply does to each service">
            {plan.units.map((u) => (
              <li key={u.unit} className={u.action === "none" ? "text-muted-foreground" : undefined}>
                {unitText(u)}
              </li>
            ))}
          </ul>
        )}
      </PlanPart>
      {plan.extensions.length > 0 || (plan.extension_errors ?? []).length > 0 ? (
        <PlanPart title="Extensions">
          {(plan.extension_errors ?? []).map((e) => (
            <Alert key={e} variant="danger">
              {e}
            </Alert>
          ))}
          {plan.extensions.length > 0 ? <DiffLines lines={extensionLines(plan)} label="The extensions' changes" /> : null}
        </PlanPart>
      ) : null}
    </div>
  );
}

/** A plan step's answer: at least the digest its apply carries (a configuration's is OpPlanned). */
interface Digested {
  digest: string;
}

export interface PlannedDialogProps<R, P extends Digested = OpPlanned> {
  title: ReactNode;
  op: string;
  args: object;
  children?: ReactNode;
  details?: (planned: P) => ReactNode;
  apply?: string;
  variant?: ButtonProps["variant"];
  onClose: () => void;
  onApplied: (result: R) => void;
  /** The apply's own arguments beside the plan's, and whether it may run yet (a consent's id entered). */
  applyArgs?: (planned: P) => object;
  confirmed?: (planned: P) => boolean;
  /** How the plan is drawn, and whether it may be applied (a plan that is not a configuration's: a skill's). Default: PlanView, plan.valid. */
  view?: (planned: P) => ReactNode;
  valid?: (planned: P) => boolean;
  /** "ask": an answer's proposal's plan and apply (the Ask page's Review), so their audit lines say so. */
  via?: "ask";
}

const configView = (planned: Digested): ReactNode => <PlanView plan={(planned as OpPlanned).plan} />;
const configValid = (planned: Digested): boolean => (planned as OpPlanned).plan.valid;

export function PlannedDialog<R = OpConfigApplied, P extends Digested = OpPlanned>({
  title,
  op,
  args,
  children,
  details,
  apply = "Apply",
  variant = "default",
  onClose,
  onApplied,
  applyArgs,
  confirmed,
  view = configView,
  valid = configValid,
  via,
}: PlannedDialogProps<R, P>) {
  const planCall = useOp<P>({ reads: false });
  const applyCall = useOp<R>();
  const [planned, setPlanned] = useState<P | null>(null);
  const [stale, setStale] = useState(false);
  const asked = useRef(false);
  useEffect(() => {
    if (asked.current) return;
    asked.current = true;
    planCall.mutate({ name: op, args: { ...args, step: "plan" }, via }, { onSuccess: (result) => setPlanned(result) });
  }, [planCall, op, args, via]);
  const run = () => {
    if (planned === null) return;
    setStale(false);
    applyCall.mutate(
      { name: op, args: { ...args, ...(applyArgs?.(planned) ?? {}), step: "apply", digest: planned.digest }, via },
      {
        onSuccess: (result) => onApplied(result),
        onError: (error) => {
          // only a configuration's plan comes back with its conflict (a skill's says to plan again)
          if (error instanceof ApiFailure && error.stale !== undefined) {
            setPlanned({ plan: error.stale.plan, digest: error.stale.digest } satisfies OpPlanned as unknown as P);
            setStale(true);
            applyCall.reset();
          }
        },
      },
    );
  };
  const failure = planCall.isError ? planCall.error : applyCall.isError ? applyCall.error : null;
  if (failure !== null && needsFreshLogin(failure)) return <FreshLinkDialog detail={failure.message} onClose={onClose} />;
  const busy = planCall.isPending || applyCall.isPending;
  const ready = planned !== null && valid(planned) && planned.digest !== "" && !applyCall.isError && (confirmed?.(planned) ?? true);
  return (
    <Dialog
      wide
      title={title}
      onClose={busy ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy} data-autofocus>
            {applyCall.isError || planCall.isError ? "Close" : "Cancel"}
          </Button>
          <Button variant={variant} onClick={run} disabled={busy || !ready}>
            {applyCall.isPending ? "Applying…" : stale ? `${apply} this plan` : apply}
          </Button>
        </>
      }
    >
      {children}
      {stale ? <Alert variant="warning">The configuration changed after the earlier plan was made. This is the new plan. Apply it if it is still what you want.</Alert> : null}
      {planCall.isPending ? <Loading>Planning…</Loading> : null}
      {planned !== null && details !== undefined ? details(planned) : null}
      {planned !== null ? view(planned) : null}
      {failure !== null ? <OpFailure error={failure} /> : null}
    </Dialog>
  );
}

export function appliedText(result: OpConfigApplied, what: string): { variant: "info" | "warning"; text: string } {
  if (!result.applied) return { variant: "warning", text: `${what}. The box has not applied the change yet. Plan it again here to apply it.` };
  const restarted = result.restarted.length > 0 ? ` Restarted: ${result.restarted.join(", ")}.` : "";
  return { variant: "info", text: `${what}.${restarted}` };
}
