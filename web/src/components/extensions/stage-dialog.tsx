import { useId, useState, type FormEvent } from "react";

import type { OpConfigApplied, OpConsentOption, OpExtStagePlan } from "@api/types";

import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { useOp } from "@/components/controls/use-op";
import { RootGate, rootEquivalent, UpdateAnswer } from "@/components/config/consent";
import { Loading } from "@/components/states";
import { Button } from "@/components/ui/button";
import { Dialog } from "@/components/ui/dialog";
import { Field, NativeSelect, TextInput } from "@/components/ui/fields";

/**
 * The options set in the dialog's fields, as the manifest's types (a boolean's checkbox, an enum's choice, a number that
 * parses), and what is wrong with them. `options` is undefined when no field is set; a field with a problem is not sent.
 */
export function optionValues(fields: OpConsentOption[], typed: Record<string, string>): { options: Record<string, unknown> | undefined; problems: Record<string, string> } {
  const out: Record<string, unknown> = {};
  const problems: Record<string, string> = {};
  for (const f of fields) {
    const raw = typed[f.name] ?? "";
    // a checkbox left clear is false: the option has no default, so the box needs a value
    if (f.type === "boolean") {
      out[f.name] = raw === "true";
      continue;
    }
    const choices = f.enum ?? [];
    if (choices.length > 0) {
      const chosen = choices.find((choice) => JSON.stringify(choice) === raw);
      if (chosen !== undefined) out[f.name] = chosen;
      continue;
    }
    const v = raw.trim();
    if (v === "") continue;
    if (f.type === "number" || f.type === "integer") {
      const n = Number(v);
      if (Number.isFinite(n)) out[f.name] = n;
      else problems[f.name] = "This is not a number.";
      continue;
    }
    out[f.name] = v;
  }
  return { options: Object.keys(out).length > 0 ? out : undefined, problems };
}

/** An option's control: a checkbox for a boolean, a select for an enum (each choice's value its JSON), else a text field. */
function OptionField(props: { id: string; field: OpConsentOption; value: string; problem: string | undefined; disabled: boolean; onChange: (value: string) => void }) {
  const { id, field, value, problem, disabled, onChange } = props;
  const label = `${field.name} (${field.type}): ${field.description}`;
  const said = problem !== undefined ? <span className="block text-label text-destructive">{problem}</span> : null;
  if (field.type === "boolean") {
    return (
      <label htmlFor={id} className="flex items-center gap-2 text-meta">
        <input id={id} type="checkbox" className="size-4" checked={value === "true"} onChange={(event) => onChange(event.target.checked ? "true" : "false")} disabled={disabled} />
        {label}
      </label>
    );
  }
  const choices = field.enum ?? [];
  return (
    <Field label={label} htmlFor={id}>
      {choices.length > 0 ? (
        <NativeSelect id={id} value={value} onChange={(event) => onChange(event.target.value)} disabled={disabled}>
          <option value="">Not set</option>
          {choices.map((choice) => (
            <option key={JSON.stringify(choice)} value={JSON.stringify(choice)}>
              {String(choice)}
            </option>
          ))}
        </NativeSelect>
      ) : (
        <TextInput
          id={id}
          value={value}
          onChange={(event) => onChange(event.target.value)}
          inputMode={field.type === "number" || field.type === "integer" ? "decimal" : undefined}
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          disabled={disabled}
        />
      )}
      {said}
    </Field>
  );
}

/** The box clones a public git URL with no credential; a path, file://, ssh:// or scp form is refused, never read. */
export function StageDialog({ onClose, onDone }: { onClose: () => void; onDone: (result: OpConfigApplied, name: string) => void }) {
  const [url, setUrl] = useState("");
  const [ref, setRef] = useState("");
  const [path, setPath] = useState("");
  const planCall = useOp<OpExtStagePlan>({ reads: false });
  const applyCall = useOp<OpConfigApplied>();
  const [planned, setPlanned] = useState<{ url: string; ref: string; path: string; options: string; answer: OpExtStagePlan } | null>(null);
  // the options the first plan asked for stay as fields while the plans with their values answer none to fill
  const [fields, setFields] = useState<OpConsentOption[]>([]);
  const [values, setValues] = useState<Record<string, string>>({});
  const { options, problems } = optionValues(fields, values);
  const refused = Object.keys(problems).length > 0;
  const [typed, setTyped] = useState("");
  const formId = `${useId()}form`;
  const urlId = useId();
  const refId = useId();
  const pathId = useId();
  const plan = (event: FormEvent) => {
    event.preventDefault();
    const u = url.trim();
    const r = ref.trim();
    const p = path.trim();
    if (u === "" || refused) return;
    applyCall.reset();
    setPlanned(null);
    setTyped("");
    const sent = planned !== null && planned.url === u && planned.ref === r && planned.path === p ? options : undefined;
    planCall.mutate(
      { name: "ext.stage", args: { url: u, ...(r !== "" ? { ref: r } : {}), ...(p !== "" ? { path: p } : {}), ...(sent !== undefined ? { options: sent } : {}), step: "plan" } },
      {
        onSuccess: (answer) => {
          const ask = answer.consent?.options ?? [];
          if (ask.length > 0 || sent === undefined) {
            setFields(ask);
            if (sent === undefined) setValues({});
          }
          setPlanned({ url: u, ref: r, path: p, options: JSON.stringify(sent ?? null), answer });
        },
      },
    );
  };
  const consent = planned?.answer.consent;
  const gated = rootEquivalent(consent);
  const install = () => {
    if (planned === null || planned.answer.digest === "" || consent?.id === undefined || (gated && typed !== consent.id)) return;
    const id = consent.id;
    const name = consent.name !== undefined && consent.name !== "" ? consent.name : id;
    const allow = gated ? { allow_root_equivalent: true } : {};
    applyCall.mutate(
      { name: "ext.stage", args: { id, ...allow, ...(options !== undefined ? { options } : {}), step: "apply", digest: planned.answer.digest } },
      { onSuccess: (result) => onDone(result, name) },
    );
  };
  const failure = planCall.isError ? planCall.error : applyCall.isError ? applyCall.error : null;
  if (failure !== null && needsFreshLogin(failure)) return <FreshLinkDialog detail={failure.message} onClose={onClose} />;
  const busy = planCall.isPending || applyCall.isPending;
  const ready =
    planned !== null &&
    planned.answer.digest !== "" &&
    url.trim() === planned.url &&
    ref.trim() === planned.ref &&
    path.trim() === planned.path &&
    JSON.stringify(options ?? null) === planned.options &&
    !refused &&
    !applyCall.isError &&
    (!gated || typed === consent?.id);
  return (
    <Dialog
      wide
      title="Add from a git URL"
      onClose={busy ? undefined : onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose} disabled={busy}>
            {failure !== null ? "Close" : "Cancel"}
          </Button>
          <Button variant={ready ? "outline" : "default"} type="submit" form={formId} disabled={busy || url.trim() === "" || refused}>
            {planCall.isPending ? "Planning…" : planned === null ? "Plan" : "Plan again"}
          </Button>
          <Button onClick={install} disabled={busy || !ready}>
            {applyCall.isPending ? "Installing…" : "Install"}
          </Button>
        </>
      }
    >
      <p>
        The box clones the repository without credentials, so the repository must be public. It stages the tree and shows what the extension does as
        root and for the agents. Then it shows what sudo abox config sync would do with the extension. Nothing is installed until you approve it.
      </p>
      <form id={formId} onSubmit={plan} autoComplete="off" className="space-y-3">
        <Field label="Git URL (https:// followed by HOST/OWNER/REPO, and optionally @REF)" htmlFor={urlId}>
          <TextInput
            id={urlId}
            value={url}
            onChange={(event) => setUrl(event.target.value)}
            spellCheck={false}
            autoCapitalize="off"
            autoComplete="off"
            disabled={busy}
            data-autofocus
          />
        </Field>
        <Field label="Ref (a branch, a tag or a commit; if empty, the URL's ref or the default branch)" htmlFor={refId}>
          <TextInput id={refId} value={ref} onChange={(event) => setRef(event.target.value)} spellCheck={false} autoCapitalize="off" autoComplete="off" disabled={busy} />
        </Field>
        <Field label="Folder (the folder that holds the extension; if empty, the repository's root)" htmlFor={pathId}>
          <TextInput id={pathId} value={path} onChange={(event) => setPath(event.target.value)} spellCheck={false} autoCapitalize="off" autoComplete="off" disabled={busy} />
        </Field>
      </form>
      {planCall.isPending ? <Loading>Cloning and staging…</Loading> : null}
      {planned !== null ? <UpdateAnswer answer={planned.answer} planTitle="What sudo abox config sync would do with the extension" /> : null}
      {fields.length > 0 ? (
        <div className="space-y-3">
          <p>
            The extension needs {fields.map((f) => f.name).join(", ")}, which {fields.length === 1 ? "has" : "have"} no default. Fill{" "}
            {fields.length === 1 ? "it" : "them"} in here, then select Plan again.
          </p>
          {fields.map((f) => (
            <OptionField
              key={f.name}
              id={`${formId}-${f.name}`}
              field={f}
              value={values[f.name] ?? ""}
              problem={problems[f.name]}
              disabled={busy}
              onChange={(value) => setValues({ ...values, [f.name]: value })}
            />
          ))}
        </div>
      ) : null}
      {gated && planned !== null && planned.answer.digest !== "" && consent?.id !== undefined ? (
        <RootGate id={consent.id} verb="add" typed={typed} onTyped={setTyped} disabled={busy} />
      ) : null}
      {failure !== null ? <OpFailure error={failure} /> : null}
    </Dialog>
  );
}
