import { useState } from "react";

import type { OpConfigApplied, OpConsent, OpExtension, OpPlanned, OpProposal, OpSkillsPlanned } from "@api/types";

import { ConsentView, rootEquivalent } from "@/components/config/consent";
import { FreshFirst } from "@/components/config/fresh";
import { appliedText, DiffLines, PlannedDialog, PlanPart, PlanWarnings as Warnings } from "@/components/config/plan";
import { OptionsDialog } from "@/components/extensions/options-dialog";
import { Alert } from "@/components/ui/alert";
import { CodeBlock } from "@/components/ui/code";
import { useExtensions } from "@/lib/config";

/**
 * An answer's proposal reviewed: the operation's own dialog, its plan drawn, applied only by its Apply. Its plan and
 * apply say via "ask" (the audit line). A sensitive operation asks for a fresh login first, as its own page does. The
 * proposal is the model's: its words are drawn as text, and its arguments go to the operation, which judges them.
 */

/** The operations an answer's proposal may name (the catalog's `proposed`): only these have a Review. */
const REVIEWED = new Set(["ext.add", "model.set", "harness.default", "repos.add", "skills.write"]);
/** Those a fresh login is asked for (the allow-list's `sensitive`). */
const SENSITIVE = new Set(["ext.add", "repos.add", "skills.write"]);

/** The proposal has a Review on this page: an operation it knows, with arguments that are an object. */
export const reviewable = (p: OpProposal): boolean => REVIEWED.has(p.op) && typeof p.args === "object" && p.args !== null && !Array.isArray(p.args);

/** What the row says once applied. */
export type Applied = { variant: "info" | "warning"; text: string };

/** A configuration's apply (OpConfigApplied) or model.set's (OpModelSet: applied, no units): what the row says. */
function appliedOf(result: unknown): Applied {
  const r = (result ?? {}) as Partial<OpConfigApplied>;
  return appliedText({ ...r, applied: r.applied !== false, restarted: Array.isArray(r.restarted) ? r.restarted : [] } as OpConfigApplied, "Applied");
}

/** An extension abox does not add from an answer: one whose consent is refused, or that is root-equivalent (the CLI's rule). */
const notFromAnAnswer = (c: OpConsent | undefined): boolean => c !== undefined && (!c.ok || rootEquivalent(c));

export const NOT_FROM_AN_ANSWER =
  "abox does not add this extension from an answer. Add it in Configuration > Extensions, where you can read its consent.";

/** A plan whose change the box already has: the dialog says so, and its Apply or Save is disabled. */
export const NOTHING_TO_CHANGE = "Nothing to change: the box already has this.";
const Unchanged = ({ planned }: { planned: { unchanged?: boolean } }) =>
  planned.unchanged === true ? <Alert variant="info">{NOTHING_TO_CHANGE}</Alert> : null;
const changes = (planned: OpPlanned): boolean => planned.plan.valid && planned.unchanged !== true;

/** A skill's plan: an added one's files whole, a replaced one's diff, a removed one's name. */
export function SkillsPlanView({ planned }: { planned: OpSkillsPlanned }) {
  return (
    <div className="space-y-4">
      {planned.skills.map((s) => (
        <PlanPart key={s.name} title={s.name}>
          {s.action === "remove" ? (
            <p>The skill {s.name} is removed.</p>
          ) : s.action === "replace" && (s.diff ?? []).length > 0 ? (
            <>
              <p>The skill {s.name} replaces the one the box holds. The change:</p>
              <DiffLines lines={s.diff ?? []} label={`The change to ${s.name}`} />
            </>
          ) : s.action === "replace" ? (
            <p>The skill {s.name} is the one the box holds: nothing in it changes.</p>
          ) : (
            <>
              <p>The skill {s.name} is new. Its files:</p>
              {(s.files ?? []).map((f) => (
                <div key={f.path} className="space-y-1">
                  <p className="font-mono text-meta">{f.path}</p>
                  {f.binary === true ? (
                    <p className="text-meta text-muted-foreground">Not text, {f.bytes ?? 0} bytes.</p>
                  ) : (
                    <CodeBlock scrolls aria-label={`${s.name}/${f.path}`} className="max-h-72 overflow-auto whitespace-pre-wrap">
                      {f.text ?? ""}
                    </CodeBlock>
                  )}
                </div>
              ))}
            </>
          )}
        </PlanPart>
      ))}
    </div>
  );
}

/** An extension's consent in its Review: drawn, or the box's refusal, and whether abox adds it from an answer. */
function ConsentPart({ consent }: { consent: OpConsent }) {
  return (
    <>
      {consent.ok ? (
        <ConsentView consent={consent} />
      ) : (
        <Alert variant="danger" title="The box refused this extension">
          <ul className="space-y-1">
            {(consent.problems ?? []).map((p, i) => (
              <li key={i}>{p}</li>
            ))}
          </ul>
        </Alert>
      )}
      {notFromAnAnswer(consent) ? <Alert variant="warning">{NOT_FROM_AN_ANSWER}</Alert> : null}
    </>
  );
}

/**
 * A harness's proposal names its default model (`--model`): its options form shows it as `models.default`, and the plan
 * made with the options carries no `model` of its own, so the model typed there is the one planned.
 */
function withProposedModel(ext: OpExtension, model: unknown): OpExtension {
  if (typeof model !== "string" || model === "") return ext;
  const config = ext.config ?? {};
  const models = config.models !== null && typeof config.models === "object" ? (config.models as Record<string, unknown>) : {};
  return { ...ext, config: { ...config, models: { ...models, default: model } } };
}

/**
 * ext.add's Review: an extension with options asks for them first, as the Extensions page does (OptionsDialog), then
 * its plan is made with them. One the list does not hold (or a list that fails) is planned as proposed: the box judges
 * it.
 */
function ExtAddReview({ summary, args, onClose, onApplied }: { summary: string; args: object; onClose: () => void; onApplied: (result: unknown) => void }) {
  const list = useExtensions();
  const [planArgs, setPlanArgs] = useState<object | null>(null);
  if (list.isPending) return null;
  const ext = list.data?.extensions.find((e) => e.id === (args as { id?: unknown }).id);
  if (planArgs === null && ext !== undefined && Object.keys(ext.options).length > 0) {
    const { model, ...rest } = args as Record<string, unknown>;
    return <OptionsDialog ext={withProposedModel(ext, model)} onClose={onClose} onPlan={(options) => setPlanArgs({ ...rest, options })} />;
  }
  return (
    <PlannedDialog
      title={summary}
      op="ext.add"
      args={planArgs ?? args}
      via="ask"
      valid={changes}
      details={(planned) => (
        <>
          <Unchanged planned={planned} />
          <Warnings planned={planned} />
          {planned.consent !== undefined ? <ConsentPart consent={planned.consent} /> : null}
        </>
      )}
      confirmed={(planned) => !notFromAnAnswer(planned.consent)}
      onClose={onClose}
      onApplied={onApplied}
    />
  );
}

export function ProposalReview({ proposal, onClose, onApplied }: { proposal: OpProposal; onClose: () => void; onApplied: (applied: Applied) => void }) {
  const [args] = useState(() => proposal.args);
  const done = (applied: Applied) => {
    onClose();
    onApplied(applied);
  };
  let dialog;
  switch (proposal.op) {
    case "skills.write":
      dialog = (
        <PlannedDialog<unknown, OpSkillsPlanned>
          title={proposal.summary}
          op="skills.write"
          args={args}
          via="ask"
          apply="Save"
          view={(planned) => (
            <>
              <Unchanged planned={planned} />
              <SkillsPlanView planned={planned} />
            </>
          )}
          valid={(planned) => planned.skills.length > 0 && planned.unchanged !== true}
          onClose={onClose}
          onApplied={() => done({ variant: "info", text: "Saved." })}
        />
      );
      break;
    case "ext.add":
      dialog = <ExtAddReview summary={proposal.summary} args={args} onClose={onClose} onApplied={(result) => done(appliedOf(result))} />;
      break;
    default:
      dialog = (
        <PlannedDialog
          title={proposal.summary}
          op={proposal.op}
          args={args}
          via="ask"
          valid={changes}
          details={(planned) => (
            <>
              <Unchanged planned={planned} />
              <Warnings planned={planned} />
            </>
          )}
          onClose={onClose}
          onApplied={(result) => done(appliedOf(result))}
        />
      );
  }
  return SENSITIVE.has(proposal.op) ? <FreshFirst onClose={onClose}>{dialog}</FreshFirst> : dialog;
}
