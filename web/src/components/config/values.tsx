import { FileUp, KeyRound, Plus, RefreshCw, Trash2 } from "lucide-react";
import { useEffect, useId, useRef, useState, type ChangeEvent, type FormEvent } from "react";

import type { OpImportEntry, OpImportPlan, OpValue, OpValuesPut, OpValuesRemoved } from "@api/types";

import { ConfirmOpDialog } from "@/components/controls/confirm-op";
import { FreshLinkDialog, needsFreshLogin, OpFailure } from "@/components/controls/op-failure";
import { SecretDialog, SecretField, STALE } from "@/components/settings/secret-dialog";
import { Time } from "@/components/time";
import { Loading, LoadFailed } from "@/components/states";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Dialog } from "@/components/ui/dialog";
import { Field, NativeSelect, Textarea, TextInput } from "@/components/ui/fields";
import { Inline, Section } from "@/components/ui/layout";
import { List, Row } from "@/components/ui/list";
import { Menu } from "@/components/ui/overlay";
import { StatusBadge } from "@/components/ui/status";
import { useValues } from "@/lib/config";
import { KIND_ICONS } from "@/lib/icons";
import { useFreshLogin, useSecretOp, useSettingsRefresh } from "@/lib/settings";

export const VALUE_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;

export const hostsOf = (text: string): string[] => text.split(/[\s,]+/).filter((host) => host !== "");

export function putText(result: OpValuesPut): { variant: "info" | "warning"; text: string } {
  const put = result.put.map((value) => `${value.name} ${value.replaced ? "replaced" : "set"}`);
  const skipped = result.skipped.map((s) => `${s.name} skipped (${s.why})`);
  const parts = [...put, ...skipped, ...result.warnings];
  const text = `${parts.join("; ")}.${result.proxy_restarted ? " The secrets proxy now uses the new secret." : ""} Values take effect at once, without an apply.`;
  return { variant: skipped.length > 0 || result.warnings.length > 0 ? "warning" : "info", text };
}

/** Names, class, hosts and dates, never a value. A value is put or removed at once (sensitive: fresh login), outside
 * the plan. Its three ways to add are a wrapping row in the body: in the header they would not wrap on a phone. */
export function ValuesPanel({ repo }: { repo: string }) {
  const query = useValues(repo);
  const [adding, setAdding] = useState<{ cls: "secret" | "plain"; name?: string } | null>(null);
  const [importing, setImporting] = useState(false);
  const [said, setSaid] = useState<{ variant: "info" | "warning"; text: string } | null>(null);
  const values = (query.data?.values ?? []).filter((value) => value.repo === repo);
  return (
    <Section
      level={3}
      icon={KIND_ICONS.secret}
      title="Values"
      description="The agents and your own sessions see a secret only as a placeholder. The box's proxy puts in the real value on the way to the secret's hosts. A plain value is an environment variable in the repository's runs and in your own sessions. Each change takes effect at once."
    >
      <Inline>
        <Button variant="outline" size="xs" onClick={() => setAdding({ cls: "secret" })}>
          <KeyRound aria-hidden="true" />
          Add a secret
        </Button>
        <Button variant="outline" size="xs" onClick={() => setAdding({ cls: "plain" })}>
          <Plus aria-hidden="true" />
          Add a plain value
        </Button>
        <Button variant="outline" size="xs" onClick={() => setImporting(true)}>
          <FileUp aria-hidden="true" />
          Import a .env file
        </Button>
      </Inline>
      {said !== null ? <Alert variant={said.variant}>{said.text}</Alert> : null}
      {query.data === undefined ? (
        query.isPending ? (
          <Loading />
        ) : (
          <LoadFailed title="Could not list the values" error={query.error} />
        )
      ) : values.length === 0 ? (
        <p className="text-body text-muted-foreground">No value yet.</p>
      ) : (
        <List label={`${repo}'s values`}>
          {values.map((value) => (
            <ValueRow key={value.name} value={value} onReplace={() => setAdding({ cls: value.class, name: value.name })} onSaid={setSaid} />
          ))}
        </List>
      )}
      {importing ? (
        <ImportDialog
          repo={repo}
          onClose={() => setImporting(false)}
          onDone={(result) => {
            setImporting(false);
            setSaid(putText(result));
          }}
        />
      ) : null}
      {adding !== null ? (
        <ValueDialog
          repo={repo}
          cls={adding.cls}
          name={adding.name}
          onClose={() => setAdding(null)}
          onDone={(result) => {
            setAdding(null);
            setSaid(putText(result));
          }}
        />
      ) : null}
    </Section>
  );
}

function ValueRow({ value, onReplace, onSaid }: { value: OpValue; onReplace: () => void; onSaid: (said: { variant: "info" | "warning"; text: string }) => void }) {
  const secret = value.class === "secret";
  const [removing, setRemoving] = useState(false);
  return (
    <Row
      icon={secret ? KIND_ICONS.secret : KIND_ICONS.config}
      title={<span className="font-mono">{value.name}</span>}
      meta={
        <>
          {secret ? <>Sent to {(value.hosts ?? []).join(", ")}. </> : null}
          Set <Time value={value.created_at} />
          {value.updated_at !== value.created_at ? (
            <>
              , changed <Time value={value.updated_at} />
            </>
          ) : null}
          .
        </>
      }
      status={<StatusBadge tone={secret ? "info" : "neutral"}>{value.class}</StatusBadge>}
      actions={
        <>
          <Button variant="outline" size="sm" onClick={onReplace}>
            <RefreshCw aria-hidden="true" />
            Replace
          </Button>
          <Menu label={`More for ${value.name}`} items={[{ label: "Remove", icon: Trash2, danger: true, onSelect: () => setRemoving(true) }]} />
          {removing ? (
            <ConfirmOpDialog<OpValuesRemoved>
              call={{ name: "secret.remove", args: { repo: value.repo, name: value.name } }}
              title={`Remove ${value.name}?`}
              confirm="Remove the value"
              pending="Removing…"
              danger
              onClose={() => setRemoving(false)}
              onDone={(result) => onSaid({ variant: "info", text: `${result.removed.join(", ")} removed.${result.proxy_restarted ? " The secrets proxy no longer sends it." : ""}` })}
            >
              <p>
                <Code>{value.name}</Code> is deleted from the box. The next runs of {value.repo} run without it.
              </p>
            </ConfirmOpDialog>
          ) : null}
        </>
      }
    />
  );
}

export function ValueDialog({
  repo,
  cls,
  name,
  onClose,
  onDone,
}: {
  repo: string;
  cls: "secret" | "plain";
  name?: string | undefined;
  onClose: () => void;
  onDone: (result: OpValuesPut) => void;
}) {
  const op = useSecretOp();
  const refresh = useSettingsRefresh();
  const nameId = useId();
  const hostsId = useId();
  const valueId = useId();
  const [problem, setProblem] = useState<string | null>(null);
  const secret = cls === "secret";
  const send = async (data: FormData) => {
    const n = name ?? String(data.get("name") ?? "").trim();
    if (!VALUE_NAME.test(n)) {
      setProblem("A name can contain only letters, digits and _, and cannot start with a digit.");
      return false;
    }
    const hosts = secret ? hostsOf(String(data.get("hosts") ?? "")) : [];
    if (secret && hosts.length === 0) {
      setProblem("A secret needs at least one host to send its value to.");
      return false;
    }
    setProblem(null);
    const result = await op.run<OpValuesPut>("secret.put", { repo, values: [{ name: n, class: cls, value: String(data.get("value") ?? ""), ...(secret ? { hosts } : {}) }] });
    refresh();
    if (result === undefined) return false;
    onDone(result);
    return true;
  };
  const label = name !== undefined ? `Replace ${name}` : secret ? `Add a secret to ${repo}` : `Add a plain value to ${repo}`;
  return (
    <SecretDialog
      title={label}
      fields={
        <>
          {name === undefined ? (
            <Field label="Name" htmlFor={nameId}>
              <TextInput id={nameId} name="name" required autoComplete="off" spellCheck={false} autoCapitalize="off" placeholder={secret ? "STRIPE_KEY" : "LOG_LEVEL"} data-autofocus />
            </Field>
          ) : null}
          {secret ? (
            <>
              <SecretField label="Value" name="value" hint="Sealed on the box and never shown again." {...(name !== undefined ? { "data-autofocus": true } : {})} />
              <Field label="Hosts it is sent to" htmlFor={hostsId}>
                <TextInput id={hostsId} name="hosts" required autoComplete="off" spellCheck={false} autoCapitalize="off" placeholder="api.stripe.com" />
                <span className="text-label text-muted-foreground">Separated by commas; *.example.com covers its subdomains (never a public suffix's).</span>
              </Field>
            </>
          ) : (
            <Field label="Value" htmlFor={valueId}>
              <TextInput id={valueId} name="value" required autoComplete="off" spellCheck={false} autoCapitalize="off" {...(name !== undefined ? { "data-autofocus": true } : {})} />
            </Field>
          )}
          {problem !== null ? <p className="text-label text-destructive">{problem}</p> : null}
        </>
      }
      confirm={name !== undefined ? "Replace" : "Add"}
      pending="Sending…"
      op={op}
      send={send}
      onClose={onClose}
    >
      <p>This takes effect at once, outside the configuration's plan.{secret ? " The agents see a placeholder, never the value." : ""}</p>
    </SecretDialog>
  );
}

/** `importMax` (cli/internal/ops/import.go): the box refuses a longer text. */
export const IMPORT_MAX = 256 * 1024;

interface ImportChoice {
  cls: OpImportEntry["class"];
  hosts: string;
}

/** The pasted text is never rendered: an uncontrolled field until previewed, then a ref only, dropped when the dialog
 * closes. */
export function ImportDialog({ repo, onClose, onDone }: { repo: string; onClose: () => void; onDone: (result: OpValuesPut) => void }) {
  const fresh = useFreshLogin();
  const op = useSecretOp();
  const refresh = useSettingsRefresh();
  const fileId = useId();
  const pasteId = useId();
  const formId = `${useId()}form`;
  const text = useRef<string | null>(null);
  const [plan, setPlan] = useState<OpImportPlan | null>(null);
  const [choices, setChoices] = useState<Record<string, ImportChoice>>({});
  const [problem, setProblem] = useState<string | null>(null);
  useEffect(
    () => () => {
      text.current = null;
    },
    [],
  );
  const close = () => {
    text.current = null;
    op.reset();
    onClose();
  };
  if (fresh === false) return <FreshLinkDialog detail={STALE} onClose={close} />;
  if (op.error !== null && needsFreshLogin(op.error)) return <FreshLinkDialog detail={(op.error as Error).message} onClose={close} />;

  const preview = async (value: string) => {
    if (new TextEncoder().encode(value).length > IMPORT_MAX) {
      setProblem("The text is larger than 256 KiB: import it with abox secret import on your computer.");
      return;
    }
    if (value.trim() === "") {
      setProblem("Pick a .env file or paste its text.");
      return;
    }
    setProblem(null);
    text.current = value;
    const result = await op.run<OpImportPlan>("secret.import", { repo, step: "plan", text: value });
    if (result === undefined) return;
    setChoices(Object.fromEntries(result.entries.filter((entry) => !entry.hard).map((entry) => [entry.name, { cls: entry.class, hosts: (entry.hosts ?? []).join(", ") }])));
    setPlan(result);
  };
  const onFile = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.currentTarget.files?.[0];
    if (file === undefined) return;
    const reader = new FileReader();
    reader.onload = () => void preview(typeof reader.result === "string" ? reader.result : "");
    reader.readAsText(file);
  };
  const apply = async (planned: OpImportPlan, value: string) => {
    const picked: Array<{ name: string; class: "secret" | "plain"; hosts?: string[] }> = [];
    for (const entry of planned.entries) {
      const choice = choices[entry.name];
      if (entry.hard || choice === undefined || choice.cls === "skip") continue;
      if (choice.cls === "plain") {
        picked.push({ name: entry.name, class: "plain" });
        continue;
      }
      const hosts = hostsOf(choice.hosts);
      if (hosts.length === 0) {
        setProblem(`${entry.name} needs at least one host to send its value to.`);
        return;
      }
      picked.push({ name: entry.name, class: "secret", hosts });
    }
    setProblem(null);
    const result = await op.run<OpValuesPut>("secret.import", { repo, step: "apply", text: value, digest: planned.digest, choices: picked });
    refresh();
    if (result === undefined) return;
    text.current = null;
    onDone(result);
  };
  const onSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    // previewed text, kept until another is pasted: "Try again" after a failed file preview reads it
    const pasted = event.currentTarget.elements.namedItem("pasted");
    if (plan === null) void preview(text.current ?? (pasted instanceof HTMLTextAreaElement ? pasted.value : ""));
    else if (text.current !== null) void apply(plan, text.current);
  };
  const chosen = plan === null ? 0 : plan.entries.filter((entry) => !entry.hard && (choices[entry.name]?.cls ?? "skip") !== "skip").length;
  return (
    <Dialog
      title={`Import a .env file into ${repo}`}
      wide={plan !== null}
      onClose={op.pending ? undefined : close}
      actions={
        <>
          <Button variant="ghost" onClick={close} disabled={op.pending}>
            Cancel
          </Button>
          <Button type="submit" form={formId} disabled={op.pending || fresh === null || (plan !== null && chosen === 0)}>
            {op.pending ? (plan === null ? "Reading…" : "Importing…") : op.error !== null ? "Try again" : plan === null ? "Preview" : "Import"}
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={onSubmit} className="space-y-3" autoComplete="off">
        <fieldset disabled={op.pending} className="space-y-3">
          {plan === null ? (
            <>
              <p>The box reads the file and suggests a class for each name; nothing is set until you import your choices. The page never shows a value.</p>
              <Field label="A .env file" htmlFor={fileId}>
                <input id={fileId} type="file" accept=".env,.txt,text/plain" onChange={onFile} className="text-meta text-muted-foreground" />
              </Field>
              <Field label="Or paste its text" htmlFor={pasteId}>
                <Textarea
                  mono
                  id={pasteId}
                  name="pasted"
                  onChange={() => {
                    text.current = null;
                  }}
                  rows={8}
                  spellCheck={false}
                  autoCapitalize="off"
                  autoComplete="off"
                  data-autofocus
                />
              </Field>
            </>
          ) : (
            <ImportEntries plan={plan} choices={choices} onChoice={(name, choice) => setChoices((all) => ({ ...all, [name]: choice }))} />
          )}
          {problem !== null ? <p className="text-label text-destructive">{problem}</p> : null}
        </fieldset>
      </form>
      {op.error !== null ? <OpFailure error={op.error} /> : null}
    </Dialog>
  );
}

function ImportEntries({ plan, choices, onChoice }: { plan: OpImportPlan; choices: Record<string, ImportChoice>; onChoice: (name: string, choice: ImportChoice) => void }) {
  return (
    <>
      <p>
        abox suggests a class for each name in the file. A secret is sent only to its hosts, and the agents see a placeholder. A plain value is an environment
        variable that the agents read. A skipped name is not imported. The import takes effect at once, outside the configuration's plan.
      </p>
      {plan.entries.length === 0 ? (
        <p className="text-body text-muted-foreground">The text has no variable.</p>
      ) : (
        <List label="The file's variables">
          {plan.entries.map((entry) => (
            <ImportRow key={`${entry.name}@${entry.line}`} entry={entry} choice={choices[entry.name]} onChoice={(choice) => onChoice(entry.name, choice)} />
          ))}
        </List>
      )}
      {plan.problems.length > 0 ? (
        <Alert variant="warning" title="Lines it cannot read">
          <ul className="space-y-1">
            {plan.problems.map((p) => (
              <li key={p.line}>{`Line ${p.line}${p.name !== undefined ? ` (${p.name})` : ""}: ${p.problem}.`}</li>
            ))}
          </ul>
        </Alert>
      ) : null}
    </>
  );
}

function ImportRow({ entry, choice, onChoice }: { entry: OpImportEntry; choice: ImportChoice | undefined; onChoice: (choice: ImportChoice) => void }) {
  return (
    <Row
      title={<span className="font-mono">{entry.name}</span>}
      meta={`line ${entry.line}`}
      status={entry.replaces ? <StatusBadge tone="warn">replaces its value</StatusBadge> : undefined}
    >
      {entry.hard || choice === undefined ? (
        <p className="text-meta text-muted-foreground">{`Skipped: ${entry.reason}.`}</p>
      ) : (
        <div className="space-y-2">
          <div className="flex flex-col gap-2 sm:flex-row">
            <div className="sm:w-32 sm:shrink-0">
              <NativeSelect aria-label={`${entry.name}'s class`} value={choice.cls} onChange={(event) => onChoice({ ...choice, cls: event.target.value as ImportChoice["cls"] })}>
                <option value="secret">Secret</option>
                <option value="plain">Plain</option>
                <option value="skip">Skip</option>
              </NativeSelect>
            </div>
            {choice.cls === "secret" ? (
              <TextInput
                aria-label={`${entry.name}'s hosts`}
                value={choice.hosts}
                onChange={(event) => onChoice({ ...choice, hosts: event.target.value })}
                placeholder="api.example.com"
                autoComplete="off"
                spellCheck={false}
                autoCapitalize="off"
                className="min-w-0 sm:flex-1"
              />
            ) : null}
          </div>
          <p className="text-meta text-muted-foreground">{`${entry.reason}.`}</p>
        </div>
      )}
    </Row>
  );
}
