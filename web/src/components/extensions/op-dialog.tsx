import { useId, useRef, useState, type FormEvent } from "react";

import type { OpExtension, OpExtOp, OpExtOpArg } from "@api/types";

import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { useOp } from "@/components/controls/use-op";
import { STALE } from "@/components/settings/secret-dialog";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock, PathList } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { Field, NativeSelect, TextInput } from "@/components/ui/fields";
import type { OpLink } from "@/lib/open-to";
import { browser, linkOf } from "@/lib/page-broker";
import { useFreshLogin } from "@/lib/settings";

import { nameOf } from "./ext";

const FLOW_ID = /^[0-9a-f]{16}$/;

/** The ops a person may run from the extension's row: ext.list's, on an installed extension (its callbacks are left out). */
export const runnableOps = (ext: OpExtension): OpExtOp[] => ((ext.installed ?? "") !== "" && ext.status !== "broken" ? (ext.ops ?? []) : []);

const shortName = (op: OpExtOp): string => op.name.slice(op.name.indexOf(".") + 1);

const byteLength = (text: string): number => new TextEncoder().encode(text).length;

/** A pattern JavaScript cannot read is left to the box, which checks every value again. */
function matches(pattern: string, text: string): boolean {
  try {
    return new RegExp(pattern).test(text);
  } catch {
    return true;
  }
}

/**
 * The form's values as the op's arguments, by each one's declared type, and what is wrong with them. An empty field is
 * not sent (the op's default), nor is a checkbox left clear.
 */
export function argsOf(op: OpExtOp, form: FormData): { args: Record<string, unknown>; problems: Record<string, string> } {
  const args: Record<string, unknown> = {};
  const problems: Record<string, string> = {};
  for (const [key, spec] of Object.entries(op.args)) {
    const value = form.get(key);
    if (spec.type === "boolean") {
      if (value !== null) args[key] = true;
      continue;
    }
    const text = typeof value === "string" ? value : "";
    if (text === "") continue;
    const problem = problemOf(spec, text);
    if (problem !== null) problems[key] = problem;
    else args[key] = spec.type === "number" ? Number(text) : text;
  }
  return { args, problems };
}

/** What is wrong with a field's text by its declared arg (its number, max_len in bytes, pattern), or null. */
function problemOf(spec: OpExtOpArg, text: string): string | null {
  if (spec.type === "number") return text.trim() === "" || !Number.isFinite(Number(text)) ? "This is not a number." : null;
  if (spec.max_len !== undefined && spec.max_len > 0 && byteLength(text) > spec.max_len) return `This is longer than ${spec.max_len} bytes.`;
  if (spec.pattern !== undefined && spec.pattern !== "" && !matches(spec.pattern, text)) return `This does not match the pattern ${spec.pattern}.`;
  return null;
}

/**
 * The values a link (`abox web --open`) fills the op's form with: each checked as the form checks it, a bad one left
 * empty; a secret never comes from a link. Nothing runs until the person sends the form.
 */
export function linkedValues(op: OpExtOp, link: OpLink | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  if (link === undefined || link.op !== op.name) return out;
  for (const [key, text] of Object.entries(link.args)) {
    const spec = op.args[key];
    if (spec === undefined || spec.type === "secret" || text === "") continue;
    if (spec.type === "boolean") {
      if (text === "true") out[key] = text;
    } else if ((spec.enum ?? []).length > 0) {
      if ((spec.enum ?? []).includes(text)) out[key] = text;
    } else if (problemOf(spec, text) === null) out[key] = text;
  }
  return out;
}

function ArgField({ name, spec, problem, initial }: { name: string; spec: OpExtOpArg; problem: string | undefined; initial: string | undefined }) {
  const id = useId();
  const hint = (
    <span className="text-label text-muted-foreground">
      {spec.description}
      {problem !== undefined ? <span className="block text-destructive">{problem}</span> : null}
    </span>
  );
  if (spec.type === "boolean") {
    return (
      <div className="flex flex-col gap-1">
        <label htmlFor={id} className="flex items-center gap-2 text-meta">
          <input id={id} name={name} type="checkbox" className="size-4" defaultChecked={initial === "true"} />
          {name}
        </label>
        {hint}
      </div>
    );
  }
  return (
    <Field label={name} htmlFor={id}>
      {(spec.enum ?? []).length > 0 ? (
        <NativeSelect id={id} name={name} defaultValue={initial ?? ""}>
          <option value="">Not set</option>
          {(spec.enum ?? []).map((choice) => (
            <option key={choice} value={choice}>
              {choice}
            </option>
          ))}
        </NativeSelect>
      ) : spec.type === "secret" ? (
        <TextInput id={id} name={name} type="password" autoComplete="new-password" spellCheck={false} autoCapitalize="off" />
      ) : (
        <TextInput id={id} name={name} defaultValue={initial} inputMode={spec.type === "number" ? "decimal" : undefined} spellCheck={false} autoCapitalize="off" autoComplete="off" />
      )}
      {hint}
    </Field>
  );
}

/** An op's answer: a setup's read (a SetupShow: its lines, its link, what it waits for) as words, any other as JSON. */
export function OpAnswer({ result }: { result: unknown }) {
  const show = result as { lines?: unknown; link?: { label?: unknown; url?: unknown }; wait?: unknown } | null;
  if (show !== null && typeof show === "object" && Array.isArray(show.lines) && show.lines.every((line) => typeof line === "string")) {
    // an https link with no credentials in it, as a page's openLink
    const link = linkOf(show.link?.url);
    const url = typeof link === "string" ? null : link.href;
    return (
      <div className="flex flex-col gap-2" aria-label="The answer">
        {(show.lines as string[]).map((line, index) => (
          <p key={index}>{line}</p>
        ))}
        {url !== null ? (
          <a href={url} target="_blank" rel="noopener noreferrer" className="underline underline-offset-4">
            {typeof show.link?.label === "string" ? show.link.label : url}
          </a>
        ) : null}
        {typeof show.wait === "string" ? <p className="text-muted-foreground">{show.wait}</p> : null}
      </div>
    );
  }
  if (result === null || result === undefined) return <p>Done.</p>;
  return (
    <CodeBlock scrolls aria-label="The answer" className="max-h-80 overflow-auto">
      {JSON.stringify(result, null, 2)}
    </CodeBlock>
  );
}

/** The arguments a write is confirmed with: a secret by its name only. */
const argWords = (op: OpExtOp, args: Record<string, unknown>): string[] =>
  Object.entries(args).map(([key, value]) => (op.args[key]?.type === "secret" ? `${key}: (a secret, not shown)` : `${key}: ${JSON.stringify(value)}`));

/**
 * Runs one of an installed extension's ops (`POST /api/ops` with ID.NAME) from a form generated from its args: a secret
 * as a password field read once and never shown, an enum as a select, a boolean as a checkbox; a write confirmed first;
 * a sensitive op behind the fresh login (as auth.set); a hand-off's begin with `return_path: /settings/x/ID`, then the
 * box's form page (`/handoff/new?flow=`), as an extension's page does. A link (`abox web --open`) picks its op and fills
 * its form (linkedValues); the person still sends it.
 */
export function OpDialog({ ext, onClose, link }: { ext: OpExtension; onClose: () => void; link?: OpLink }) {
  const ops = runnableOps(ext);
  const [picked, setPicked] = useState(ops.find((candidate) => candidate.name === link?.op)?.name ?? ops[0]?.name ?? "");
  const [problems, setProblems] = useState<Record<string, string>>({});
  const [confirming, setConfirming] = useState<string[] | null>(null);
  const [refusal, setRefusal] = useState<string | null>(null);
  const pending = useRef<Record<string, unknown> | null>(null);
  const run = useOp<unknown>();
  const fresh = useFreshLogin();
  const formId = `${useId()}form`;
  const pickId = useId();
  const op = ops.find((candidate) => candidate.name === picked) ?? ops[0];
  if (op === undefined) return null;
  if (op.sensitive && fresh === false) return <FreshLinkDialog detail={STALE} onClose={onClose} />;
  if (run.isError && needsFreshLogin(run.error)) return <FreshLinkDialog detail={run.error.message} onClose={onClose} />;

  const send = (args: Record<string, unknown>) => {
    pending.current = null;
    setConfirming(null);
    setRefusal(null);
    run.mutate(
      { name: op.name, args: op.handoff ? { ...args, return_path: `/settings/x/${ext.id}` } : args },
      {
        onSuccess: (answer) => {
          const said = (answer as { error?: unknown } | null)?.error;
          if (typeof said === "string" && Object.keys(answer as object).length === 1) return setRefusal(said);
          if (!op.handoff) return;
          const flow = (answer as { flow?: unknown } | null)?.flow;
          if (typeof flow !== "string" || !FLOW_ID.test(flow)) return setRefusal("the box's answer is not a begun hand-off");
          browser.assign(`/handoff/new?flow=${flow}`);
        },
      },
    );
  };
  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = event.currentTarget;
    const { args, problems: found } = argsOf(op, new FormData(form));
    setProblems(found);
    if (Object.keys(found).length > 0) return;
    form.reset();
    if (!op.write) return send(args);
    pending.current = args;
    setConfirming(argWords(op, args));
  };
  const pick = (name: string) => {
    setPicked(name);
    setProblems({});
    setConfirming(null);
    setRefusal(null);
    pending.current = null;
    run.reset();
  };
  const answered = run.isSuccess && refusal === null && !op.handoff;
  const initial = linkedValues(op, link);
  const busy = run.isPending || (run.isSuccess && op.handoff && refusal === null);
  return (
    <Dialog
      wide
      title={`${nameOf(ext)}'s operations`}
      onClose={busy ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={confirming !== null ? () => setConfirming(null) : onClose} disabled={busy}>
            {confirming !== null ? "Back" : answered || run.isError || refusal !== null ? "Close" : "Cancel"}
          </Button>
          {confirming !== null ? (
            <Button variant="danger" onClick={() => pending.current !== null && send(pending.current)} disabled={busy}>
              Run {shortName(op)}
            </Button>
          ) : (
            <Button type="submit" form={formId} disabled={busy}>
              {busy ? "Running…" : op.handoff ? "Continue in the browser" : "Run"}
            </Button>
          )}
        </>
      }
    >
      <Field label="Operation" htmlFor={pickId}>
        <NativeSelect id={pickId} value={op.name} onChange={(event) => pick(event.target.value)} disabled={busy || confirming !== null}>
          {ops.map((candidate) => (
            <option key={candidate.name} value={candidate.name}>
              {shortName(candidate)}: {candidate.summary}
            </option>
          ))}
        </NativeSelect>
      </Field>
      <p>
        <Code>{`abox ext op ${ext.id} ${shortName(op)}`}</Code> runs it from a terminal. {op.summary}
        {op.write ? " It changes the box: you confirm it before it runs." : ""}
        {op.handoff ? " It continues in your browser, then comes back to this extension's page." : ""}
      </p>
      {confirming !== null ? (
        <div aria-label="Confirm">
          <p>Run {shortName(op)} on the box{confirming.length > 0 ? " with:" : "?"}</p>
          {confirming.length > 0 ? (
            <PathList>
              {confirming.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </PathList>
          ) : null}
        </div>
      ) : (
        <form key={op.name} id={formId} onSubmit={onSubmit} autoComplete="off" className="flex flex-col gap-3">
          {Object.entries(op.args)
            .sort(([a], [b]) => a.localeCompare(b))
            .map(([name, spec]) => (
              <ArgField key={name} name={name} spec={spec} problem={problems[name]} initial={initial[name]} />
            ))}
        </form>
      )}
      {refusal !== null ? <OpFailure error={new Error(refusal)} /> : null}
      {run.isError ? <OpFailure error={run.error} /> : null}
      {answered ? <OpAnswer result={run.data} /> : null}
    </Dialog>
  );
}
